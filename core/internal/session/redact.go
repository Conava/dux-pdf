package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdfwrite"
)

// The codes are part of the socket API.
const (
	CodeRedact    = doc.CodeRedact
	CodeNeedsName = "NEEDSNAME" // a redacted document is never written over the opened one unasked
)

// beforeProof sees the finished file before it is checked. Tests put something back.
var beforeProof = func(data []byte) []byte { return data }

func redacts(state *doc.State) bool {
	return len(state.Emptied) > 0 || slices.ContainsFunc(state.Pages, func(p *doc.Page) bool { return p.Redacted != nil })
}

// part names a file that pages are taken from while the new one is made. One source needs several when copies of a page
// were redacted in different ways. Number 0 is for the pages that stay in the opened file.
type part struct {
	source string
	number int
}

// removal is what a save does to remove what was redacted. With nil nothing was.
type removal struct {
	*Session
	state *doc.State
	parts []part // of each page
	made  []*engine.Source

	// By part: the file as pdfwrite got it, and what it was told about its pages.
	originals map[part]*engine.Source
	pages     map[part]map[int]pdfwrite.Redaction
	fields    map[string][]doc.Settled // by source
}

func (s *Session) removal(ctx context.Context, state *doc.State) (*removal, error) {
	if !redacts(state) {
		return nil, nil
	}
	r := &removal{
		Session: s, state: state, parts: make([]part, len(state.Pages)),
		originals: map[part]*engine.Source{}, pages: map[part]map[int]pdfwrite.Redaction{}, fields: map[string][]doc.Settled{},
	}
	for _, field := range state.Emptied {
		if s.Source(field.Source) == nil || r.fields[field.Source] != nil {
			continue // no page of that file is left
		}
		form, err := s.wholeForm(ctx, field.Source)
		if err != nil {
			return nil, err
		}
		if r.fields[field.Source] = state.Settled(field.Source, form); r.fields[field.Source] == nil {
			return nil, newError(CodeRedact, "a redacted field isn't in the form of its file")
		}
	}
	type place struct {
		part
		index int
	}
	taken := map[place]*doc.Page{}
	imported := s.imported(state)
	for i, page := range state.Pages {
		at := place{part{page.Source, 0}, page.Index}
		if imported[i] {
			for at.number = 1; taken[at] != nil && !redactedAlike(taken[at], page); at.number++ {
			}
		}
		taken[at], r.parts[i] = page, at.part
	}
	return r, nil
}

func redactedAlike(a, b *doc.Page) bool {
	if a.Redacted == nil || b.Redacted == nil {
		return a.Redacted == b.Redacted
	}
	return a.Redacted.Picture == b.Redacted.Picture && slices.Equal(a.Redacted.Areas, b.Redacted.Areas) && slices.Equal(a.Deleted, b.Deleted)
}

// wholeForm is formOf, but it has a damaged file put together first when nothing else can read its form.
func (s *Session) wholeForm(ctx context.Context, id string) (*doc.Form, error) {
	form, err := s.formOf(ctx, id)
	if err == nil || ctx.Err() != nil || codeOf(err) != CodeInvalid {
		return form, err
	}
	s.mu.Lock()
	src := s.sources[id]
	s.mu.Unlock()
	if src == nil {
		return nil, noDocument(s.ID)
	}
	src.mu.Lock()
	form = src.whole
	src.mu.Unlock()
	if form != nil {
		return form, nil
	}
	data, failed := s.putTogether(ctx, src.file)
	if failed != nil {
		return nil, err
	}
	found, failed := pdfwrite.ReadForm(ctx, data, src.file.Password())
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if failed != nil {
		return nil, err
	}
	src.mu.Lock()
	src.whole = &found
	src.mu.Unlock()
	return &found, nil
}

func (r *removal) release() {
	if r == nil {
		return
	}
	for _, file := range r.made {
		r.store.Engine.Forget(file)
	}
}

// ids of the pages of the document that show a page of a part.
func (r *removal) ids(p part, index int) (ids []string) {
	for i, page := range r.state.Pages {
		if r.parts[i] == p && page.Index == index && page.Redacted != nil {
			ids = append(ids, page.ID)
		}
	}
	return ids
}

