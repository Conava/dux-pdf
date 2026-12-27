package tiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/typeset"
)

const (
	// In device pixels.
	TileSize = 1024

	maxFiles      = 160 << 20
	maxWants      = 1024
	maxSide       = 100_000
	maxFitRatio   = 4 // a stand-in is at most this many times as high as wide
	runners       = 3
	collectFor    = 4 * time.Millisecond
	hiddenAfter   = time.Second
	askAgain      = time.Second // after the engine had no memory for a picture, and twice as long after each further time
	maxAskAgain   = 8 * time.Second
	closeWait     = time.Second
	filePerm      = 0o600
	pictureSuffix = ".ppm" // Qt loads it twice as fast as BMP, and it is a quarter smaller
)

// The lower channel goes first.
type Channel int

const (
	Pages Channel = iota
	Sidebar
	Grid
)

type Page struct {
	Rev             int
	Source          *engine.Source
	Index, Rotation int
	Width, Height   float64 // points, as displayed
	Hide            []int
	// HideToo is asked right before drawing, since it may have to load the page. It is nil when Hide has everything.
	HideToo func() []int
	States  []engine.ButtonState
	Layer   []byte
}

// Want is the whole page Fit pixels wide, or the tile Col, Row at Scale pixels per point.
type Want struct {
	Page     string
	Rev      int
	Fit      int
	Scale    float64
	Col, Row int
}

type Picture struct {
	Want
	Path  string
	W, H  int
	Error string
}

func (p Picture) MarshalJSON() ([]byte, error) {
	fields := map[string]any{"page": p.Page, "rev": p.Rev}
	if p.Fit > 0 {
		fields["fit"] = p.Fit
	} else {
		fields["scale"], fields["c"], fields["r"] = p.Scale, p.Col, p.Row
	}
	if p.Error != "" {
		fields["error"] = p.Error
	} else {
		fields["path"], fields["w"], fields["h"] = p.Path, p.W, p.H
	}
	return json.Marshal(fields)
}

type key struct {
	doc string
	Want
}

type look struct {
	doc, page string
	rev       int
}

func (k key) look() look { return look{k.doc, k.Page, k.Rev} }

type pageKey struct{ doc, page string }

func (k key) pageKey() pageKey { return pageKey{k.doc, k.Page} }

type job struct {
	key
	page    Page
	request engine.RenderRequest
	prio    engine.Priority
	wait    time.Duration // before it is tried again, 0 for one that never lacked memory
}

type list struct {
	seq     int
	wanted  map[key]bool
	waiting []job
}

type listID struct {
	doc     string
	channel Channel
}

type stored struct {
	picture Picture
	size    int64
	used    int64
}

type Store struct {
	dir     *Dir
	engine  engine.Engine
	publish func(docID string, pictures []Picture)
	limit   int64

	mu      sync.Mutex
	changed *sync.Cond
	lists   map[listID]*list
	ready   map[key]*stored
	drawing map[key]bool
	// retrying are the pictures that wait until they are tried again, whatever new lists want.
	retrying map[key]bool
	failed   map[look]string
	proven   map[pageKey]bool // a picture of it has been drawn, in any revision
	warned   map[look]bool
	hung     map[string]bool // documents where a drawing timed out
	gone     map[string]bool // documents that were closed; their ids don't come back
	visible  map[key]bool
	size     int64
	clock    int64
	names    int64
	hide     *time.Timer
	hidden   bool
	closed   bool

	trimming sync.Mutex // keeps the calls of Trim in the order of what hidden was
	trimmed  bool

	finished map[string][]Picture
	running  sync.WaitGroup
	buffers  sync.Pool
}

// publish may run while an earlier call has not returned.
func NewStore(dir *Dir, e engine.Engine, publish func(docID string, pictures []Picture)) *Store {
	s := &Store{
		dir:      dir,
		engine:   e,
		publish:  publish,
		limit:    maxFiles,
		lists:    map[listID]*list{},
		ready:    map[key]*stored{},
		drawing:  map[key]bool{},
		retrying: map[key]bool{},
		failed:   map[look]string{},
		proven:   map[pageKey]bool{},
		warned:   map[look]bool{},
		hung:     map[string]bool{},
		gone:     map[string]bool{},
		finished: map[string][]Picture{},
	}
	s.changed = sync.NewCond(&s.mu)
	// One more than a document may use, so there is always one for another document.
	for range runners + 1 {
		s.running.Go(s.run)
	}
	return s
}

