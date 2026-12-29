package session

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdfwrite"
)

// The codes are part of the socket API.
const (
	CodeChanged = "CHANGED"
	CodeAccess  = "EACCES"
	CodeSpace   = "NOSPACE"
	CodeIO      = "EIO"
	CodeUnbuilt = "UNBUILT" // no right file can be made of the document, wherever it goes
	CodeReopen  = "REOPEN"  // what was opened can't be read any more
)

type SaveOptions struct {
	Path          string
	Overwrite     bool // although another program changed the file
	ConfirmSigned bool
}

type SaveResult struct {
	Path, Title string
	SavedRev    int
	// Redacted is the new file as a document, when something was redacted. The saved one is closed.
	Redacted *Session
}

// Save builds the file anew from the opened ones each time and checks it before anything on disk changes. Editing can
// go on meanwhile.
func (s *Session) Save(ctx context.Context, o SaveOptions) (result SaveResult, err error) {
	s.saving.Lock()
	defer s.saving.Unlock()
	snap, redacted := s.still()
	defer s.resume()
	defer func() {
		if code := codeOf(err); code != CodeNeedsName {
			s.forgetProven()
		}
	}()
	path, err := s.target(snap, o.Path)
	if err != nil {
		return SaveResult{}, err
	}
	moved := path != snap.Path
	result = SaveResult{Path: path, Title: title(path), SavedRev: snap.Rev}
	effect := EffectCopy
	if !moved {
		effect = EffectFile
		current, err := s.changedOnDisk(ctx, snap)
		switch {
		case err != nil:
			return SaveResult{}, err
		case current == differs && !o.Overwrite:
			return SaveResult{}, errChanged
		case current == same && !s.dirty(snap.State):
			return result, nil
		case current == same:
			// Only its time was new, so the last look needn't compare the content again.
			snap.Identity = s.Snapshot().Identity
		}
	}
	var reopened *Session
	data, err := s.proved(ctx, snap.State, effect, o.ConfirmSigned)
	anew := true
	if err == nil && data == nil {
		data, anew, err = s.build(ctx, snap.State, effect, o.ConfirmSigned, nil)
	}
	if err != nil {
		return SaveResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return SaveResult{}, err
	}
	if redacted {
		// What can't be opened again isn't written.
		next, err := s.reopened(ctx, snap, data)
		if err != nil {
			return SaveResult{}, err
		}
		defer func() {
			if result.Redacted == nil {
				s.store.release(next)
			}
		}()
		reopened = next
	}

	if moved {
		if err := s.reserve(path); err != nil {
			return SaveResult{}, err
		}
		defer s.written()
	} else if s.isClosed() {
		return SaveResult{}, noDocument(s.ID)
	}
	allowed := always
	if !moved && !o.Overwrite {
		allowed = func() error { return s.unchanged(ctx, snap) }
	}
	// The app doesn't end between the write and the entry about it, or the document would come back as unsaved.
	s.store.running.Add(1)
	defer s.store.running.Done()
	if err := s.ctx.Err(); err != nil {
		return SaveResult{}, err // Shutdown may not have waited for this
	}
	identity, err := s.write(path, data, snap.Path, allowed)
	if err != nil {
		return SaveResult{}, err
	}
	if redacted {
		s.giveWay(reopened, path, identity)
		result.Redacted = reopened
		return result, nil
	}
	// The file is written, so ctx no longer matters.
	written, _ := engine.ChecksumOf(context.Background(), bytes.NewReader(data))
	s.mu.Lock()
	s.onFile = &written
	s.unsigned = anew && s.info.Signatures > 0
	// The file has no signature left to ask about.
	s.agreed = s.agreed || s.unsigned
	s.mu.Unlock()
	s.Saved(snap, path, identity)
	return result, nil
}

var (
	errChanged = newError(CodeChanged, "another program changed the file")
	errOpen    = newError(CodeInvalid, "the file is open as another document")
)

func (s *Session) dirty(state *doc.State) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.history.Dirty() || s.history.State() != state
}

func isGone(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}