// unkeepable says that pages can only become pictures.
type unkeepable struct {
	pages  []string
	reason error
}

func (e *unkeepable) Error() string {
	return fmt.Sprintf("%d redacted pages can't keep their text: %v", len(e.pages), e.reason)
}
func (e *unkeepable) Code() string { return CodeRedact }

// refused gives what stops the saving of a redacted document its code. It leaves out what could have text of the file.
func refused(ctx context.Context, err error) error {
	var known *unkeepable
	switch {
	case err == nil || ctx.Err() != nil || errors.As(err, &known) || engine.CodeOf(err) == engine.CodeTooLarge:
		return err
	case errors.Is(err, pdfwrite.ErrTooLarge):
		return newError(engine.CodeTooLarge, "the file is too large to remove something from it for certain")
	case errors.Is(err, pdfwrite.ErrLeftover):
		return newError(CodeRedact, "%v", pdfwrite.ErrLeftover)
	}
	var coded *Error
	if errors.As(err, &coded) {
		return newError(CodeRedact, "%s", coded.message)
	}
	return newError(CodeRedact, "what was redacted can't be removed for certain")
}

// prepare makes the file that the pages of a part are taken from.
func (r *removal) prepare(ctx context.Context, p part, file *engine.Source, kept []bool) (*engine.Source, error) {
	_, info, err := r.store.describe(ctx, file)
	if err != nil {
		return nil, err
	}
	prepared, err := r.without(ctx, p, file, info.Encrypted, kept)
	var known *unkeepable
	if err == nil || ctx.Err() != nil || errors.As(err, &known) || errors.Is(err, pdfwrite.ErrTooLarge) || engine.CodeOf(err) == engine.CodeTooLarge {
		return prepared, err
	}
	// A damaged file has to be put together first.
	data, err := r.putTogether(ctx, file)
	if err != nil {
		return nil, err
	}
	whole, err := engine.NewSource(data, data.Size(), file.Password())
	if err != nil {
		return nil, err
	}
	r.made = append(r.made, whole)
	return r.without(ctx, p, whole, info.Encrypted, kept)
}

func (r *removal) without(ctx context.Context, p part, file *engine.Source, encrypted bool, kept []bool) (*engine.Source, error) {
	redactions, err := r.redactions(ctx, p, file)
	if err != nil {
		return nil, err
	}
	data, _, err := pdfwrite.Prepare(ctx, file.Reader(), file.Password(), pdfwrite.Preparation{
		Encrypted: encrypted, Kept: kept, Redactions: redactions, Redacted: true, Fields: r.fields[p.source],
	})
	if err != nil {
		return nil, err
	}
	if data == nil {
		data = file.Reader()
	}
	prepared, err := engine.NewSource(data, data.Size(), file.Password())
	if err != nil {
		return nil, err
	}
	r.made = append(r.made, prepared)
	r.originals[p], r.pages[p] = file, redactions
	return prepared, nil
}

// redactions has what each redacted page of a part shows instead.
func (r *removal) redactions(ctx context.Context, p part, file *engine.Source) (map[int]pdfwrite.Redaction, error) {
	redactions, areas := map[int]pdfwrite.Redaction{}, map[int][][4]float64{}
	for i, page := range r.state.Pages {
		if r.parts[i] != p || page.Redacted == nil {
			continue
		}
		read, err := r.filePage(ctx, engine.Background, page)
		if err != nil {
			return nil, err
		}
		if len(read.annots) >= engine.MaxAnnots {
			return nil, newError(engine.CodeTooLarge, "a page to redact has too many annotations to look at all of them")
		}
		redactions[page.Index] = pdfwrite.Redaction{Annots: page.Deleted}
		if !page.Redacted.Picture {
			areas[page.Index] = page.Redacted.Areas
			continue
		}
		picture, err := engine.Raster(ctx, r.store.Engine, file, page.Index, page.Redacted.Areas)
		if err != nil {
			return nil, err
		}
		redactions[page.Index] = pdfwrite.Redaction{Annots: page.Deleted, Picture: &picture}
	}
	if len(areas) == 0 {
		return redactions, nil
	}
	contents, not, err := pdfwrite.Strip(ctx, file.Reader(), file.Password(), areas)
	if err != nil {
		return nil, err
	}
	if len(not) > 0 {
		failed := &unkeepable{}
		for _, index := range slices.Sorted(maps.Keys(not)) {
			failed.pages, failed.reason = append(failed.pages, r.ids(p, index)...), not[index]
		}
		return nil, failed
	}
	for index, content := range contents {
		redactions[index] = pdfwrite.Redaction{Annots: redactions[index].Annots, Content: content}
	}
	return redactions, nil
}

