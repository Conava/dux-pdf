package session

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/duxlabs-dev/dux-go/atomicfile"

	"github.com/Conava/dux-pdf/core/internal/desktop"
	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/recovery"
	"github.com/Conava/dux-pdf/core/internal/tiles"
	"github.com/Conava/dux-pdf/core/internal/watch"
)

type Config struct {
	Engine  engine.Engine
	Desktop *desktop.Module
	Publish func(topic string, data any)
	Author  func() string
	Closed  func(docID string)
	// Dropped is called for a source of an open document that no page can use any more. It may be nil.
	Dropped func(src *engine.Source)
	// Recovery keeps the changes for the case of a crash. Without it nothing is kept.
	Recovery *recovery.Dir
	// Unkept is called for each document whose changes can't be kept. It must not wait for the document.
	Unkept func(err error)
}

// Store is safe for concurrent use.
type Store struct {
	Config

	// adding is held from looking for an open document of a file until the new one is listed.
	adding sync.Mutex

	mu      sync.Mutex
	open    map[string]*Session
	lastDoc int

	watcher   watch.Watcher
	unwatched sync.Once // tells that a file can't be watched

	running sync.WaitGroup // scans, saves and writes of the recent list
}

func NewStore(config Config) *Store {
	return &Store{Config: config, open: map[string]*Session{}}
}

// Open returns the document that already has the file open, if there is one. A missing password and a wrong one both
// give PASSWORD.
func (st *Store) Open(ctx context.Context, path, password string) (s *Session, existing bool, err error) {
	if !filepath.IsAbs(path) {
		return nil, false, newError(CodeInvalid, "path %q is not absolute", path)
	}
	path = filepath.Clean(path)
	if s := st.At(path); s != nil {
		return s, true, nil
	}
	s, at, err := st.load(ctx, path, password)
	if err != nil {
		return nil, false, err
	}
	// Another request may have opened the same file in the meantime.
	st.adding.Lock()
	defer st.adding.Unlock()
	if other := st.at(at); other != nil {
		st.release(s)
		return other, true, nil
	}
	st.list(s)
	st.addRecent(path)
	st.noteFile(s)
	return s, false, nil
}

func (st *Store) list(s *Session) {
	st.mu.Lock()
	st.open[s.ID] = s
	st.mu.Unlock()
	s.watch()
}

// The caller lists or releases the document.
func (st *Store) load(ctx context.Context, path, password string) (*Session, place, error) {
	// Taken first, so a change during the read counts as a change on disk later.
	at, err := placeOf(path)
	if err != nil {
		return nil, at, err
	}
	file, err := openSource(ctx, path, password)
	if err != nil {
		return nil, at, err
	}
	if now, err := identityOf(path); err == nil && now != at.identity {
		// Somebody wrote to it during the read, so what was read is none of its versions.
		at.identity += ":changing"
	}
	s, err := st.newSession(ctx, file)
	if err != nil {
		return nil, at, err
	}
	s.path, s.targetPath, s.identity, s.password = path, at.target, at.identity, password
	if st.Desktop != nil {
		if position, ok := st.Desktop.Position(path); ok {
			s.position = &position
		}
	}
	return s, at, nil
}

func (st *Store) New(ctx context.Context) (*Session, error) {
	data := blankPDF(doc.A4)
	file, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), "")
	if err != nil {
		return nil, err
	}
	s, err := st.newSession(ctx, file)
	if err != nil {
		return nil, err
	}
	// Nobody else has the session yet.
	state := *s.history.State()
	state.Meta.Author = st.author()
	s.history = doc.NewHistory(&state)
	s.kept.opened = &state
	s.mode = Edit
	st.list(s)
	return s, nil
}

