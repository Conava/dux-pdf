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
	"sync"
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

	// ReasonPartlyShown is the reason of a CodeRedact: another page shows the same picture without the marked part.
	ReasonPartlyShown = "partlyShown"
)

// beforeProof sees the finished file before it is checked. Tests put something back.
var beforeProof = func(data []byte) []byte { return data }

func redacts(state *doc.State) bool {
	return len(state.Struck) > 0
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

	also    map[string]bool    // pages that still show a picture that was in an area
	same    map[[2]string]bool // sources with the same bytes
	before  *engine.Source     // the file with all of its pages, before it was cleaned
	guessed []int              // see pdfwrite.Cleaned
	wrote   pdfwrite.Wrote
	report  pdfwrite.Report // about before
}

func (s *Session) removal(ctx context.Context, state *doc.State) (*removal, error) {
	if !redacts(state) {
		return nil, nil
	}
	r := &removal{
		Session: s, state: state, parts: make([]part, len(state.Pages)),
		same: map[[2]string]bool{}, also: map[string]bool{},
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
	return a.Redacted.Picture == b.Redacted.Picture && slices.Equal(a.Redacted.Areas, b.Redacted.Areas) &&
		slices.Equal(a.Redacted.Black(), b.Redacted.Black()) && slices.Equal(a.Deleted, b.Deleted)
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

// The steps of a redaction, which are part of the socket API.
const (
	stepRemove = "remove" // what was marked goes from the content
	stepWrite  = "write"  // the file is put together
	stepCheck  = "check"  // the proof, which counts the redacted pages in the end
)

// tell says what takes the time. A long document needs seconds for each step.
func (r *removal) tell(step string, done int) {
	pages := 0
	for _, page := range r.state.Pages {
		if page.Redacted != nil {
			pages++
		}
	}
	r.store.Publish("redact", map[string]any{"docId": r.ID, "step": step, "done": done, "pages": pages})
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

// showing returns the ids of the pages that show these pages of a part, or of a file with the same bytes. The redacted
// ones only count when they are of this part.
func (r *removal) showing(ctx context.Context, p part, indexes []int, redacted bool) (ids []string, err error) {
	for i, page := range r.state.Pages {
		if !slices.Contains(indexes, page.Index) || page.Redacted != nil && (!redacted || r.parts[i] != p) {
			continue
		}
		if same, err := r.sameSource(ctx, p.source, page.Source); err != nil {
			return nil, err
		} else if same {
			ids = append(ids, page.ID)
		}
	}
	return ids, nil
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
	case err == nil || ctx.Err() != nil || errors.As(err, &known) || codeOf(err) == engine.CodeTooLarge:
		return err
	case errors.Is(err, pdfwrite.ErrTooLarge):
		return newError(engine.CodeTooLarge, "the file is too large to remove something from it for certain")
	case errors.Is(err, pdfwrite.ErrLeftover):
		return newError(CodeRedact, "%v", pdfwrite.ErrLeftover)
	}
	var coded *Error
	if errors.As(err, &coded) {
		return &Error{code: CodeRedact, message: coded.message, Reason: coded.Reason, Pages: coded.Pages}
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
	var coded *Error
	if err == nil || ctx.Err() != nil || errors.As(err, &known) || errors.Is(err, pdfwrite.ErrTooLarge) ||
		errors.As(err, &coded) && coded.Reason != "" || codeOf(err) == engine.CodeTooLarge {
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
	redactions, areas, struck := map[int]pdfwrite.Redaction{}, map[int][][4]float64{}, map[int][][4]float64{}
	black := map[int][][4]float64{}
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
			areas[page.Index], black[page.Index] = page.Redacted.Areas, page.Redacted.Black()
			continue
		}
		picture, err := engine.Raster(ctx, r.store.Engine, file, page.Index, page.Redacted.Areas)
		if err != nil {
			return nil, err
		}
		redactions[page.Index] = pdfwrite.Redaction{Annots: page.Deleted, Picture: &picture}
	}
	for _, page := range r.state.Struck {
		if same, err := r.sameSource(ctx, p.source, page.Source); err != nil {
			return nil, err
		} else if same {
			struck[page.Index] = append(slices.Clone(struck[page.Index]), page.Areas...)
		}
	}
	if len(struck) == 0 {
		return redactions, nil
	}
	var others []int
	for _, page := range r.state.Pages {
		if page.Redacted != nil {
			continue
		}
		if same, err := r.sameSource(ctx, p.source, page.Source); err != nil {
			return nil, err
		} else if same {
			others = append(others, page.Index)
		}
	}
	slices.Sort(others)
	contents, not, also, err := pdfwrite.Strip(ctx, file.Reader(), file.Password(), pdfwrite.Stripping{Areas: areas, Black: black, Struck: struck, Others: slices.Compact(others)})
	var partly *pdfwrite.PartlyShown
	if errors.As(err, &partly) {
		pages, err := r.showing(ctx, p, partly.Pages, false)
		if err != nil {
			return nil, err
		}
		return nil, &Error{code: CodeRedact, message: partly.Error(), Reason: ReasonPartlyShown, Pages: pages}
	}
	if err != nil {
		return nil, err
	}
	pages, err := r.showing(ctx, p, also, true)
	if err != nil {
		return nil, err
	}
	for _, page := range pages {
		r.also[page] = true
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
func (r *removal) finish(ctx context.Context, data []byte, password string, encrypted bool) ([]byte, error) {
	var err error
	if r.before, err = engine.NewSource(bytes.NewReader(data), int64(len(data)), password); err != nil {
		return nil, err
	}
	r.made = append(r.made, r.before)
	cleaned, err := pdfwrite.Clean(ctx, r.before.Reader(), password, encrypted)
	if err != nil {
		return nil, err
	}
	r.guessed, r.wrote, r.report = cleaned.Guessed, cleaned.Wrote, cleaned.Before
	file, err := engine.NewSource(cleaned.File, cleaned.File.Size(), password)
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

// sameSource says whether two sources have the same bytes.
func (r *removal) sameSource(ctx context.Context, a, b string) (bool, error) {
	pair := [2]string{min(a, b), max(a, b)}
	if same, known := r.same[pair]; known || a == b {
		return same || a == b, nil
	}
	one, other := r.Source(a), r.Source(b)
	if one == nil || other == nil {
		return false, noDocument(r.ID)
	}
	r.same[pair] = one.Size() == other.Size() && sameBytes(one.Reader(), other.Reader())
	return r.same[pair], ctx.Err()
}

// struck returns the pages of a source, or of one with the same bytes, that something was redacted on.
func (r *removal) struck(ctx context.Context, source string) (pages []int, err error) {
	for _, page := range r.state.Struck {
		if same, err := r.sameSource(ctx, source, page.Source); err != nil {
			return nil, err
		} else if same && !slices.Contains(pages, page.Index) {
			pages = append(pages, page.Index)
		}
	}
	return pages, nil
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
	struck, err := r.struck(ctx, r.base)
	if err != nil {
		return err
	}
	originals := []pdfwrite.Original{{File: r.originals[part{r.base, 0}].Reader(), Password: password, Fields: r.fields[r.base], Struck: struck}}
	pages := make([]pdfwrite.Traced, len(r.state.Pages))
	var redacted []int
	for i, page := range r.state.Pages {
		at, known := places[r.parts[i]]
		if !known {
			at = len(originals)
			places[r.parts[i]] = at
			original := r.originals[r.parts[i]]
			if struck, err = r.struck(ctx, r.parts[i].source); err != nil {
				return err
			}
			originals = append(originals, pdfwrite.Original{
				File: original.Reader(), Password: original.Password(), Fields: r.fields[r.parts[i].source], Struck: struck,
			})
		}
		pages[i] = pdfwrite.Traced{File: at, Index: page.Index}
		if page.Redacted != nil {
			redaction := r.pages[r.parts[i]][page.Index]
			pages[i].Redaction = &redaction
			redacted = append(redacted, i)
		}
	}
	failed := &unkeepable{}
	if err := pdfwrite.Leftovers(ctx, originals, r.before.Reader(), result.Reader(), r.wrote, password, pages); err != nil {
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
		if done > 0 {
			r.tell(stepCheck, done)
		}
		page, original, content := r.state.Pages[i], r.originals[r.parts[i]], pages[i].Redaction.Content
		if content == nil {
			err = engine.CheckRedaction(ctx, r.store.Engine, original, page.Index, result, i, page.Redacted.Areas)
		} else {
			err = engine.CheckRemoval(ctx, r.store.Engine, original, page.Index, r.before, result, i, page.Redacted.Areas, content.Changed, content.Unseen, checked(page.Redacted)...)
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
	for _, i := range r.guessed {
		if r.state.Pages[i].Redacted != nil {
			continue // it was looked at
		}
		if same, err := r.looksAlike(ctx, r.before, i, result, i, r.state.Pages[i], 0); err != nil {
			return err
		} else if !same {
			return newError(CodeRedact, "page %d would look different", i+1)
		}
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
	// AlsoOn are the pages, in their order, that still show a picture or form with the part of it that is in an area.
	AlsoOn []string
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
	LayerNames  bool `json:"layerNames"`
	Scripts     bool `json:"scripts"`
	// Found are the places outside of the pages that have a removed word, as pdfwrite.Extras has them.
	Found []string `json:"found"`
	// Pages are those that still have all of what was marked together, also where nobody can see it.
	Pages []string `json:"pages"`
}

// CheckRedaction makes the file that saving would write after the marks were applied, and proves that nothing is left in
// it. A save right after that takes this file. A new check of a document ends the one before.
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
		s.stopCheck, s.proven = &stop, nil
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
		var (
			also     map[string]bool
			stays    Stays
			unread   error
			searched sync.WaitGroup
		)
		searching, stopSearch := context.WithCancel(ctx)
		data, _, err := s.build(ctx, next, EffectCopy, true, func(r *removal, data []byte) {
			also = maps.Clone(r.also)
			searched.Go(func() { stays, unread = s.stays(searching, next, op, data) })
		})
		if err != nil {
			stopSearch()
		}
		searched.Wait()
		stopSearch()
		var failed *unkeepable
		if errors.As(err, &failed) && ctx.Err() == nil {
			before, exact := len(pictures), false
			for _, page := range op.Pages {
				// A black box of another length than its area is tried as large as the area first.
				if slices.Contains(failed.pages, page.Page) && len(page.Paint) > 0 {
					at := state.Page(page.Page)
					s.keepExact(at.Source, at.Index, page.Paint)
					exact = true
					continue
				}
				if slices.Contains(failed.pages, page.Page) && !slices.Contains(pictures, page.Page) {
					pictures = append(pictures, page.Page)
				}
			}
			if exact || len(pictures) > before {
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
		found.AlsoOn = []string{}
		for _, page := range next.Pages {
			if also[page.ID] {
				found.AlsoOn = append(found.AlsoOn, page.ID)
			}
		}
		if found.Stays = stays; unread != nil {
			return RedactionCheck{}, unread
		}
		s.remember(snap.Rev, next, data)
		return found, nil
	}
}

// StopRedactionCheck ends the running check, which answers that it was canceled. Of one that is over it forgets the file.
func (s *Session) StopRedactionCheck() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.proven = nil
	if s.stopCheck != nil {
		(*s.stopCheck)()
	}
}

func (s *Session) stays(ctx context.Context, state *doc.State, op *doc.RedactApply, data []byte) (Stays, error) {
	stays := Stays{Found: []string{}, Pages: []string{}}
	contents, err := s.Outline(ctx)
	if err != nil {
		return stays, err
	}
	opened := s.Source(s.base)
	if opened == nil {
		return stays, noDocument(s.ID)
	}
	words, err := s.redactedWords(ctx, state, op)
	if err != nil {
		return stays, err
	}
	var (
		extras pdfwrite.Extras
		failed error
		read   sync.WaitGroup
	)
	read.Go(func() { extras, failed = pdfwrite.FindExtras(ctx, bytes.NewReader(data), opened.Password()) })
	has, err := s.pagesWith(ctx, len(state.Pages), data, opened.Password(), words)
	read.Wait()
	if ctx.Err() != nil {
		return stays, ctx.Err()
	}
	if failed != nil {
		return stays, newError(CodeRedact, "what stays in the file can't be read")
	}
	if err != nil {
		return stays, err
	}
	meta := []string{state.Meta.Title, state.Meta.Author, state.Meta.Subject, state.Meta.Keywords}
	titles := make([]string, len(contents))
	for i, item := range contents {
		titles[i] = item.Title
	}
	stays.Properties = strings.Join(slices.Concat(meta, extras.Texts[pdfwrite.InProperties]), "") != ""
	stays.Contents = len(contents) > 0
	stays.Attachments, stays.Layers = extras.Attachments, extras.HiddenLayers
	stays.LayerNames, stays.Scripts = extras.LayerNames, extras.Scripts
	extras.Texts[pdfwrite.InProperties] = append(extras.Texts[pdfwrite.InProperties], meta...)
	extras.Texts[pdfwrite.InContents] = append(extras.Texts[pdfwrite.InContents], titles...)
	first := []string{pdfwrite.InProperties, pdfwrite.InContents}
	for _, name := range slices.Concat(first, slices.Sorted(maps.Keys(extras.Texts))) {
		if !slices.Contains(stays.Found, name) && slices.ContainsFunc(extras.Texts[name], words.in) {
			stays.Found = append(stays.Found, name)
		}
	}
	for i, page := range state.Pages {
		if has[i] || slices.ContainsFunc(extras.Tags[i], words.onPage) {
			stays.Pages = append(stays.Pages, page.ID)
		}
	}
	return stays, nil
}

// pagesWith says which pages of the finished file still have a marked text in their content.
func (s *Session) pagesWith(ctx context.Context, count int, data []byte, password string, words removedWords) ([]bool, error) {
	has := make([]bool, count)
	if !words.anyThere() {
		return has, nil
	}
	file, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), password)
	if err != nil {
		return nil, err
	}
	defer s.store.Engine.Forget(file)
	// Both go through the whole file, so they do it side by side.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var (
		hidden [][]string
		failed error
		read   sync.WaitGroup
	)
	read.Go(func() {
		if hidden, failed = pdfwrite.Descriptions(ctx, file.Reader(), password); failed != nil {
			stop()
		}
	})
	for i := range has {
		if err = s.store.Engine.With(ctx, file, engine.Background, func(d engine.Doc) error {
			text, err := d.Text(i)
			has[i] = words.onPage(string(text.Runes))
			return err
		}); err != nil {
			stop()
			break
		}
	}
	read.Wait()
	if failed != nil && !errors.Is(failed, context.Canceled) || err == nil {
		err = failed
	}
	if err != nil {
		return nil, err
	}
	for i := range has {
		has[i] = has[i] || slices.ContainsFunc(hidden[i], words.onPage)
	}
	return has, nil
}

const (
	shortestWord = 5 // letters of a word that is looked for elsewhere
	// What was marked as a whole is told when it is shorter. On other pages it has to be long enough to mean something.
	shortestWhole = 3
	shortestThere = 5

	mostApart = 500 // areas of a page that are looked at one by one
)

// removedWords are what the check looks for elsewhere.
type removedWords struct {
	words map[string]bool // those with a letter in an area, and those of fields that lose their value
	whole map[string]bool // what was marked together, without spaces and signs
}

func (r removedWords) add(text string, whole bool) {
	parts := partsOf(text)
	for _, word := range parts {
		if len([]rune(word)) >= shortestWord {
			r.words[word] = true
		}
	}
	if all := strings.Join(parts, ""); whole && len([]rune(all)) >= shortestWhole {
		r.whole[all] = true
	}
}

func (r removedWords) in(text string) bool {
	parts := partsOf(text)
	return slices.ContainsFunc(parts, func(word string) bool { return r.words[word] }) || r.together(parts, shortestWhole)
}

// anyThere tells whether something is long enough to look for on other pages.
func (r removedWords) anyThere() bool {
	for whole := range r.whole {
		if len([]rune(whole)) >= shortestThere {
			return true
		}
	}
	return false
}

func (r removedWords) onPage(text string) bool { return r.together(partsOf(text), shortestThere) }

// together tells whether some parts that follow each other are something that was marked.
func (r removedWords) together(parts []string, shortest int) bool {
	longest := 0
	starts := map[rune]bool{}
	for whole := range r.whole {
		if len([]rune(whole)) >= shortest {
			longest = max(longest, len(whole))
			starts[[]rune(whole)[0]] = true
		}
	}
	for i, part := range parts {
		if !starts[[]rune(part)[0]] {
			continue
		}
		all := ""
		for _, next := range parts[i:] {
			if all += next; len(all) > longest {
				break
			}
			if r.whole[all] && len([]rune(all)) >= shortest {
				return true
			}
		}
	}
	return false
}

func (s *Session) redactedWords(ctx context.Context, state *doc.State, op *doc.RedactApply) (removedWords, error) {
	words := removedWords{map[string]bool{}, map[string]bool{}}
	for _, redacted := range op.Pages {
		page := state.Page(redacted.Page)
		var text engine.PageText
		if err := s.store.Engine.With(ctx, s.Source(page.Source), engine.Background, func(d engine.Doc) (err error) {
			text, err = d.Text(page.Index)
			return err
		}); err != nil {
			return words, err
		}
		in := func(i int) bool {
			return slices.ContainsFunc(redacted.Areas, func(a [4]float64) bool { return within(text.Boxes[i], a) })
		}
		for start := 0; start < len(text.Runes); start++ {
			end, touched := start, false
			for ; end < len(text.Runes) && isLetter(text.Runes[end]); end++ {
				touched = touched || in(end)
			}
			if touched {
				words.add(string(text.Runes[start:end]), false)
			}
			start = end
		}
		if len(redacted.Areas) <= mostApart {
			for _, a := range redacted.Areas {
				var inside []rune
				for i, r := range text.Runes {
					if within(text.Boxes[i], a) {
						inside = append(inside, r)
					}
				}
				words.add(string(inside), true)
			}
		}
		marked := []rune{}
		for i := range len(text.Runes) + 1 {
			switch {
			case i < len(text.Runes) && in(i):
				marked = append(marked, text.Runes[i])
			case i < len(text.Runes) && text.Runes[i] <= ' ':
				marked = append(marked, ' ')
			default:
				words.add(string(marked), true)
				marked = marked[:0]
			}
		}
	}
	_, values, _ := op.Lost()
	for _, value := range values {
		words.add(value, true)
	}
	return words, nil
}

func within(box, area [4]float64) bool {
	x, y := (box[0]+box[2])/2, (box[1]+box[3])/2
	return x >= area[0] && x <= area[2] && y >= area[1] && y <= area[3]
}

func isLetter(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) }

// partsOf returns the words and numbers of a text.
func partsOf(text string) (parts []string) {
	for _, part := range strings.FieldsFunc(text, func(r rune) bool { return !isLetter(r) }) {
		parts = append(parts, strings.ToLower(part))
	}
	return parts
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