// wants has the most important first. replaces is the seq of the list the sender sent before this one, 0 for none.
// When that is not the last one here, lists have overtaken each other and the sender may have dropped any picture, so
// all that are ready are announced again.
func (s *Store) Want(docID string, channel Channel, seq, replaces int, wants []Want, resolve func(pageID string) (Page, bool)) {
	jobs := s.jobs(docID, channel, wants, resolve)
	s.replace(listID{docID, channel}, seq, replaces, jobs)
	s.trim()
}

func (s *Store) replace(id listID, seq, replaces int, jobs []job) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.lists[id]
	if s.closed || s.gone[id.doc] || (l != nil && seq <= l.seq) {
		return
	}
	if l == nil {
		l = &list{}
		s.lists[id] = l
	}
	before := l.wanted
	if replaces != l.seq {
		before = nil
	}
	l.seq, l.wanted, l.waiting = seq, make(map[key]bool, len(jobs)), nil
	for _, j := range jobs {
		if l.wanted[j.key] {
			continue
		}
		l.wanted[j.key] = true
		if file := s.ready[j.key]; file != nil {
			s.touch(file)
			if !before[j.key] {
				s.announce(j.doc, file.picture)
			}
			continue
		}
		code, bad := s.failed[j.look()]
		if !bad {
			l.waiting = append(l.waiting, j)
		} else if !before[j.key] {
			s.announce(j.doc, Picture{Want: j.Want, Error: code})
		}
	}
	if id.channel == Pages && len(l.wanted) > 0 {
		s.visible = l.wanted
	}
	s.updateHidden()
	s.changed.Broadcast()
}

func (s *Store) jobs(docID string, channel Channel, wants []Want, resolve func(string) (Page, bool)) []job {
	if len(wants) > maxWants {
		log.Warnf("tiles: %d pictures wanted at once, the first %d count", len(wants), maxWants)
		wants = wants[:maxWants]
	}
	prio := engine.Prefetch
	if channel == Pages {
		prio = engine.Interactive
	}
	jobs := make([]job, 0, len(wants))
	for _, want := range wants {
		page, ok := resolve(want.Page)
		// Another revision means the UI hasn't seen the last change yet. It asks again when it has.
		if !ok || page.Rev != want.Rev {
			continue
		}
		request, ok := want.request(page)
		if !ok {
			s.mu.Lock()
			s.warn(look{docID, want.Page, want.Rev}, fmt.Errorf("can't draw %+v at %gx%g points", want, page.Width, page.Height))
			s.mu.Unlock()
			continue
		}
		jobs = append(jobs, job{key: key{docID, want}, page: page, request: request, prio: prio})
	}
	return jobs
}

// A view asks for the same page again and again.
func (s *Store) warn(l look, err error) {
	if s.warned[l] || s.gone[l.doc] {
		return
	}
	s.warned[l] = true
	log.Warnf("tiles: page %s of %s: %v", l.page, l.doc, err)
}

func (w Want) request(page Page) (engine.RenderRequest, bool) {
	r := engine.RenderRequest{Page: page.Index, Rotation: page.Rotation, Hide: page.Hide, States: page.States, Layer: page.Layer}
	switch w.Fit {
	case 160, 320, 640, 960, 1280:
		width, ratio := float64(w.Fit), page.Height/page.Width
		if ratio > maxFitRatio {
			width *= maxFitRatio / ratio
		}
		r.W = max(1, int(math.Round(width)))
		r.H = max(1, int(math.Round(width*ratio)))
		r.Width, r.Height = r.W, r.H
		return r, true
	case 0:
	default:
		return r, false
	}
	width, height := max(1, math.Round(page.Width*w.Scale)), max(1, math.Round(page.Height*w.Scale))
	if !(w.Scale > 0 && width <= maxSide && height <= maxSide) || w.Col < 0 || w.Row < 0 {
		return r, false
	}
	r.W, r.H = int(width), int(height)
	if w.Col > r.W/TileSize || w.Row > r.H/TileSize {
		return r, false
	}
	r.X, r.Y = w.Col*TileSize, w.Row*TileSize
	r.Width, r.Height = min(TileSize, r.W-r.X), min(TileSize, r.H-r.Y)
	return r, r.Width > 0 && r.Height > 0
}

func (s *Store) CloseDocument(docID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.lists {
		if id.doc == docID {
			delete(s.lists, id)
		}
	}
	for k, file := range s.ready {
		if k.doc == docID {
			s.remove(k, file)
		}
	}
	maps.DeleteFunc(s.failed, func(l look, _ string) bool { return l.doc == docID })
	maps.DeleteFunc(s.proven, func(p pageKey, _ bool) bool { return p.doc == docID })
	maps.DeleteFunc(s.warned, func(l look, _ bool) bool { return l.doc == docID })
	delete(s.hung, docID)
	s.gone[docID] = true
	delete(s.finished, docID)
	s.updateHidden()
}