// newSession closes file when it fails.
func (st *Store) newSession(ctx context.Context, file *engine.Source) (*Session, error) {
	type opened struct {
		info  engine.DocInfo
		boxes []engine.PageBox
	}
	read := make(chan opened, 1)
	err := st.Engine.With(ctx, file, engine.Interactive, func(d engine.Doc) error {
		boxes, err := d.Pages()
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		read <- opened{info, boxes}
		return nil
	})
	if err != nil {
		st.Engine.Forget(file)
		file.Close()
		return nil, err
	}
	o := <-read
	if !file.OnDisk() {
		o.info = engine.WithSignatures(ctx, file, o.info)
	}
	protected := o.info.Encrypted && file.Password() != "" && st.needsPassword(ctx, file)
	if err := ctx.Err(); err != nil {
		// Nobody waits for the document any more, and what was found of its signatures may be a guess.
		st.Engine.Forget(file)
		file.Close()
		return nil, err
	}
	sizes := make([]doc.Box, len(o.boxes))
	for i, box := range o.boxes {
		sizes[i] = doc.Box{Width: box.Width, Height: box.Height}
	}
	s := &Session{store: st, info: o.info, protected: protected, savedRev: 1, mode: Browse, sources: map[string]*source{}}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.base = s.AddSource(file)
	state, err := doc.NewState(s.base, sizes, fileMeta(o.info), nil)
	if err != nil {
		st.release(s)
		return nil, err
	}
	s.history = doc.NewHistory(state)
	s.kept.opened = state
	s.readSignatures(file)
	st.mu.Lock()
	st.lastDoc++
	s.ID = "d" + strconv.Itoa(st.lastDoc)
	st.mu.Unlock()
	return s, nil
}

func fileMeta(info engine.DocInfo) doc.Meta {
	return doc.Meta{
		Title: cleanLine(info.Title), Author: cleanLine(info.Author),
		Subject: cleanLine(info.Subject), Keywords: cleanLine(info.Keywords),
	}
}

func cleanLine(text string) string { return strings.ReplaceAll(doc.CleanText(text), "\n", " ") }

func (st *Store) author() string {
	if st.Author == nil {
		return ""
	}
	return st.Author()
}

type place struct {
	path, target, identity string // target is path with all links followed
	linked                 bool   // the file has several names without being a link
}

func placeOf(path string) (place, error) {
	p := place{path: filepath.Clean(path), target: followed(path)}
	info, err := os.Stat(path)
	if err != nil {
		return p, err
	}
	p.identity = atomicfile.Identity(info)
	file, ok := info.Sys().(*syscall.Stat_t)
	p.linked = ok && file.Nlink > 1
	return p, nil
}

func followed(path string) string {
	target, err := atomicfile.Resolve(path)
	if err != nil {
		return ""
	}
	return target
}

// Links to the same file count, a document that is being closed doesn't.
func (st *Store) At(path string) *Session {
	p, _ := placeOf(path) // the path alone is enough for a file that is gone
	return st.at(p)
}

// at doesn't ask the disk about the open files: one of them may be on a drive that doesn't answer any more.
func (st *Store) at(p place) *Session {
	open := st.all()
	for _, s := range open {
		waits := slices.ContainsFunc(open, func(other *Session) bool { return other.ID == s.replaces })
		if !waits && s.has(p) {
			return s
		}
	}
	return nil
}

func (s *Session) has(p place) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && (p.same(s.place()) || p.same(s.writing))
}

// The caller holds mu.
func (s *Session) place() place {
	return place{path: s.path, target: s.targetPath, identity: s.identity}
}

// The document has the file at path until written is called. So nothing has to wait for the write, which can take long
// on a slow drive, and still no other document gets the file.
func (s *Session) reserve(path string) error {
	p, _ := placeOf(path)
	s.store.adding.Lock()
	defer s.store.adding.Unlock()
	if other := s.store.at(p); other != nil && other != s {
		return errOpen
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return noDocument(s.ID)
	}
	s.writing = p
	return nil
}

func (s *Session) written() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writing = place{}
}

func (p place) sameName(own place) bool {
	return own.path == p.path || p.target != "" && own.target == p.target
}