func (s *Session) target(snap Snapshot, path string) (string, error) {
	s.mu.Lock()
	closed, own := s.closed, s.place()
	s.mu.Unlock()
	switch {
	case closed:
		return "", noDocument(s.ID)
	case path == "" && redacts(snap.State):
		return "", newError(CodeNeedsName, "a redacted document is saved under a name that the user chose")
	case path == "" && snap.Path == "":
		return "", newError(CodeInvalid, "the document has no file yet")
	case path == "":
		return snap.Path, nil
	case !filepath.IsAbs(path):
		return "", newError(CodeInvalid, "path %q is not absolute", path)
	}
	p, _ := placeOf(path)
	switch other := s.store.at(p); {
	case other != nil && other != s:
		return "", errOpen
	case other == s && (p.sameName(own) || p.linked && !isGone(snap.Path)):
		// Another name for the same file still means the document's own.
		return snap.Path, nil
	}
	// The document's file may have been renamed to this.
	return p.path, nil
}

// Whatever can be added behind the opened file is, since that keeps signatures. Page changes write it anew, so nothing
// of a deleted page stays. anew tells which. removed, when it isn't nil, gets what a redaction found out, and
// the file before it is proven.
func (s *Session) build(ctx context.Context, state *doc.State, effect Effect, confirmed bool, removed func(*removal, []byte)) (data []byte, anew bool, err error) {
	if err := s.awaitSignatures(ctx); err != nil {
		return nil, false, err
	}
	s.mu.Lock()
	info := s.info
	s.mu.Unlock()
	files, release, err := s.files(ctx, state)
	if err != nil {
		return nil, false, err
	}
	defer release()
	// The signature may forbid to add the looks drawn for the screen. On paper they can't break it.
	looks := info
	if effect == effectPaper {
		looks.Signatures = 0
	}
	changes, edited, err := s.changes(ctx, state, looks)
	if err != nil {
		return nil, false, err
	}
	base := files[s.base]
	unmoved, err := s.unmoved(ctx, base, state)
	if err != nil {
		return nil, false, err
	}
	redacted := redacts(state)
	unmoved = unmoved && !redacted
	if unmoved && !edited {
		opened := s.Source(s.base)
		if opened == nil {
			return nil, false, noDocument(s.ID)
		}
		data := make([]byte, opened.Size())
		_, err := io.ReadFull(opened.Reader(), data)
		return data, false, err
	}
	// Transparency came with 1.4.
	if unmoved && !info.Rebuilt && info.Version >= "1.4" {
		data, err := s.add(ctx, state, files, changes, info)
		switch {
		case err == nil:
			return data, false, nil
		case ctx.Err() != nil:
			return nil, false, ctx.Err()
		case errors.Is(err, pdfwrite.ErrDraw):
			return nil, false, DrawError(err)
		case errors.Is(err, pdfwrite.ErrTooLarge):
			return nil, false, tooLarge(err)
		}
		log.Warnf("%s can't be added to and is written anew: %v", s.ID, err)
	}

	s.mu.Lock()
	err = s.signatureGuard(breachRewrite, effect, confirmed)
	s.mu.Unlock()
	if err != nil {
		return nil, false, err
	}
	data, err = s.rewrite(ctx, state, files, changes, edited, info, removed)
	if redacted {
		err = refused(ctx, err)
	}
	return data, true, err
}

func (s *Session) add(ctx context.Context, state *doc.State, files map[string]*engine.Source, changes pdfwrite.Changes, info engine.DocInfo) ([]byte, error) {
	base := files[s.base]
	// A certified document may allow annotations and still forbid touching its description.
	if info.Signatures == 0 || changes.Info.New != changes.Info.Old {
		changes.Info.Modified = time.Now()
	}
	data, original, err := pdfwrite.Append(ctx, base.Reader(), base.Password(), changes)
	if err != nil {
		return nil, err
	}
	result := inspect(ctx, data, base.Password())
	written, err := s.verify(ctx, state, data, base.Password(), nil)
	if err != nil {
		return nil, err
	}
	if written.Rebuilt || written.Signatures != info.Signatures {
		return nil, newError(CodeUnbuilt, "the added part can't be read back")
	}
	if err := sameProtection(info, written); err != nil {
		return nil, err
	}
	originals := inspections{s.base: func() (pdfwrite.Report, error) { return original, nil }}
	if err := s.compare(ctx, state, files, data, originals, result, true); err != nil {
		return nil, err
	}
	return data, s.complete(ctx, state, files, originals, result)
}

