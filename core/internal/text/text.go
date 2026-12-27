package text

import (
	"container/list"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
)

const (
	keptIndexes   = 50
	keptRunes     = 2_000_000
	keptTextBytes = 64 << 20
	maxCopyBytes  = 10 << 20
)

// An error it returns carries the code for the socket, such as NODOC.
type Documents interface {
	Pages(docID string) ([]string, error)
	Resolve(docID, pageID string) (src *engine.Source, page doc.Page, err error)
}

// Point is in page coordinates: points from the top left corner of the page as displayed, y down.
type Point struct {
	Page string  `json:"page"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
}

type Unit string

const (
	Char Unit = "char"
	Word Unit = "word"
	Line Unit = "line"
)

// One quad per line piece: top left, top right, bottom left, bottom right as the text reads.
type PageQuads struct {
	Page  string       `json:"page"`
	Quads [][8]float64 `json:"quads"`
}

type Error struct{ code, message string }

func (e *Error) Error() string { return e.message }
func (e *Error) Code() string  { return e.code }

func newError(code, format string, args ...any) *Error {
	return &Error{code, fmt.Sprintf(format, args...)}
}

// The text of a page never changes, however it is moved or turned, except where it was redacted.
type pageKey struct {
	src      *engine.Source
	index    int
	redacted *doc.Redacted
}

type stored struct {
	key    pageKey
	text   string       // one rune per character of the index
	lines  [][8]float64 // a quad per line, in user space
	crop   [4]float64
	turns  int
	failed error
}

func (t *stored) size() int { return 128 + len(t.text) + 64*len(t.lines) }

type indexed struct {
	key   pageKey
	index *pageIndex
}

type openDoc struct {
	sources map[*engine.Source]bool
	search  *search
	last    lastSearch

	turn chan struct{}      // held by the long selection that runs
	next context.CancelFunc // ends the one waiting for it, nil for none
	// numbers the waiting selections, so that only the one that set next clears it
	queued int
}

// Service is safe for concurrent use.
type Service struct {
	engine engine.Engine
	docs   Documents

	mu       sync.Mutex
	open     map[string]*openDoc
	searches sync.WaitGroup

	texts  map[pageKey]*list.Element
	byUse  *list.List // the same pages, most recently used first
	recent []indexed  // most recently used last

	textBytes, maxTextBytes   int
	indexRunes, maxIndexRunes int
}

func New(e engine.Engine, docs Documents) *Service {
	return &Service{
		engine: e, docs: docs, open: map[string]*openDoc{},
		texts: map[pageKey]*list.Element{}, byUse: list.New(),
		maxTextBytes: keptTextBytes, maxIndexRunes: keptRunes,
	}
}

// docID is registered before it is read, so that nothing is kept for a document that closed in between.
func (s *Service) document(docID string) (*openDoc, []string, error) {
	s.mu.Lock()
	d := s.open[docID]
	if d == nil {
		d = &openDoc{sources: map[*engine.Source]bool{}, turn: make(chan struct{}, 1)}
		s.open[docID] = d
	}
	s.mu.Unlock()

	pages, err := s.docs.Pages(docID)
	if err != nil {
		s.CloseDocument(docID)
		return nil, nil, err
	}
	return d, pages, nil
}

type page struct {
	id       string
	key      pageKey
	doc      *openDoc
	docID    string
	rotation int // added to the file's
}

func (s *Service) resolve(d *openDoc, docID, pageID string) (page, error) {
	src, p, err := s.docs.Resolve(docID, pageID)
	if err != nil {
		return page{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open[docID] == d {
		d.sources[src] = true
	}
	return page{id: pageID, key: pageKey{src, p.Index, p.Redacted}, doc: d, docID: docID, rotation: p.Rotation}, nil
}

func (p page) geometry(t *stored) doc.Geometry {
	return doc.Geometry{Crop: t.crop, Rotation: t.turns + p.rotation}
}

// The index comes with boxes wanted or at hand. keep makes room for it: a search must not push out the pages being
// selected.
func (s *Service) read(ctx context.Context, p page, prio engine.Priority, boxes, keep bool) (*stored, *pageIndex, error) {
	s.mu.Lock()
	var t *stored
	if element := s.texts[p.key]; element != nil {
		s.byUse.MoveToFront(element)
		t = element.Value.(*stored)
	}
	var index *pageIndex
	if at := slices.IndexFunc(s.recent, func(i indexed) bool { return i.key == p.key }); at >= 0 {
		entry := s.recent[at]
		s.recent = append(slices.Delete(s.recent, at, at+1), entry)
		index = entry.index
	}
	s.mu.Unlock()
	switch {
	case t != nil && t.failed != nil:
		return nil, nil, t.failed
	case t != nil && (index != nil || !boxes):
		return t, index, nil
	}

	var read engine.PageText
	var geometry engine.PageBox
	err := s.engine.With(ctx, p.key.src, prio, func(d engine.Doc) error {
		var err error
		if geometry, err = d.Box(p.key.index); err != nil {
			return err
		}
		read, err = d.Text(p.key.index)
		return err
	})
	if err != nil {
		// A page PDFium can't read is not asked again. Anything else may work next time.
		if engine.CodeOf(err) != "" {
			s.store(p, &stored{key: p.key, failed: err}, nil, false)
		}
		return nil, nil, err
	}
	read = withoutRedacted(read, p.key.redacted)
	index = newPageIndex(read)
	t = &stored{key: p.key, text: string(read.Runes), lines: index.quads(0, len(index.runes)), crop: geometry.Crop, turns: geometry.Rotation}
	kept := index
	if !boxes {
		kept = nil
	}
	s.store(p, t, kept, keep)
	return t, index, nil
}

func (s *Service) store(p page, t *stored, index *pageIndex, keep bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open[p.docID] != p.doc {
		return
	}
	if old := s.texts[p.key]; old != nil {
		s.forget(old)
	}
	s.texts[p.key] = s.byUse.PushFront(t)
	s.textBytes += t.size()
	for s.textBytes > s.maxTextBytes && s.byUse.Len() > 1 {
		s.forget(s.byUse.Back())
	}

	if index == nil || slices.ContainsFunc(s.recent, func(i indexed) bool { return i.key == p.key }) {
		return
	}
	if !keep && (len(s.recent) >= keptIndexes || s.indexRunes+len(index.runes) > s.maxIndexRunes) {
		return
	}
	s.recent = append(s.recent, indexed{p.key, index})
	s.indexRunes += len(index.runes)
	for len(s.recent) > 1 && (len(s.recent) > keptIndexes || s.indexRunes > s.maxIndexRunes) {
		s.indexRunes -= len(s.recent[0].index.runes)
		s.recent = slices.Delete(s.recent, 0, 1)
	}
}

func (s *Service) forget(element *list.Element) {
	t := s.byUse.Remove(element).(*stored)
	delete(s.texts, t.key)
	s.textBytes -= t.size()
}

// A page between the two ends is taken whole and has no index, so that a long selection reads each page only once.
type selected struct {
	page     page
	text     *stored
	index    *pageIndex
	from, to int
}

func (part selected) quads() [][8]float64 {
	if part.index == nil {
		return part.text.lines
	}
	return part.index.quads(part.from, part.to)
}

func (s *Service) selection(ctx context.Context, docID string, from, to Point, unit Unit, each func(selected) error) error {
	if unit != Char && unit != Word && unit != Line {
		return newError("INVALID", "unknown unit %q", unit)
	}
	d, pages, err := s.document(docID)
	if err != nil {
		return err
	}
	first, last := slices.Index(pages, from.Page), slices.Index(pages, to.Page)
	if first < 0 || last < 0 {
		return newError("NOTFOUND", "no page %q or %q", from.Page, to.Page)
	}
	if first > last {
		first, last, from, to = last, first, to, from
	}
	for i := first; i <= last; i++ {
		// A replaced selection stops here: a page that is at hand or a free worker doesn't look.
		if err := ctx.Err(); err != nil {
			return err
		}
		p, err := s.resolve(d, docID, pages[i])
		if err != nil {
			return err
		}
		end := i == first || i == last
		t, index, err := s.read(ctx, p, engine.Interactive, end, true)
		if err != nil {
			return err
		}
		part := selected{page: p, text: t}
		if end {
			part.index, part.to = index, len(index.runes)
		}
		span := func(at Point) (int, int) {
			x, y := p.geometry(t).ToUser(at.X, at.Y)
			return index.span(x, y, unit)
		}
		switch {
		case first == last:
			start, stop := span(from)
			otherStart, otherStop := span(to)
			part.from, part.to = min(start, otherStart), max(stop, otherStop)
		case i == first:
			part.from, _ = span(from)
		case i == last:
			_, part.to = span(to)
		}
		if err := each(part); err != nil {
			return err
		}
	}
	return nil
}

// Quads are in PDF user space, which is what an annotation stores.
func (s *Service) Quads(ctx context.Context, docID string, from, to Point, unit Unit) ([]PageQuads, error) {
	var pages []PageQuads
	err := s.selection(ctx, docID, from, to, unit, func(part selected) error {
		if quads := part.quads(); len(quads) > 0 {
			// The caller may change them, and those of a whole page are kept.
			pages = append(pages, PageQuads{Page: part.page.id, Quads: slices.Clone(quads)})
		}
		return nil
	})
	return pages, err
}

// Select is Quads in page coordinates. Of the selections of a document that cover several pages, one runs and the
// newest waits; the one it replaces returns context.Canceled.
func (s *Service) Select(ctx context.Context, docID string, from, to Point, unit Unit) ([]PageQuads, error) {
	if from.Page != to.Page {
		d, _, err := s.document(docID)
		if err != nil {
			return nil, err
		}
		waited, done, err := s.takeTurn(ctx, d)
		if err != nil {
			return nil, err
		}
		defer done()
		ctx = waited
	}
	var pages []PageQuads
	err := s.selection(ctx, docID, from, to, unit, func(part selected) error {
		if quads := part.quads(); len(quads) > 0 {
			pages = append(pages, PageQuads{Page: part.page.id, Quads: toPage(part.page.geometry(part.text), quads)})
		}
		return nil
	})
	return pages, err
}

func (s *Service) takeTurn(ctx context.Context, d *openDoc) (context.Context, func(), error) {
	ctx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	if d.next != nil {
		d.next()
	}
	d.next = cancel
	d.queued++
	mine := d.queued
	s.mu.Unlock()

	select {
	case d.turn <- struct{}{}:
	case <-ctx.Done():
		cancel()
		return nil, nil, ctx.Err()
	}
	s.mu.Lock()
	if d.queued == mine {
		d.next = nil
	}
	s.mu.Unlock()
	return ctx, func() { <-d.turn; cancel() }, nil
}

func toPage(g doc.Geometry, quads [][8]float64) [][8]float64 {
	converted := make([][8]float64, len(quads))
	for i, quad := range quads {
		converted[i] = g.QuadToPage(quad)
	}
	return converted
}

func (s *Service) Copy(ctx context.Context, docID string, from, to Point, unit Unit) (string, error) {
	var out clipboard
	err := s.selection(ctx, docID, from, to, unit, func(part selected) error {
		if part.index == nil {
			runes := []rune(part.text.text)
			return out.add(plain(runes, 0, len(runes)))
		}
		return out.add(plain(part.index.runes, part.from, part.to))
	})
	return out.String(), err
}

func (s *Service) CopyAll(ctx context.Context, docID string) (string, error) {
	d, pages, err := s.document(docID)
	if err != nil {
		return "", err
	}
	var out clipboard
	for _, id := range pages {
		p, err := s.resolve(d, docID, id)
		if err != nil {
			return "", err
		}
		t, _, err := s.read(ctx, p, engine.Prefetch, false, false)
		if err != nil {
			return "", err
		}
		runes := []rune(t.text)
		if err := out.add(plain(runes, 0, len(runes))); err != nil {
			return "", err
		}
	}
	return out.String(), nil
}

type clipboard struct{ strings.Builder }

func (c *clipboard) add(text string) error {
	if c.Len() > 0 && text != "" && !strings.HasSuffix(c.String(), "\n") {
		c.WriteByte('\n')
	}
	if c.Len()+len(text) > maxCopyBytes {
		return newError("TOOLARGE", "more than %d bytes of text", maxCopyBytes)
	}
	c.WriteString(text)
	return nil
}

func (s *Service) CloseDocument(docID string) {
	s.mu.Lock()
	closed := s.open[docID]
	if closed == nil {
		s.mu.Unlock()
		return
	}
	// Together, so that no search can start on an entry that is about to go.
	delete(s.open, docID)
	run := closed.search
	for _, other := range s.open {
		for src := range other.sources {
			delete(closed.sources, src)
		}
	}
	s.dropText(closed.sources)
	s.mu.Unlock()
	run.stop()
}

func (s *Service) ForgetSource(src *engine.Source) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.open {
		delete(d.sources, src)
		maps.DeleteFunc(d.last.hits, func(key pageKey, _ []hit) bool { return key.src == src })
	}
	s.dropText(map[*engine.Source]bool{src: true})
}

// dropText needs s.mu.
func (s *Service) dropText(sources map[*engine.Source]bool) {
	for key, element := range s.texts {
		if sources[key.src] {
			s.forget(element)
		}
	}
	s.recent = slices.DeleteFunc(s.recent, func(i indexed) bool {
		if !sources[i.key.src] {
			return false
		}
		s.indexRunes -= len(i.index.runes)
		return true
	})
}

func (s *Service) Close() {
	s.mu.Lock()
	ids := make([]string, 0, len(s.open))
	for id := range s.open {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.Stop(id)
	}
	s.searches.Wait()
}

// The boxes are x, y, width and height in page coordinates.
func (s *Service) Lines(ctx context.Context, docID, pageID string) ([][4]float64, error) {
	d, _, err := s.document(docID)
	if err != nil {
		return nil, err
	}
	p, err := s.resolve(d, docID, pageID)
	if err != nil {
		return nil, err
	}
	t, _, err := s.read(ctx, p, engine.Interactive, false, false)
	if err != nil {
		return nil, err
	}
	geometry := p.geometry(t)
	lines := [][4]float64{}
	for _, quad := range t.lines {
		xs := []float64{quad[0], quad[2], quad[4], quad[6]}
		ys := []float64{quad[1], quad[3], quad[5], quad[7]}
		rect := [4]float64{slices.Min(xs), slices.Min(ys), slices.Max(xs), slices.Max(ys)}
		lines = append(lines, geometry.RectToPage(rect))
	}
	return lines, nil
}