// A running call gets only a moment to end: the process is leaving, and a file it still writes has no folder to go to.
func (s *Store) Close() error {
	s.mu.Lock()
	s.closed = true
	if s.hide != nil {
		s.hide.Stop()
	}
	s.changed.Broadcast()
	s.mu.Unlock()
	stopped := make(chan struct{})
	go func() {
		s.running.Wait()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(closeWait):
	}
	return s.dir.Close()
}

func (s *Store) run() {
	for {
		j, ok := s.next()
		if !ok {
			return
		}
		s.finish(j, s.draw(j))
	}
}

func (s *Store) next() (job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for !s.closed {
		if j, ok := s.first(); ok {
			s.drawing[j.key] = true
			return j, true
		}
		s.changed.Wait()
	}
	return job{}, false
}

func (s *Store) first() (job, bool) {
	for channel := Pages; channel <= Grid; channel++ {
		for id, l := range s.lists {
			if id.channel != channel {
				continue
			}
			for at := 0; at < len(l.waiting); {
				j := l.waiting[at]
				_, bad := s.failed[j.look()]
				done := bad || s.ready[j.key] != nil || s.drawing[j.key] || s.retrying[j.key]
				if !done && s.held(j) {
					at++
					continue
				}
				l.waiting = slices.Delete(l.waiting, at, at+1)
				if !done {
					return j, true
				}
			}
		}
	}
	return job{}, false
}

// A drawing can hang until it times out, so a document leaves one runner to the others, a page gets one until a picture
// of it is drawn, and a document where a drawing hung gets one in all.
func (s *Store) held(j job) bool {
	used := 0
	for k := range s.drawing {
		if k.doc != j.doc {
			continue
		}
		if s.hung[j.doc] || (k.pageKey() == j.pageKey() && !s.proven[k.pageKey()]) {
			return true
		}
		used++
	}
	return used >= runners
}

type result struct {
	picture Picture
	size    int64
	err     error
}

func (s *Store) draw(j job) result {
	r := j.request
	if j.page.HideToo != nil {
		r.Hide = slices.Compact(slices.Sorted(slices.Values(slices.Concat(r.Hide, j.page.HideToo()))))
	}
	pixels := s.buffer(r.Width * r.Height * 4)
	err := s.engine.With(context.Background(), j.page.Source, j.prio, func(d engine.Doc) error {
		return d.Render(r, *pixels)
	})
	if err != nil {
		// A stuck call may still use the buffer, so it doesn't go back.
		return result{err: err}
	}
	defer s.buffers.Put(pixels)
	path, size, err := s.write(*pixels, r.Width, r.Height)
	if err != nil {
		return result{err: err}
	}
	return result{picture: Picture{Want: j.Want, Path: path, W: r.Width, H: r.Height}, size: size}
}

func (s *Store) buffer(size int) *[]byte {
	b, _ := s.buffers.Get().(*[]byte)
	if b == nil || cap(*b) < size {
		made := make([]byte, size)
		return &made
	}
	*b = (*b)[:size]
	return b
}

func (s *Store) write(pixels []byte, width, height int) (string, int64, error) {
	s.mu.Lock()
	s.names++
	path := filepath.Join(s.dir.Path(), strconv.FormatInt(s.names, 10)+pictureSuffix)
	s.mu.Unlock()

	out := s.buffer(width*height*3 + 32)
	defer s.buffers.Put(out)
	data := EncodePPM((*out)[:0], pixels, width, height)
	if err := WriteNew(path, data); err != nil {
		return "", 0, err
	}
	return path, int64(len(data)), nil
}

// EncodePPM appends rows of BGRx to dst as a PPM picture. dst needs room for 3 bytes a pixel and 32 more.
func EncodePPM(dst, pixels []byte, width, height int) []byte {
	data := fmt.Appendf(dst, "P6\n%d %d\n255\n", width, height)
	head := len(data)
	data = slices.Grow(data, width*height*3)[:head+width*height*3]
	toRGB(data[head:], pixels)
	return data
}

// WriteNew writes a picture to a file that doesn't exist yet. Others may have planted something at path.
func WriteNew(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, filePerm)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	err = errors.Join(err, file.Close())
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

func toRGB(dst, bgrx []byte) {
	for len(bgrx) >= 4 && len(dst) >= 3 {
		dst[0], dst[1], dst[2] = bgrx[2], bgrx[1], bgrx[0]
		dst, bgrx = dst[3:], bgrx[4:]
	}
}