func (s *Session) rewrite(ctx context.Context, state *doc.State, files map[string]*engine.Source, changes pdfwrite.Changes, edited bool, info engine.DocInfo, removed func(*removal, []byte)) ([]byte, error) {
	originals, stop := s.inspectSources(ctx, files)
	defer stop()
	password := files[s.base].Password()
	var made []*engine.Source
	defer func() {
		for _, file := range made {
			s.store.Engine.Forget(file)
		}
	}()
	kept, err := s.keptPages(ctx, state, files[s.base])
	if err != nil {
		return nil, err
	}
	base := files[s.base]
	redaction, err := s.removal(ctx, state)
	if err != nil {
		return nil, err
	}
	defer redaction.release()
	if redaction != nil {
		redaction.tell(stepRemove, 0)
		if base, err = redaction.prepare(ctx, part{s.base, 0}, base, kept); err != nil {
			return nil, err
		}
	} else if info.Encrypted || slices.Contains(kept, false) || s.reorders(state) && loses(originals[s.base]) {
		base, changes.Metadata, err = s.prepared(ctx, base, pdfwrite.Preparation{Encrypted: info.Encrypted, Kept: kept, TakeMetadata: info.Encrypted})
		if err != nil {
			return nil, err
		}
		made = append(made, base)
	}
	plan := engine.Assembly{Base: base, Pages: make([]engine.AssemblyPage, len(state.Pages))}
	origins := map[part]*pdfwrite.Origin{}
	copied := map[part]*engine.Source{}
	imported := s.imported(state)
	for i, page := range state.Pages {
		file := base
		if imported[i] {
			from := part{page.Source, 1}
			if redaction != nil {
				from = redaction.parts[i]
			}
			if copied[from] == nil {
				prepared, readable, err := s.copyFrom(ctx, redaction, from, files[page.Source], originals[page.Source], info.Encrypted)
				if err != nil {
					return nil, err
				}
				if redaction == nil {
					made = append(made, prepared)
				}
				copied[from] = prepared
				origins[from] = &pdfwrite.Origin{File: readable.Reader(), Password: prepared.Password()}
			}
			file = copied[from]
			changes.Pages[i].Origin = origins[from]
		}
		plan.Pages[i] = engine.AssemblyPage{Source: file, Index: page.Index, Rotation: page.Rotation}
	}
	if redaction != nil {
		redaction.tell(stepWrite, 0)
	}
	var assembled bytes.Buffer
	if err := s.store.Engine.Assemble(ctx, plan, &assembled); err != nil {
		return nil, err
	}
	pages := assembled.Bytes()
	changes.Info.Modified = time.Now()
	data, _, err := pdfwrite.Append(ctx, io.NewSectionReader(bytes.NewReader(pages), 0, int64(len(pages))), password, changes)
	switch {
	case errors.Is(err, pdfwrite.ErrDraw):
		return nil, DrawError(err)
	case errors.Is(err, pdfwrite.ErrTooLarge):
		return nil, tooLarge(err)
	case err != nil && (edited || len(origins)+len(changes.Metadata) > 0):
		return nil, newError(CodeUnbuilt, "add the changes: %v", err)
	case err != nil:
		log.Warnf("%s is saved without a new date of change: %v", s.ID, err)
		data = pages
	}
	if redaction != nil {
		if data, err = redaction.finish(ctx, data, password, info.Encrypted); err != nil {
			return nil, err
		}
	}
	proving := func() error { return nil }
	if redaction != nil {
		redaction.tell(stepCheck, 0)
		// Other steps only read the file, so nothing waits for this one.
		ctx, stop := context.WithCancel(ctx)
		proof := make(chan error, 1)
		go func() { proof <- redaction.prove(ctx, data, password) }()
		proving = sync.OnceValue(func() error { return <-proof })
		defer func() {
			stop()
			_ = proving()
		}()
		if removed != nil {
			removed(redaction, data)
		}
	}
	result := inspect(ctx, data, password)
	written, err := s.verify(ctx, state, data, password, originals)
	if err != nil {
		return nil, err
	}
	if err := sameProtection(info, written); err != nil {
		return nil, err
	}
	if err := s.compare(ctx, state, files, data, originals, result, true); err != nil {
		return data, err
	}
	if redaction != nil {
		result = func() (pdfwrite.Report, error) { return redaction.report, nil }
	}
	if _, err := result(); err != nil && s.reorders(state) {
		return data, newError(CodeUnbuilt, "nobody can tell whether all pages kept their content: %v", err)
	}
	if err := s.complete(ctx, state, files, originals, result); err != nil {
		return data, err
	}
	return data, proving()
}