// finish leaves nothing in the file that no page shows any more.
func (r *removal) finish(ctx context.Context, data []byte, password string) ([]byte, error) {
	file, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), password)
	if err != nil {
		return nil, err
	}
	defer r.store.Engine.Forget(file)
	whole, err := r.putTogether(ctx, file)
	if err != nil {
		return nil, err
	}
	data, err = io.ReadAll(whole)
	return beforeProof(data), err
}

// prove looks for what was redacted in the finished file.
func (r *removal) prove(ctx context.Context, data []byte, password string) error {
	result, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), password)
	if err != nil {
		return err
	}
	defer r.store.Engine.Forget(result)
	// The document itself comes first.
	places := map[part]int{{r.base, 0}: 0}
	originals := []pdfwrite.Original{{File: r.originals[part{r.base, 0}].Reader(), Password: password, Fields: r.fields[r.base]}}
	pages := make([]pdfwrite.Traced, len(r.state.Pages))
	var redacted []int
	for i, page := range r.state.Pages {
		at, known := places[r.parts[i]]
		if !known {
			at = len(originals)
			places[r.parts[i]] = at
			original := r.originals[r.parts[i]]
			originals = append(originals, pdfwrite.Original{File: original.Reader(), Password: original.Password(), Fields: r.fields[r.parts[i].source]})
		}
		pages[i] = pdfwrite.Traced{File: at, Index: page.Index}
		if page.Redacted != nil {
			redaction := r.pages[r.parts[i]][page.Index]
			pages[i].Redaction = &redaction
			redacted = append(redacted, i)
		}
	}
	failed := &unkeepable{}
	if err := pdfwrite.Leftovers(ctx, originals, result.Reader(), password, pages); err != nil {
		if ctx.Err() != nil || !errors.Is(err, pdfwrite.ErrLeftover) {
			return err
		}
		// It can be of any page that isn't a picture.
		for _, i := range redacted {
			if pages[i].Redaction.Content != nil {
				failed.pages, failed.reason = append(failed.pages, r.state.Pages[i].ID), err
			}
		}
		if len(failed.pages) == 0 {
			return err
		}
		return failed
	}
	for done, i := range redacted {
		r.store.Publish("redact", map[string]any{"docId": r.ID, "done": done, "pages": len(redacted)})
		page, original, content := r.state.Pages[i], r.originals[r.parts[i]], pages[i].Redaction.Content
		if content == nil {
			err = engine.CheckRedaction(ctx, r.store.Engine, original, page.Index, result, i, page.Redacted.Areas)
		} else {
			err = engine.CheckRemoval(ctx, r.store.Engine, original, page.Index, result, i, page.Redacted.Areas, content.Changed)
		}
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil && (content == nil || engine.CodeOf(err) != ""):
			return err
		case err != nil:
			failed.pages, failed.reason = append(failed.pages, page.ID), err
		}
	}
	if len(failed.pages) > 0 {
		return failed
	}
	return nil
}

// still takes a snapshot for a save. When something is redacted nothing changes any more until resume: the written file
// takes the place of the document.
func (s *Session) still() (snap Snapshot, redacted bool) {
	s.changing.Lock()
	defer s.changing.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.history.State()
	s.redacting = redacts(state)
	return Snapshot{State: state, Rev: s.rev(), Path: s.path, Identity: s.identity}, s.redacting
}