func (p place) same(own place) bool {
	switch {
	case own.path == "":
		return false
	case p.sameName(own), p.identity != "" && own.identity == p.identity:
		return true
	}
	// The inode alone says little about a file with one name: it may be new and have that of a deleted one.
	return p.linked && identityPart(own.identity, inodePart) == identityPart(p.identity, inodePart)
}

// An identity is device:inode:size:time. So many of its parts say which file it is, and which size it has too.
const (
	inodePart = 2
	sizePart  = 3
)

func identityPart(identity string, parts int) string {
	fields := strings.Split(identity, ":")
	return strings.Join(fields[:min(parts, len(fields))], ":")
}

func (st *Store) all() []*Session {
	st.mu.Lock()
	defer st.mu.Unlock()
	return slices.Collect(maps.Values(st.open))
}

func (st *Store) Unsaved() []*Session {
	return slices.DeleteFunc(st.all(), func(s *Session) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.closed || !s.history.Dirty()
	})
}

func (s *Session) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (st *Store) Get(docID string) (*Session, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if s := st.open[docID]; s != nil {
		return s, nil
	}
	return nil, noDocument(docID)
}

// A document with unsaved changes needs discard.
func (st *Store) Close(docID string, discard bool) error {
	s, err := st.Get(docID)
	if err != nil {
		return err
	}
	return st.closeIf(s, func() error {
		if s.history.Dirty() && !discard {
			return newError(CodeInvalid, "the document has unsaved changes")
		}
		return nil
	})
}

// closeIf asks may with changing and mu held, so nothing changes between the answer and the close.
func (st *Store) closeIf(s *Session, may func() error) error {
	s.changing.Lock()
	defer s.changing.Unlock()
	s.mu.Lock()
	err := noDocument(s.ID)
	if !s.closed {
		err = may()
	}
	s.closed = s.closed || err == nil
	s.mu.Unlock()
	if err != nil {
		return err
	}
	st.mu.Lock()
	delete(st.open, s.ID)
	st.mu.Unlock()
	if st.Closed != nil {
		st.Closed(s.ID)
	}
	// It may still be copying the files that are closed next.
	if s.kept.journal != nil {
		s.kept.journal.Remove()
	}
	st.release(s)
	st.running.Go(debug.FreeOSMemory)
	return nil
}

func (st *Store) release(s *Session) {
	s.cancel()
	s.mu.Lock()
	sources := s.sources
	s.sources = map[string]*source{}
	s.closed, s.proven = true, nil
	s.mu.Unlock()
	for _, src := range sources {
		st.Engine.Forget(src.file)
		src.file.Close()
	}
}

func (st *Store) Shutdown() {
	st.watcher.Close()
	st.mu.Lock()
	for _, s := range st.open {
		s.cancel()
	}
	st.mu.Unlock()
	st.running.Wait()
	st.leaveKept()
}

// Writing the list can take longer than opening the file, so nothing waits for it.
func (st *Store) addRecent(path string) {
	if st.Desktop != nil {
		st.running.Go(func() { st.Desktop.RecentAdd(path) })
	}
}

// noteFile remembers what the start page shows of the file the document has just read or written.
func (st *Store) noteFile(s *Session) {
	if st.Desktop == nil {
		return
	}
	s.mu.Lock()
	path, identity, locked := s.path, s.identity, s.protected
	pages := s.history.Saved().Pages
	s.mu.Unlock()
	if len(pages) == 0 {
		return
	}
	width, height := pages[0].Size()
	if height <= 0 {
		return
	}
	facts := desktop.Facts{Pages: len(pages), Shape: width / height, Locked: locked}
	st.running.Go(func() {
		// Somebody else may have written to the file since.
		if info, err := os.Stat(path); err == nil && atomicfile.Identity(info) == identity {
			st.Desktop.SetFacts(path, info, facts)
			st.Desktop.RecentChanged()
		}
	})
}

func (st *Store) Pages(docID string) ([]string, error) {
	s, err := st.Get(docID)
	if err != nil {
		return nil, err
	}
	state := s.Snapshot().State
	ids := make([]string, len(state.Pages))
	for i, page := range state.Pages {
		ids[i] = page.ID
	}
	return ids, nil
}