// copyFrom returns the file that pages are copied from, and the one that says what belongs to them.
func (s *Session) copyFrom(ctx context.Context, redaction *removal, from part, file *engine.Source, original inspection, encrypted bool) (prepared, readable *engine.Source, err error) {
	if redaction != nil {
		prepared, err = redaction.prepare(ctx, from, file, nil)
		return prepared, prepared, err
	}
	if prepared, err = s.toCopyFrom(ctx, file, original, encrypted); err != nil {
		return nil, nil, err
	}
	if _, err := original(); err != nil {
		return prepared, prepared, nil // put together, so that it can be read
	}
	return prepared, file, nil
}

// True for the pages of other files, and for pages of its own that are used once more.
func (s *Session) imported(state *doc.State) []bool {
	imported, used := make([]bool, len(state.Pages)), map[int]bool{}
	for i, page := range state.Pages {
		imported[i] = page.Source != s.base || used[page.Index]
		if !imported[i] {
			used[page.Index] = true
		}
	}
	return imported
}

// reorders says whether a page is at another place among the others of the file, or one of another file is among them.
func (s *Session) reorders(state *doc.State) bool {
	last := -1
	for i, imported := range s.imported(state) {
		if imported || state.Pages[i].Index < last {
			return true
		}
		last = state.Pages[i].Index
	}
	return false
}

// loses says whether PDFium would take something from pages of a file whose order changes. When only PDFium can read the
// file nobody knows.
func loses(original inspection) bool {
	report, err := original()
	return err != nil || report.Inherits
}

func (s *Session) keptPages(ctx context.Context, state *doc.State, base *engine.Source) ([]bool, error) {
	boxes, _, err := s.store.describe(ctx, base)
	if err != nil {
		return nil, err
	}
	kept := make([]bool, len(boxes))
	for _, page := range state.Pages {
		if page.Source == s.base && page.Index < len(kept) {
			kept[page.Index] = true
		}
	}
	return kept, nil
}

// It returns the file in the form that pages are copied from, as a source of its own.
func (s *Session) toCopyFrom(ctx context.Context, file *engine.Source, original inspection, encrypted bool) (*engine.Source, error) {
	report, err := original()
	missing := slices.ContainsFunc(report.Missing, func(count int) bool { return count > 0 })
	if err == nil && !missing && !report.Gaps && (!encrypted || len(report.Metadata) == 0) {
		return engine.NewSource(file.Reader(), file.Size(), file.Password())
	}
	_, info, err := s.store.describe(ctx, file)
	if err != nil {
		return nil, err
	}
	prepared, _, err := s.prepared(ctx, file, pdfwrite.Preparation{Encrypted: info.Encrypted, TakeMetadata: encrypted, DropMetadata: true})
	return prepared, err
}