func (s *Store) finish(j job, r result) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.drawing, j.key)
	defer s.changed.Broadcast() // what was held may go now
	wanted, open := s.wanted(j.key)
	switch {
	case !open || s.closed:
		if r.err == nil {
			_ = os.Remove(r.picture.Path)
		}
	case errors.Is(r.err, engine.ErrNoMemory):
		j.wait = min(max(2*j.wait, askAgain), maxAskAgain)
		s.retrying[j.key] = true
		time.AfterFunc(j.wait, func() { s.again(j) })
	case r.err != nil:
		s.fail(j, r.err, wanted)
	default:
		s.proven[j.pageKey()] = true
		file := &stored{picture: r.picture, size: r.size}
		s.ready[j.key] = file
		s.size += r.size
		s.touch(file)
		s.evict()
		if wanted {
			s.announce(j.doc, r.picture)
		}
	}
}

func (s *Store) again(j job) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.retrying, j.key)
	for id, l := range s.lists {
		if id.doc == j.doc && l.wanted[j.key] {
			l.waiting = append(l.waiting, j)
		}
	}
	s.changed.Broadcast()
}

// A full disk or a closing engine says nothing about the page.
func (s *Store) fail(j job, err error, wanted bool) {
	s.warn(j.look(), err)
	code := engine.CodeOf(err)
	if code == "" {
		if wanted {
			s.announce(j.doc, Picture{Want: j.Want, Error: "EIO"})
		}
		return
	}
	s.failed[j.look()] = code
	if code == engine.CodeTimeout {
		s.hung[j.doc] = true
	}
	told := map[key]bool{}
	for id, l := range s.lists {
		if id.doc != j.doc {
			continue
		}
		for k := range l.wanted {
			// One that is being drawn right now answers for itself.
			if k.look() == j.look() && !told[k] && s.ready[k] == nil && !s.drawing[k] {
				told[k] = true
				s.announce(j.doc, Picture{Want: k.Want, Error: code})
			}
		}
	}
}

func (s *Store) wanted(k key) (wanted, open bool) {
	for id, l := range s.lists {
		if id.doc == k.doc {
			open = true
			wanted = wanted || l.wanted[k]
		}
	}
	return wanted, open
}

func (s *Store) touch(file *stored) {
	s.clock++
	file.used = s.clock
}

func (s *Store) evict() {
	if s.size <= s.limit {
		return
	}
	var spare []key
	for k := range s.ready {
		if wanted, _ := s.wanted(k); !wanted {
			spare = append(spare, k)
		}
	}
	slices.SortFunc(spare, func(a, b key) int { return int(s.ready[a].used - s.ready[b].used) })
	for _, k := range spare {
		if s.size <= s.limit {
			return
		}
		s.remove(k, s.ready[k])
	}
}

func (s *Store) remove(k key, file *stored) {
	delete(s.ready, k)
	s.size -= file.size
	_ = os.Remove(file.picture.Path)
}

// It collects for a moment, so a burst of pictures is one event.
func (s *Store) announce(docID string, p Picture) {
	if len(s.finished) == 0 {
		time.AfterFunc(collectFor, s.flush)
	}
	s.finished[docID] = append(s.finished[docID], p)
}

func (s *Store) flush() {
	s.mu.Lock()
	finished := s.finished
	s.finished = map[string][]Picture{}
	s.mu.Unlock()
	for docID, pictures := range finished {
		s.publish(docID, pictures)
	}
}

// Nothing wanted for a moment means that the window is hidden or shows no document. The pictures the page view showed
// last stay, so it can return at once.
func (s *Store) updateHidden() {
	resting := true
	for _, l := range s.lists {
		resting = resting && len(l.wanted) == 0
	}
	if s.hide != nil {
		s.hide.Stop()
		s.hide = nil
	}
	if !resting {
		s.hidden = false
		return
	}
	if !s.hidden && !s.closed {
		s.hide = time.AfterFunc(hiddenAfter, s.rest)
	}
}

func (s *Store) rest() {
	s.mu.Lock()
	if s.hide == nil || s.closed {
		s.mu.Unlock()
		return
	}
	s.hide = nil
	s.hidden = true
	for k, file := range s.ready {
		if !s.visible[k] {
			s.remove(k, file)
		}
	}
	s.mu.Unlock()
	s.trim()
}

// The engine takes a while to close its workers, so hidden may change meanwhile and the next call waits.
func (s *Store) trim() {
	s.trimming.Lock()
	defer s.trimming.Unlock()
	s.mu.Lock()
	hidden := s.hidden
	s.mu.Unlock()
	if hidden != s.trimmed {
		s.trimmed = hidden
		if hidden {
			// The fonts of text boxes, up to 50 MB. The engine hands freed memory to the system, so it goes last.
			typeset.Trim()
		}
		s.engine.Trim(hidden)
	}
}
