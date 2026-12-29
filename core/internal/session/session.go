package session

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Conava/dux-pdf/core/internal/desktop"
	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/recovery"
)

// The codes are part of the socket API.
const (
	CodeNoDocument = "NODOC"
	CodeNotFound   = "NOTFOUND"
	CodeInvalid    = "INVALID"
	CodeNotAllowed = "NOPERM"
	CodeBrowse     = "BROWSE"
	CodeStale      = "STALE"
	CodeSigned     = "SIGNED"
)

type Error struct {
	code, message string
	// Effect is set with CodeSigned: which file would lose its signature.
	Effect Effect
	// Kept is set when a file was damaged and can't be put back: the path of the copy of the original.
	Kept string
	// Reason and Pages are set when other pages of the document stop a redaction.
	Reason string
	Pages  []string
}

func newError(code, format string, args ...any) *Error {
	return &Error{code: code, message: fmt.Sprintf(format, args...)}
}

func (e *Error) Error() string { return e.message }
func (e *Error) Code() string  { return e.code }

type Effect string

const (
	EffectFile Effect = "file" // the one that is open
	EffectCopy Effect = "copy" // only a new one
)

type Mode string

const (
	Browse Mode = "browse"
	Edit   Mode = "edit"
)

// Session is safe for concurrent use.
type Session struct {
	ID     string
	store  *Store
	ctx    context.Context
	cancel context.CancelFunc

	base string
	info engine.DocInfo // of the source the document was opened from
	// signaturesRead is closed when info has the signatures.
	signaturesRead chan struct{}
	password       string
	// protected says that the file can't be opened without a password.
	protected bool

	// saving is held while the file is written. It is locked before changing.
	saving sync.Mutex

	// changing is held while a change is made and announced, so events leave in the order of their revisions and none
	// follows the close. It is locked before mu.
	changing sync.Mutex

	mu       sync.Mutex
	closed   bool
	history  *doc.History
	savedRev int
	mode     Mode
	// floor is the history's position when browsing began. Undo stops there while browsing.
	floor int
	// marked says that something changed since then, so the undone steps are from browsing as well.
	marked   bool
	agreed   bool // to the loss of the open file's signature
	form     formFacts
	unsigned bool   // the document's file was written without the signature of the opened one
	path     string // "" until a new document is saved
	// targetPath is path with all links followed, when the file was read or written.
	targetPath string
	identity   string // of the file at path at that time
	// onFile is what that file holds. nil means what the opened source holds.
	onFile   *engine.Checksum
	writing  place // the other file that is written at the moment, for this document or a copy of it
	printing bool  // the print dialog is open, or what it chose is being made
	// redacting says that the document is being saved without what was redacted, so nothing may change.
	redacting bool
	proven    *proven                    // of the last check, nil when it doesn't fit any more
	boxes     map[markedArea]doc.Painted // that were chosen for marks, see paint
	stopCheck *context.CancelFunc        // of the running check of a redaction, nil when there is none
	sources   map[string]*source
	// lastSource numbers the sources, since an id must not come back.
	lastSource int
	position   *desktop.Position
	stopScan   context.CancelFunc

	scanID any  // of the running scan as the client sent it, nil when there is none; guarded by changing
	kept   kept // guarded by changing

	// damaged has the files that failed saves of this document damaged. Guarded by mu.
	damaged []damage
	lookout lookout

	replaces string // the id of the document this is the new version of, for which it waits to be closed
}

type Mutation struct {
	BaseRev int
	// Highlight marks the highlight of a text selection. While browsing only that is allowed, and what Only does.
	Highlight bool
	// Only is the id of the one annotation that may be updated, deleted or replied to while browsing.
	Only string
	// Fill is for an operation that fills in a field, which is possible while browsing, and in a file that allows
	// nothing else.
	Fill          bool
	ConfirmSigned bool
}

type Result struct {
	Rev     int
	Created []string
	Removed int
	Places  []Place // only for an undo and a redo
}

// Mutate is the one way to change a document. build runs without any lock, so it may read files. Everything is checked
// before build runs and again when the operation is applied, since the document may have changed in between.
//
// env describes the document at BaseRev and has everything but Insert, which build sets where it needs it.
func (s *Session) Mutate(ctx context.Context, m Mutation, build func(env doc.Env) (doc.Operation, error)) (Result, error) {
	s.mu.Lock()
	err := s.check(m)
	state := s.history.State()
	s.mu.Unlock()
	if err != nil {
		return Result{}, err
	}
	env := s.env(ctx, state)
	env.Copied = func(page string, rev int) *doc.Page {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.history.Page(page, rev)
	}
	op, err := build(env)
	if err != nil {
		return Result{}, err
	}
	if err := s.awaitSignatures(ctx); err != nil {
		return Result{}, err
	}

	s.changing.Lock()
	defer s.changing.Unlock()
	s.mu.Lock()
	event, result, err := s.apply(m, op)
	s.mu.Unlock()
	if err != nil {
		return Result{}, err
	}
	if event != nil {
		s.keep(doc.Record{Action: doc.ActionApply, Op: op}, nil)
		s.store.Publish("doc", event)
	}
	return result, nil
}