// prepared leaves out what must not get into the new file.
func (s *Session) prepared(ctx context.Context, file *engine.Source, p pdfwrite.Preparation) (*engine.Source, pdfwrite.Metadata, error) {
	from := file.Reader()
	data, taken, err := pdfwrite.Prepare(ctx, from, file.Password(), p)
	if err != nil && ctx.Err() == nil && !errors.Is(err, pdfwrite.ErrTooLarge) && !errors.Is(err, pdfwrite.ErrNoID) {
		// A damaged file has to be put together first. That leaves its descriptions in plain text.
		p.DropMetadata = true
		if from, err = s.putTogether(ctx, file); err != nil {
			return nil, nil, err
		}
		data, taken, err = pdfwrite.Prepare(ctx, from, file.Password(), p)
	}
	switch {
	case ctx.Err() != nil:
		return nil, nil, ctx.Err()
	case errors.Is(err, pdfwrite.ErrTooLarge):
		return nil, nil, tooLarge(err)
	case errors.Is(err, pdfwrite.ErrNoID):
		return nil, nil, newError(CodeUnbuilt, "pages of this file can't be changed: %v", err)
	case err != nil && p.TakeMetadata:
		return nil, nil, newError(CodeUnbuilt, "the descriptions in the file can't be encrypted: %v", err)
	case err != nil:
		log.Warnf("%s: a file is used as it is, with form values and tags of deleted pages: %v", s.ID, err)
		data = file.Reader()
	case data == nil:
		data = from
	}
	cleaned, err := engine.NewSource(data, data.Size(), file.Password())
	return cleaned, taken, err
}

func (s *Session) putTogether(ctx context.Context, file *engine.Source) (*io.SectionReader, error) {
	boxes, _, err := s.store.describe(ctx, file)
	if err != nil {
		return nil, err
	}
	plan := engine.Assembly{Base: file}
	for i := range boxes {
		plan.Pages = append(plan.Pages, engine.AssemblyPage{Source: file, Index: i})
	}
	var whole bytes.Buffer
	if err := s.store.Engine.Assemble(ctx, plan, &whole); err != nil {
		return nil, err
	}
	return io.NewSectionReader(bytes.NewReader(whole.Bytes()), 0, int64(whole.Len())), nil
}

func tooLarge(err error) error { return newError(engine.CodeTooLarge, "%v", err) }

func sameProtection(before, after engine.DocInfo) error {
	if before.Encrypted != after.Encrypted || before.Permissions != after.Permissions {
		return newError(CodeUnbuilt, "the new file isn't protected like the opened one")
	}
	return nil
}

// The files are in the form that can be written from. release lets go of what was made for that.
func (s *Session) files(ctx context.Context, state *doc.State) (files map[string]*engine.Source, release func(), err error) {
	files = map[string]*engine.Source{s.base: s.Source(s.base)}
	for _, page := range state.Pages {
		if files[page.Source] == nil {
			files[page.Source] = s.Source(page.Source)
		}
	}
	var made []*engine.Source
	release = func() {
		for _, file := range made {
			s.store.Engine.Forget(file)
		}
	}
	for id, file := range files {
		if file == nil {
			release()
			return nil, nil, noDocument(s.ID)
		}
		if intact, err := file.Intact(ctx); err != nil || !intact {
			release()
			if err != nil {
				return nil, nil, err
			}
			return nil, nil, newError(CodeReopen, "another program wrote into the opened file %s, open the file again", id)
		}
		if err := pdfwrite.CheckSize(ctx, file.Reader()); errors.Is(err, pdfwrite.ErrTooLarge) {
			release()
			return nil, nil, tooLarge(err)
		}
		changed, err := pdfwrite.WithEncryptionObject(file.Reader())
		if err != nil {
			// Left to PDFium, which puts damaged files together.
			log.Warnf("%s: trailer of source %s: %v", s.ID, id, err)
		}
		if changed == nil {
			continue
		}
		if files[id], err = engine.NewSource(changed, changed.Size(), file.Password()); err != nil {
			release()
			return nil, nil, err
		}
		made = append(made, files[id])
	}
	return files, release, nil
}

// The pages are those of the opened file, in the same order and not turned.
func (s *Session) unmoved(ctx context.Context, base *engine.Source, state *doc.State) (bool, error) {
	for i, page := range state.Pages {
		if page.Source != s.base || page.Index != i || page.Rotation%4 != 0 {
			return false, nil
		}
	}
	boxes, _, err := s.store.describe(ctx, base)
	return len(boxes) == len(state.Pages), err
}