func (s *Session) resume() {
	s.mu.Lock()
	s.redacting = false
	s.mu.Unlock()
}

// giveWay closes the document for the one that was opened from the redacted file. With it go the steps to undo, the
// text and the copies for a crash, which all have what was redacted.
func (s *Session) giveWay(next *Session, path, identity string) {
	next.path, next.targetPath, next.identity = path, followed(path), identity
	s.store.adding.Lock()
	defer s.store.adding.Unlock()
	_ = s.store.Close(s.ID, true) // the user may have closed it by now
	s.store.list(next)
	s.store.addRecent(path)
	s.store.noteFile(next)
}

// RedactionCheck is what applying the marks would do.
type RedactionCheck struct {
	Rev   int // of the document it is about
	Pages []CheckedPage
	// Fields is how many fields of a form lose their value, at all their places. Results is how many calculated ones
	// stay although they were worked out from these.
	Fields, Results int
	Stays           Stays
}

type CheckedPage struct {
	Page    string `json:"page"`
	Picture bool   `json:"picture"` // it becomes one
}

// Stays has what is left as it is although it may tell something about what goes.
type Stays struct {
	Properties  bool `json:"properties"`
	Contents    bool `json:"contents"`
	Attachments int  `json:"attachments"`
	Layers      bool `json:"layers"` // hidden ones
	// Found are those of properties and contents that have a removed word.
	Found []string `json:"found"`
}

// CheckRedaction makes the file that saving would write after the marks were applied, and proves that nothing is left in
// it. It keeps nothing of it. A new check of a document ends the one before.
func (s *Session) CheckRedaction(ctx context.Context) (RedactionCheck, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	defer context.AfterFunc(s.ctx, stop)()
	s.mu.Lock()
	err := s.checkAllowed(false)
	if err == nil {
		if s.stopCheck != nil {
			(*s.stopCheck)()
		}
		s.stopCheck = &stop
	}
	s.mu.Unlock()
	if err != nil {
		return RedactionCheck{}, err
	}
	defer func() {
		s.mu.Lock()
		if s.stopCheck == &stop {
			s.stopCheck = nil
		}
		s.mu.Unlock()
	}()

	// The opened file must not be written while it is read.
	s.saving.Lock()
	defer s.saving.Unlock()
	snap := s.Snapshot()
	state := snap.State
	var pictures []string
	for {
		if err := ctx.Err(); err != nil {
			return RedactionCheck{}, err
		}
		op, err := doc.NewRedactApply(s.env(ctx, state), pictures)
		if err != nil {
			return RedactionCheck{}, err
		}
		next, _, err := op.Apply(state, &doc.IDs{})
		if err != nil {
			return RedactionCheck{}, err
		}
		data, _, err := s.build(ctx, next, EffectCopy, true)
		var failed *unkeepable
		if errors.As(err, &failed) && ctx.Err() == nil {
			before := len(pictures)
			for _, page := range op.Pages {
				if slices.Contains(failed.pages, page.Page) && !slices.Contains(pictures, page.Page) {
					pictures = append(pictures, page.Page)
				}
			}
			if len(pictures) > before {
				log.Infof("%s: %v", s.ID, failed)
				continue
			}
		}
		if err != nil {
			return RedactionCheck{}, err
		}
		found := RedactionCheck{Rev: snap.Rev}
		found.Fields, _, found.Results = op.Lost()
		for _, page := range op.Pages {
			found.Pages = append(found.Pages, CheckedPage{page.Page, next.Page(page.Page).Redacted.Picture})
		}
		found.Stays, err = s.stays(ctx, next, op, data)
		return found, err
	}
}

// StopRedactionCheck ends the running check, which answers that it was canceled.
func (s *Session) StopRedactionCheck() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopCheck != nil {
		(*s.stopCheck)()
	}
}