// The event is nil when op changed nothing. The caller holds mu.
func (s *Session) apply(m Mutation, op doc.Operation) (map[string]any, Result, error) {
	if err := s.check(m); err != nil {
		return nil, Result{}, err
	}
	if _, fills := op.(*doc.FormFill); !fills {
		if err := s.checkAllowed(false); err != nil {
			return nil, Result{}, err
		}
	}
	if s.mode == Browse && !m.allows(op) {
		return nil, Result{}, errBrowse
	}
	if s.info.Signatures > 0 {
		_, change, err := op.Apply(s.history.State(), &doc.IDs{})
		if err != nil {
			return nil, Result{}, err
		}
		if err := s.signatureGuard(s.breachOf(change), EffectFile, m.ConfirmSigned); err != nil {
			return nil, Result{}, err
		}
	}
	before := s.history.State()
	change, err := s.history.Apply(op)
	if err != nil {
		return nil, Result{}, err
	}
	if s.history.State() == before {
		return nil, Result{Rev: s.rev()}, nil
	}
	s.marked = s.marked || s.mode == Browse
	s.keepProven()
	return s.event(change), Result{Rev: s.rev(), Created: change.Created}, nil
}

// allows says whether op may be applied while browsing.
func (m Mutation) allows(op doc.Operation) bool {
	switch op := op.(type) {
	case *doc.AnnotAdd:
		return m.Highlight && onlyHighlights(op) || m.Only != "" && op.OnlyReplyTo(m.Only)
	case *doc.AnnotUpdate:
		return op.Annot.ID == m.Only
	case *doc.FormFill:
		return m.Fill
	case *doc.AnnotDelete:
		return op.Matched() == 1 && slices.ContainsFunc(op.Annots, func(ref doc.AnnotRef) bool { return !ref.Along && ref.ID == m.Only })
	}
	return false
}

func onlyHighlights(add *doc.AnnotAdd) bool {
	for i := range add.Annots {
		if add.Annots[i].Kind != doc.Highlight || add.Annots[i].Text != "" {
			return false
		}
	}
	return true
}

var errBrowse = newError(CodeBrowse, "not possible in browse mode")

// The order of the checks is part of the socket API. The caller holds mu.
func (s *Session) check(m Mutation) error {
	if err := s.checkAllowed(m.Fill); err != nil {
		return err
	}
	if s.mode == Browse && !m.Highlight && !m.Fill && m.Only == "" {
		return errBrowse
	}
	return s.checkRev(m.BaseRev)
}

// checkAllowed asks whether the file allows changes, or at least those of the values of its form.
func (s *Session) checkAllowed(values bool) error {
	if s.closed {
		return noDocument(s.ID)
	}
	if s.info.Restricted() && (!values || !s.info.Fillable()) {
		return newError(CodeNotAllowed, "the document doesn't allow changes")
	}
	if s.redacting {
		return newError(CodeBusy, "the document is being saved")
	}
	return nil
}

func (s *Session) checkRev(base int) error {
	if base != s.rev() {
		return newError(CodeStale, "based on revision %d, the document is at %d", base, s.rev())
	}
	return nil
}

// The revision starts at 1 on the socket, because 0 counts as unset in JavaScript.
func (s *Session) rev() int { return s.history.Rev() + 1 }

type breach int

const (
	breachFill    breach = iota // appended, allowed by nearly all signatures
	breachAnnots                // appended, allowed by most
	breachMeta                  // appended, not allowed by a certified document
	breachRewrite               // pages or restrictions, which need the file to be written anew
)

func (s *Session) breachOf(change doc.Change) breach {
	switch {
	// Adobe's copy of the values goes, which no signature covers.
	case change.Structure, change.Fields && s.form.kind == doc.XFAToo:
		return breachRewrite
	case change.Meta:
		return breachMeta
	case change.Fields:
		return breachFill
	}
	return breachAnnots
}

// signatureGuard refuses with CodeSigned what would break the signature, unless the user agrees with confirmed or did
// so before. The caller holds mu.
func (s *Session) signatureGuard(b breach, effect Effect, confirmed bool) error {
	if s.info.Signatures == 0 || s.agreed {
		return nil
	}
	const nothingAllowed, annotationsAllowed = 1, 3
	certified := s.info.Certification != 0
	if b == breachFill && s.info.Certification != nothingAllowed || b == breachMeta && !certified ||
		b == breachAnnots && (!certified || s.info.Certification == annotationsAllowed) {
		return nil
	}
	if !confirmed {
		err := newError(CodeSigned, "this breaks the document's signature")
		err.Effect = effect
		return err
	}
	// Agreeing to an unsigned copy says nothing about the original.
	s.agreed = effect == EffectFile
	return nil
}

func (s *Session) signed() bool { return s.info.Signatures > 0 && !s.unsigned }