func (st *Store) describe(ctx context.Context, file *engine.Source) ([]engine.PageBox, engine.DocInfo, error) {
	type description struct {
		boxes []engine.PageBox
		info  engine.DocInfo
	}
	read := make(chan description, 1)
	err := st.Engine.With(ctx, file, engine.Background, func(d engine.Doc) error {
		boxes, err := d.Pages()
		if err != nil {
			return err
		}
		info, err := d.Info()
		read <- description{boxes, info}
		return err
	})
	if err != nil {
		return nil, engine.DocInfo{}, err
	}
	found := <-read
	return found.boxes, found.info, nil
}

func touched(page *doc.Page) bool { return len(page.Added)+len(page.Changed)+len(page.Deleted) > 0 }

// edited says whether there is anything to write besides the pages.
func (s *Session) changes(ctx context.Context, state *doc.State, info engine.DocInfo) (changes pdfwrite.Changes, edited bool, err error) {
	changes = pdfwrite.Changes{Pages: make([]pdfwrite.Page, len(state.Pages)), Info: pdfwrite.Info{
		Old: fileMeta(info), New: state.Meta,
		Creator: info.Creator, Producer: info.Producer, Created: info.Created,
	}, Encrypted: info.Encrypted}
	edited = changes.Info.Old != changes.Info.New
	for i, page := range state.Pages {
		if info.Signatures > 0 {
			page = withoutLooks(page)
		}
		changes.Pages[i].Page = page
		if !touched(page) {
			continue
		}
		edited = true
		file, err := s.filePage(ctx, engine.Background, page)
		if err != nil {
			return changes, false, err
		}
		changes.Pages[i].Originals = file.annots
	}
	return changes, edited, nil
}

// verify opens the finished file the way it will be opened later.
func (s *Session) verify(ctx context.Context, state *doc.State, data []byte, password string, originals inspections) (engine.DocInfo, error) {
	file, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), password)
	if err != nil {
		return engine.DocInfo{}, err
	}
	defer s.store.Engine.Forget(file)
	boxes, info, err := s.store.describe(ctx, file)
	if err != nil {
		return info, err
	}
	if len(boxes) != len(state.Pages) {
		return info, newError(CodeUnbuilt, "the new file has %d pages instead of %d", len(boxes), len(state.Pages))
	}
	info = engine.WithSignatures(ctx, file, info)
	imported := s.imported(state)
	const tolerance = 0.01
	for i, page := range state.Pages {
		width, height := page.Size()
		if math.Abs(boxes[i].Width-width) > tolerance || math.Abs(boxes[i].Height-height) > tolerance {
			return info, newError(CodeUnbuilt, "page %d of the new file has the wrong size", i+1)
		}
		if !touched(page) {
			continue
		}
		original, err := s.filePage(ctx, engine.Background, page)
		if err != nil {
			return info, err
		}
		read := make(chan []engine.RawAnnot, 1)
		if err := s.store.Engine.With(ctx, file, engine.Background, func(d engine.Doc) error {
			annots, err := d.Annots(i)
			read <- annots
			return err
		}); err != nil {
			return info, err
		}
		count := len(original.annots)
		if wait := originals[page.Source]; wait != nil && imported[i] {
			if report, err := wait(); err == nil && page.Index < len(report.Missing) {
				count -= report.Missing[page.Index]
			}
		}
		if !holds(<-read, count, page) {
			return info, newError(CodeUnbuilt, "page %d of the new file lacks annotations", i+1)
		}
	}
	return info, s.verifyForm(ctx, state, data, password)
}

// The kept ones of the file come first, then the added ones.
func holds(annots []engine.RawAnnot, originals int, page *doc.Page) bool {
	kept := originals - len(page.Deleted)
	if len(annots) != min(kept+len(page.Added), engine.MaxAnnots) {
		// Only so many are read, so for a page with more this can't be checked.
		return originals >= engine.MaxAnnots
	}
	for i := kept; i < len(annots); i++ {
		if annots[i].Name != page.Added[i-kept].NM {
			return false
		}
	}
	return true
}