func (st *Store) Resolve(docID, pageID string) (*engine.Source, doc.Page, error) {
	s, err := st.Get(docID)
	if err != nil {
		return nil, doc.Page{}, err
	}
	page, src, err := s.page(pageID)
	if err != nil {
		return nil, doc.Page{}, err
	}
	return src.file, *page, nil
}

func (st *Store) TilePage(docID, pageID string) (tiles.Page, bool) {
	s, err := st.Get(docID)
	if err != nil {
		return tiles.Page{}, false
	}
	page, src, err := s.page(pageID)
	if err != nil {
		return tiles.Page{}, false
	}
	width, height := page.Size()
	hide, layer := s.layer(page)
	hide, later := s.withoutReplies(page, hide)
	return tiles.Page{
		Rev: page.Rev, Source: src.file, Index: page.Index, Rotation: page.Rotation,
		Width: width, Height: height, Hide: hide, HideToo: later, States: buttonStates(page), Layer: layer,
	}, true
}

// index counts from 0.
func (st *Store) Locate(docID, pageID string) (path string, index int, ok bool) {
	s, err := st.Get(docID)
	if err != nil {
		return "", 0, false
	}
	snap := s.Snapshot()
	for i, page := range snap.State.Pages {
		if page.ID == pageID {
			return snap.Path, i, true
		}
	}
	return "", 0, false
}

// readSignatures lets a large file be shown before it is read completely. Whatever needs its signatures calls
// awaitSignatures. Shutdown doesn't wait for the reading, which changes nothing.
func (s *Session) readSignatures(file *engine.Source) {
	s.signaturesRead = make(chan struct{})
	if !file.OnDisk() {
		close(s.signaturesRead)
		return
	}
	info := s.info
	go func() {
		info = engine.WithSignatures(s.ctx, file, info)
		if s.ctx.Err() != nil {
			return // awaitSignatures gives up as well
		}
		s.mu.Lock()
		s.info.Signatures, s.info.Certification = info.Signatures, info.Certification
		s.mu.Unlock()
		close(s.signaturesRead)
	}()
}

// The caller must not hold mu.
func (s *Session) awaitSignatures(ctx context.Context) error {
	select {
	case <-s.signaturesRead:
		return nil
	default:
	}
	select {
	case <-s.signaturesRead:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ctx.Done():
		return noDocument(s.ID)
	}
}

// The document closes the file, or DropSource when no page came to use it.
func (s *Session) AddSource(file *engine.Source) string {
	if file.OnDisk() {
		// Until its checksum is known, a new date counts as a change.
		go func() { _, _ = file.Checksum(s.ctx) }()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastSource++
	id := "s" + strconv.Itoa(s.lastSource)
	s.sources[id] = &source{file: file, pages: map[int]*filePage{}}
	return id
}

// DropSource is for a source whose operation was refused.
func (s *Session) DropSource(id string) {
	s.mu.Lock()
	src := s.sources[id]
	delete(s.sources, id)
	s.mu.Unlock()
	if src != nil {
		s.store.Engine.Forget(src.file)
		src.file.Close()
	}
}

func (s *Session) Source(id string) *engine.Source {
	s.mu.Lock()
	defer s.mu.Unlock()
	if src := s.sources[id]; src != nil {
		return src.file
	}
	return nil
}

func (s *Session) page(pageID string) (*doc.Page, *source, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, nil, noDocument(s.ID)
	}
	page := s.history.State().Page(pageID)
	if page == nil {
		return nil, nil, newError(CodeNotFound, "no page %q", pageID)
	}
	return page, s.sources[page.Source], nil
}

func blankPDF(size doc.Box) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	var offsets []int
	for i, object := range []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 1/Kids[3 0 R]>>",
		fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 %g %g]/Resources<<>>>>", size.Width, size.Height),
	} {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, start)
	return b.Bytes()
}