func (s *Session) stays(ctx context.Context, state *doc.State, op *doc.RedactApply, data []byte) (Stays, error) {
	stays := Stays{Found: []string{}}
	contents, err := s.Outline(ctx)
	if err != nil {
		return stays, err
	}
	extras, err := pdfwrite.FindExtras(ctx, bytes.NewReader(data), s.Source(s.base).Password())
	if ctx.Err() != nil {
		return stays, ctx.Err()
	}
	if err != nil {
		log.Warnf("%s: attachments and layers can't be read", s.ID)
	}
	words, err := s.redactedWords(ctx, state, op)
	if err != nil {
		return stays, err
	}
	meta := []string{state.Meta.Title, state.Meta.Author, state.Meta.Subject, state.Meta.Keywords}
	titles := make([]string, len(contents))
	for i, item := range contents {
		titles[i] = item.Title
	}
	stays.Properties = strings.Join(meta, "") != ""
	stays.Contents = len(contents) > 0
	stays.Attachments, stays.Layers = extras.Attachments, extras.HiddenLayers
	for _, place := range []struct {
		name  string
		texts []string
	}{{"properties", meta}, {"contents", titles}} {
		if slices.ContainsFunc(place.texts, func(text string) bool {
			return slices.ContainsFunc(wordsOf([]rune(text)), func(word string) bool { return words[word] })
		}) {
			stays.Found = append(stays.Found, place.name)
		}
	}
	return stays, nil
}

const shortestTold = 5 // letters of a word that is looked for elsewhere

// redactedWords are those with a letter in an area, and those of fields that lose their value.
func (s *Session) redactedWords(ctx context.Context, state *doc.State, op *doc.RedactApply) (map[string]bool, error) {
	words := map[string]bool{}
	for _, redacted := range op.Pages {
		page := state.Page(redacted.Page)
		var text engine.PageText
		if err := s.store.Engine.With(ctx, s.Source(page.Source), engine.Background, func(d engine.Doc) (err error) {
			text, err = d.Text(page.Index)
			return err
		}); err != nil {
			return nil, err
		}
		in := func(i int) bool {
			b := text.Boxes[i]
			return slices.ContainsFunc(redacted.Areas, func(a [4]float64) bool {
				x, y := (b[0]+b[2])/2, (b[1]+b[3])/2
				return x >= a[0] && x <= a[2] && y >= a[1] && y <= a[3]
			})
		}
		for start := 0; start < len(text.Runes); start++ {
			end, touched := start, false
			for ; end < len(text.Runes) && isLetter(text.Runes[end]); end++ {
				touched = touched || in(end)
			}
			if touched {
				for _, word := range wordsOf(text.Runes[start:end]) {
					words[word] = true
				}
			}
			start = end
		}
	}
	_, values, _ := op.Lost()
	for _, value := range values {
		for _, word := range wordsOf([]rune(value)) {
			words[word] = true
		}
	}
	return words, nil
}

func isLetter(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) }

func wordsOf(text []rune) (words []string) {
	for _, word := range strings.FieldsFunc(string(text), func(r rune) bool { return !isLetter(r) }) {
		if len([]rune(word)) >= shortestTold {
			words = append(words, strings.ToLower(word))
		}
	}
	return words
}

// readMarks gives the marks of a page their areas. Without them the rectangle around all of a mark counts, which is
// never less.
func (s *Session) readMarks(ctx context.Context, src *source, page int, annots []doc.FileAnnot) error {
	if !slices.ContainsFunc(annots, func(a doc.FileAnnot) bool { return a.Kind == doc.Redact }) {
		return nil
	}
	src.mu.Lock()
	marks := src.marks
	src.mu.Unlock()
	if marks == nil {
		found, err := pdfwrite.Marks(ctx, src.file.Reader(), src.file.Password())
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			log.Warnf("%s: the areas of marks can't be read", s.ID)
		}
		marks = &found
		src.mu.Lock()
		src.marks = marks
		src.mu.Unlock()
	}
	for i := range annots {
		if areas := (*marks)[page][i]; annots[i].Kind == doc.Redact && len(areas) > 0 {
			annots[i].Quads = nil
			for _, a := range areas {
				annots[i].Quads = append(annots[i].Quads, [8]float64{a[0], a[3], a[2], a[3], a[0], a[1], a[2], a[1]})
			}
		}
	}
	return nil
}