// inspection waits until pdfcpu has read the file.
type inspection func() (pdfwrite.Report, error)

type inspections map[string]inspection

// pdfcpu reads the finished file while PDFium does the same.
func inspect(ctx context.Context, data []byte, password string) inspection {
	return inBackground(func() (pdfwrite.Report, error) { return pdfwrite.Inspect(ctx, bytes.NewReader(data), password) })
}

func inBackground(read inspection) inspection {
	var (
		report pdfwrite.Report
		err    error
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		report, err = read()
	}()
	return func() (pdfwrite.Report, error) {
		<-done
		return report, err
	}
}

// What is in the sources never changes, so they are read once, while the new file is made. stop waits until none is
// read any more.
func (s *Session) inspectSources(ctx context.Context, files map[string]*engine.Source) (found inspections, stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	found = inspections{}
	for id, file := range files {
		s.mu.Lock()
		src := s.sources[id]
		s.mu.Unlock()
		found[id] = inBackground(func() (pdfwrite.Report, error) {
			if src != nil {
				src.mu.Lock()
				known := src.report
				src.mu.Unlock()
				if known != nil {
					return *known, nil
				}
			}
			report, err := pdfwrite.Inspect(ctx, file.Reader(), file.Password())
			if err == nil && src != nil {
				src.mu.Lock()
				src.report = &report
				src.mu.Unlock()
			}
			return report, err
		})
	}
	return found, func() {
		cancel()
		for _, wait := range found {
			_, _ = wait()
		}
	}
}

// compare uses a second reader. A file only PDFium can read, its author, may be ruined for everybody else. protected
// says that the encryption has to be the one of the opened file.
func (s *Session) compare(ctx context.Context, state *doc.State, files map[string]*engine.Source, data []byte, originals inspections, result inspection, protected bool) error {
	written, writtenErr := result()
	reports := map[string]pdfwrite.Report{}
	for id, original := range originals {
		report, err := original()
		if errors.Is(err, pdfwrite.ErrTooLarge) {
			return tooLarge(err)
		}
		if err != nil {
			log.Warnf("%s: only PDFium can read source %s: %v", s.ID, id, err)
			continue
		}
		reports[id] = report
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	base, readable := reports[s.base]
	switch {
	case errors.Is(writtenErr, pdfwrite.ErrTooLarge):
		return tooLarge(writtenErr)
	case writtenErr != nil && readable:
		return newError(CodeUnbuilt, "the new file can't be read by others: %v", writtenErr)
	case writtenErr == nil && readable && protected && written.Encryption != base.Encryption:
		return newError(CodeUnbuilt, "the new file is encrypted in another way than the opened one")
	case writtenErr == nil && len(written.Annots) != len(state.Pages):
		return newError(CodeUnbuilt, "the new file has %d pages instead of %d for others", len(written.Annots), len(state.Pages))
	case writtenErr != nil:
		log.Warnf("%s: only PDFium can read the new file: %v", s.ID, writtenErr)
	}
	if pdfwrite.Reveals(slices.Collect(maps.Values(reports)), written) {
		return newError(CodeUnbuilt, "the new file would show a description without its password")
	}
	imported := s.imported(state)
	for i, page := range state.Pages {
		source := reports[page.Source]
		if writtenErr != nil || page.Index >= len(source.Annots) || written.Shared[i] {
			continue
		}
		expected := source.Annots[page.Index] - len(page.Deleted) + len(page.Added)
		if imported[i] {
			expected -= source.Missing[page.Index]
		}
		// A page nobody touched is checked too, since a new file has a copy of it.
		if written.Annots[i] != expected {
			return newError(CodeUnbuilt, "page %d of the new file has %d annotations", i+1, written.Annots[i])
		}
	}
	if len(reports) < len(files) || writtenErr != nil {
		return s.comparePictures(ctx, state, files, data, files[s.base].Password())
	}
	return nil
}

// complete fails when a page has less content than in its file, or fewer fonts, pictures or the like to show it with. A
// page that was redacted is meant to. The pictures of pages don't tell, since PDFium puts another font in the place of a
// missing one.
func (s *Session) complete(ctx context.Context, state *doc.State, files map[string]*engine.Source, originals inspections, result inspection) error {
	written, err := result()
	if err != nil || len(written.Shown) != len(state.Pages) {
		return ctx.Err() // compare has decided about it
	}
	wholes := map[string]pdfwrite.Report{}
	for i, page := range state.Pages {
		if page.Redacted != nil {
			continue
		}
		original, err := originals[page.Source]()
		if err == nil && (page.Index >= len(original.Shown) || !written.Shown[i].Lacks(original.Shown[page.Index])) {
			continue
		}
		// In a damaged file the other reader may find more than PDFium, which has shown the page without it all along.
		whole, known := wholes[page.Source]
		if !known {
			if whole, err = s.inspectWhole(ctx, files[page.Source]); ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				log.Warnf("%s: nobody can tell what is on the pages of source %s: %v", s.ID, page.Source, err)
			}
			wholes[page.Source] = whole
		}
		if page.Index < len(whole.Shown) && written.Shown[i].Lacks(whole.Shown[page.Index]) || original.Shown != nil && whole.Shown == nil {
			return newError(CodeUnbuilt, "page %d of the new file has lost something of its content", i+1)
		}
	}
	return nil
}