// While browsing it only takes back what was changed since browsing began.
func (s *Session) Undo(baseRev int) (Result, error) {
	return s.step(baseRev, doc.ActionUndo, s.canUndo, func() (doc.Change, bool) { return s.history.Undo() })
}

func (s *Session) Redo(baseRev int) (Result, error) {
	return s.step(baseRev, doc.ActionRedo, s.canRedo, func() (doc.Change, bool) { return s.history.Redo() })
}

// step doesn't ask about signatures: whatever broke one was agreed to when it was done first. The steps of a file with
// restrictions are values of its form.
func (s *Session) step(baseRev int, action doc.Action, can func() bool, do func() (doc.Change, bool)) (Result, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	s.mu.Lock()
	before := s.history.State()
	var op doc.Operation
	event, err := func() (map[string]any, error) {
		if err := s.checkAllowed(true); err != nil {
			return nil, err
		}
		if s.mode == Browse && !can() {
			return nil, errBrowse
		}
		if err := s.checkRev(baseRev); err != nil {
			return nil, err
		}
		change, ok := do()
		if !ok {
			return nil, newError(CodeInvalid, "no step to undo or redo")
		}
		op = s.history.Stepped(action)
		s.keepProven()
		return s.event(change), nil
	}()
	result, now := Result{Rev: s.rev()}, s.history.State()
	s.mu.Unlock()
	if err != nil {
		return Result{}, err
	}
	s.keep(doc.Record{Action: action}, nil)
	s.store.Publish("doc", event)
	result.Places = s.places(op, before, now)
	return result, nil
}

func (s *Session) canUndo() bool {
	return s.history.CanUndo() && (s.mode == Edit || s.history.Position() > s.floor)
}

func (s *Session) canRedo() bool {
	return s.history.CanRedo() && (s.mode == Edit || s.marked)
}

func (s *Session) SetMode(mode Mode) error {
	if mode != Browse && mode != Edit {
		return newError(CodeInvalid, "no mode %q", mode)
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	s.mu.Lock()
	var err error
	switch {
	case s.closed:
		err = noDocument(s.ID)
	case mode == Edit:
		err = s.checkAllowed(false)
	}
	if err != nil || mode == s.mode {
		s.mu.Unlock()
		return err
	}
	s.mode = mode
	s.floor, s.marked = s.history.Position(), false
	event := s.event(doc.Change{})
	s.mu.Unlock()
	s.store.Publish("doc", event)
	return nil
}

// Editing can go on while a snapshot is saved.
type Snapshot struct {
	State    *doc.State
	Rev      int
	Path     string
	Identity string // of the file at Path when it was read or last written
}

func (s *Session) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Snapshot{State: s.history.State(), Rev: s.rev(), Path: s.path, Identity: s.identity}
}

// The document belongs to the file at path from then on.
func (s *Session) Saved(snap Snapshot, path, identity string) {
	target := followed(path)
	s.changing.Lock()
	defer s.changing.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	moved := path != s.path
	s.path, s.targetPath, s.identity = path, target, identity
	s.history.MarkSaved(snap.State)
	s.savedRev = snap.Rev
	s.info.Modified = time.Now()
	event := s.event(doc.Change{})
	saved := &recovery.Saved{Path: pathname.Path(path), Identity: identity, Unsigned: s.unsigned}
	s.mu.Unlock()
	s.keep(doc.Record{Action: doc.ActionSaved, Rev: snap.Rev - 1}, saved)
	if moved {
		s.watch()
		s.store.addRecent(path)
	}
	s.store.noteFile(s)
	s.store.Publish("doc", event)
}

// The caller holds mu.
func (s *Session) event(change doc.Change) map[string]any {
	event := s.status()
	if change.Pages {
		event["pages"] = pageList(s.history.State())
	}
	if len(change.AnnotPages) > 0 {
		event["annotPages"] = change.AnnotPages
	}
	if change.Meta {
		event["metaChanged"] = true
	}
	return event
}

// The caller holds mu.
func (s *Session) status() map[string]any {
	state := s.history.State()
	return map[string]any{
		"needsName": redacts(state),
		"docId":     s.ID, "rev": s.rev(), "savedRev": s.savedRev, "dirty": s.history.Dirty(),
		"canUndo": s.canUndo(), "canRedo": s.canRedo(), "form": s.form.shown(), "calculates": s.form.calculates,
		"mode": s.mode, "title": title(s.path), "path": pathname.Text(s.path),
	}
}

func title(path string) string {
	if path == "" {
		return ""
	}
	return filepath.Base(path)
}

// Each entry is id, width, height, revision and quarter turns.
func pageList(state *doc.State) [][5]any {
	pages := make([][5]any, len(state.Pages))
	for i, page := range state.Pages {
		width, height := page.Size()
		pages[i] = [5]any{page.ID, width, height, page.Rev, page.Rotation}
	}
	return pages
}

func noDocument(id string) error { return newError(CodeNoDocument, "no document %q", id) }