// inspectWhole tells what PDFium finds in a file.
func (s *Session) inspectWhole(ctx context.Context, file *engine.Source) (pdfwrite.Report, error) {
	whole, err := s.putTogether(ctx, file)
	if err != nil {
		return pdfwrite.Report{}, err
	}
	return pdfwrite.Inspect(ctx, whole, file.Password())
}

const (
	comparedPages = 5
	comparedWidth = 400
)

// Annotations are left out.
func (s *Session) comparePictures(ctx context.Context, state *doc.State, files map[string]*engine.Source, data []byte, password string) error {
	file, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), password)
	if err != nil {
		return err
	}
	defer s.store.Engine.Forget(file)
	count := min(comparedPages, len(state.Pages))
	for n := range count {
		at := n * (len(state.Pages) - 1) / max(count-1, 1)
		page := state.Pages[at]
		if page.Redacted != nil {
			continue // it is compared by itself
		}
		same, err := s.looksAlike(ctx, files[page.Source], page.Index, file, at, page, page.Rotation)
		if err != nil {
			return err
		}
		if !same {
			return newError(CodeUnbuilt, "page %d of the new file looks different", at+1)
		}
	}
	return nil
}

// looksAlike compares a page of two files. The one of the first is turned before.
func (s *Session) looksAlike(ctx context.Context, a *engine.Source, from int, b *engine.Source, to int, page *doc.Page, turned int) (bool, error) {
	width, height := page.Size()
	h := min(max(int(comparedWidth*height/width), 1), 4*comparedWidth)
	before, err := s.bare(ctx, a, from, turned, h)
	if err != nil {
		return false, err
	}
	after, err := s.bare(ctx, b, to, 0, h)
	return err == nil && alike(before, after), err
}

// PDFium rounds a few edges differently when it turns the picture and when the page itself is turned.
func alike(a, b []byte) bool {
	const rounding = 64
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if max(a[i], b[i])-min(a[i], b[i]) > rounding {
			return false
		}
	}
	return true
}

func (s *Session) bare(ctx context.Context, file *engine.Source, page, rotation, height int) ([]byte, error) {
	drawn := make(chan []byte, 1)
	err := s.store.Engine.With(ctx, file, engine.Background, func(d engine.Doc) error {
		annots, err := d.Annots(page)
		if err != nil {
			return err
		}
		r := engine.RenderRequest{Page: page, Rotation: rotation, W: comparedWidth, H: height, Width: comparedWidth, Height: height}
		for i := range annots {
			r.Hide = append(r.Hide, i)
		}
		pixels := make([]byte, 4*r.Width*r.Height)
		err = d.Render(r, pixels)
		for i := 3; i < len(pixels); i += 4 {
			pixels[i] = 0 // undefined
		}
		drawn <- pixels
		return err
	})
	if err != nil {
		return nil, err
	}
	return <-drawn, nil
}
