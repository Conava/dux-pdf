// Package preview draws one page of files that aren't open, for the start page. It never counts as opening a file.
package preview

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdfwrite"
	"github.com/Conava/dux-pdf/core/internal/tiles"
)

const (
	minHeight = 32
	maxHeight = 640
	maxRatio  = 4 // a picture is at most this many times as wide as high
	maxWants  = 200
	// A drive that hasn't opened a file by then isn't waited for.
	openLimit = 5 * time.Second
	closeWait = time.Second
)

// Want is the first page of the file at Path, or the page the user read last.
type Want struct {
	Path string
	Read bool
}

// Result has a picture, or in Error why there is none.
type Result struct {
	Want
	Picture
	Error string
}

// Facts is what was learned of a file on the way.
type Facts struct {
	Pages  int
	Shape  float64
	Locked bool
}

type Config struct {
	Engine engine.Engine
	Cache  Cache
	// ReadPage is the page the user read last, or 0.
	ReadPage func(path string) int
	Learned  func(path string, info os.FileInfo, facts Facts)
	Publish  func(Result)
}

// Maker draws one preview after the other, behind everything else. It is safe for concurrent use.
type Maker struct {
	Config
	// Open and GiveUp are how a file on a drive that doesn't answer is given up on. Tests replace them before use.
	Open   func(path string) (*os.File, os.FileInfo, error)
	GiveUp func(path string) <-chan time.Time

	mu      sync.Mutex
	changed *sync.Cond
	seq     int
	height  int
	queue   []Want
	current Want
	drawn   int                // the height of the current one
	cancel  context.CancelFunc // of the current one, nil when there is none
	failed  map[Key]string     // a refused file is under height 0, whatever is wanted of it
	opening map[string]*opening
	// forgotten counts how often a file was forgotten, so that no picture of what it was before is kept.
	forgotten map[string]int
	all       int             // how often everything was forgotten
	made      map[string]bool // the files that may have a picture in the cache
	closed    bool
	stopped   chan struct{}
}

func New(config Config) *Maker {
	m := &Maker{
		Config:    config,
		Open:      open,
		GiveUp:    func(string) <-chan time.Time { return time.After(openLimit) },
		failed:    map[Key]string{},
		opening:   map[string]*opening{},
		forgotten: map[string]int{},
		made:      map[string]bool{},
		stopped:   make(chan struct{}),
	}
	m.changed = sync.NewCond(&m.mu)
	go m.run()
	return m
}

// Set replaces everything that is wanted, the most important first. height is in device pixels. An empty list stops
// the work. seq numbers the lists, so one that was overtaken changes nothing.
func (m *Maker) Set(seq, height int, wants []Want) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || seq <= m.seq {
		return
	}
	m.seq, m.height = seq, min(max(height, minHeight), maxHeight)
	wants = wants[:min(len(wants), maxWants)]
	m.queue = slices.Clone(wants)
	if m.cancel != nil {
		if m.drawn == m.height && slices.Contains(wants, m.current) {
			m.queue = slices.DeleteFunc(m.queue, func(w Want) bool { return w == m.current })
		} else {
			// Cancelled for good: wanted again, it is made again.
			m.cancel()
			m.cancel = nil
		}
	}
	m.changed.Signal()
}

// Forget drops what was made of the file.
func (m *Maker) Forget(path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.forgotten[path]++
	m.Cache.Remove(path)
}

// ForgetAll drops all previews. A file that was written anew can be a recent one under several names.
func (m *Maker) ForgetAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.all++
	for path := range m.made {
		m.Cache.Remove(path)
	}
	clear(m.made)
}

func (m *Maker) timesForgotten(path string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.all + m.forgotten[path]
}

// errForgotten means that the file was written anew while it was drawn.
var errForgotten = errors.New("the file is another one by now")

// Close waits a moment for the preview being made.
func (m *Maker) Close() {
	m.mu.Lock()
	m.closed, m.queue = true, nil
	if m.cancel != nil {
		m.cancel()
	}
	m.changed.Signal()
	m.mu.Unlock()
	select {
	case <-m.stopped:
	case <-time.After(closeWait):
	}
}

func (m *Maker) next() (context.Context, Want, int, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	for !m.closed && len(m.queue) == 0 {
		m.changed.Wait()
	}
	if m.closed {
		return nil, Want{}, 0, false
	}
	m.current, m.queue = m.queue[0], m.queue[1:]
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel, m.drawn = cancel, m.height
	return ctx, m.current, m.height, true
}

func (m *Maker) run() {
	defer close(m.stopped)
	for {
		ctx, want, height, ok := m.next()
		if !ok {
			return
		}
		before := m.timesForgotten(want.Path)
		picture, code := m.make(ctx, want, height, before)
		for now := m.timesForgotten(want.Path); now != before && ctx.Err() == nil; now = m.timesForgotten(want.Path) {
			before = now
			picture, code = m.make(ctx, want, height, before)
		}
		if ctx.Err() == nil {
			m.Publish(Result{Want: want, Picture: picture, Error: code})
		}
	}
}

type opened struct {
	file   *os.File
	info   os.FileInfo
	source *engine.Source
	err    error
}

func open(path string) (*os.File, os.FileInfo, error) {
	// Without O_NONBLOCK opening a named pipe would wait for a writer.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, info, nil
}

var (
	errLate    = errors.New("the file does not answer")
	errNotFile = errors.New("not a regular file")
)

// opening is a file whose opening hasn't come back.
type opening struct {
	done chan struct{}
	late bool // it wasn't waited for any longer
}

// reach opens the file aside, so one that never answers is left behind. It is checked there too.
func (m *Maker) reach(ctx context.Context, path string) opened {
	var late <-chan time.Time
	var mine *opening
	for {
		m.mu.Lock()
		before := m.opening[path]
		if before == nil {
			mine = &opening{done: make(chan struct{})}
			m.opening[path] = mine
		}
		dead := before != nil && before.late
		m.mu.Unlock()
		if dead {
			return opened{err: errLate}
		}
		if late == nil {
			late = m.GiveUp(path)
		}
		if before == nil {
			break
		}
		// An opening that was cancelled may still come back.
		select {
		case <-before.done:
		case <-late:
			m.giveUpOn(before)
			return opened{err: errLate}
		case <-ctx.Done():
			return opened{err: ctx.Err()}
		}
	}
	open, answer := m.Open, make(chan opened)
	given := make(chan struct{})
	go func() {
		var o opened
		o.file, o.info, o.err = open(path)
		if o.err == nil {
			o.source, o.err = m.source(ctx, path, o)
		}
		m.mu.Lock()
		delete(m.opening, path)
		m.mu.Unlock()
		close(mine.done)
		select {
		case answer <- o:
		case <-given:
			if o.file != nil {
				o.file.Close()
			}
		}
	}()
	select {
	case o := <-answer:
		return o
	case <-late:
		m.giveUpOn(mine)
		close(given)
		return opened{err: errLate}
	case <-ctx.Done():
		close(given)
		return opened{err: ctx.Err()}
	}
}

func (m *Maker) giveUpOn(o *opening) {
	m.mu.Lock()
	o.late = true
	m.mu.Unlock()
}

// source reads from the file as needed, so a large one isn't read whole for one small picture.
func (m *Maker) source(ctx context.Context, path string, o opened) (*engine.Source, error) {
	if !o.info.Mode().IsRegular() {
		return nil, errNotFile
	}
	// Counting takes long, so a refusal is remembered for this version of the file.
	key := Key{Path: path, Size: o.info.Size(), Modified: o.info.ModTime().UnixNano()}
	m.mu.Lock()
	_, refused := m.failed[key]
	m.mu.Unlock()
	if refused {
		return nil, pdfwrite.ErrTooLarge
	}
	source, err := pdfwrite.NewSource(ctx, o.file, o.info.Size(), "")
	if errors.Is(err, pdfwrite.ErrTooLarge) {
		log.Infof("preview of %q: %v", path, err)
		m.mu.Lock()
		m.failed[key] = engine.CodeTooLarge
		m.mu.Unlock()
	}
	return source, err
}

func codeOf(err error) string {
	switch {
	case errors.Is(err, errLate):
		return engine.CodeTimeout
	case errors.Is(err, pdfwrite.ErrTooLarge):
		return engine.CodeTooLarge
	case errors.Is(err, errNotFile):
		return engine.CodeNotPDF
	case errors.Is(err, fs.ErrNotExist):
		return "NOTFOUND"
	case errors.Is(err, fs.ErrPermission):
		return "EACCES"
	}
	if code := engine.CodeOf(err); code != "" {
		return code
	}
	return "EIO"
}

func (m *Maker) make(ctx context.Context, want Want, height, forgotten int) (Picture, string) {
	o := m.reach(ctx, want.Path)
	if o.file != nil {
		defer o.file.Close()
	}
	if o.err != nil {
		return Picture{}, codeOf(o.err)
	}
	page := 0
	if want.Read {
		page = m.ReadPage(want.Path)
	}
	key := Key{want.Path, o.info.Size(), o.info.ModTime().UnixNano(), page, height}
	if picture, ok := m.Cache.Get(key); ok {
		return picture, ""
	}
	m.mu.Lock()
	code, bad := m.failed[key]
	m.mu.Unlock()
	if bad {
		return Picture{}, code
	}
	picture, err := m.draw(ctx, o, key, forgotten)
	if err == nil {
		return picture, ""
	}
	code = codeOf(err)
	if code == engine.CodePassword {
		m.Learned(want.Path, o.info, Facts{Locked: true})
	}
	// A full disk says nothing about the file. Lack of memory is remembered, or the file is loaded again each time.
	if ctx.Err() == nil && (engine.CodeOf(err) != "" || errors.Is(err, engine.ErrNoMemory)) {
		log.Infof("preview of %q: %v", want.Path, err)
		m.mu.Lock()
		m.failed[key] = code
		m.mu.Unlock()
	}
	return Picture{}, code
}

func (m *Maker) draw(ctx context.Context, o opened, key Key, forgotten int) (Picture, error) {
	var (
		pixels        []byte
		width, height int
		facts         Facts
	)
	defer m.Engine.Forget(o.source)
	err := m.Engine.With(ctx, o.source, engine.Idle, func(d engine.Doc) error {
		boxes, err := d.Pages()
		if err != nil {
			return err
		}
		if len(boxes) == 0 || !(boxes[0].Width > 0) || !(boxes[0].Height > 0) {
			return errors.New("no page to draw")
		}
		facts = Facts{Pages: len(boxes), Shape: boxes[0].Width / boxes[0].Height}
		page := min(max(key.Page, 0), len(boxes)-1)
		width, height = size(boxes[page], key.Height)
		pixels = make([]byte, width*height*4)
		return d.Render(engine.RenderRequest{Page: page, W: width, H: height, Width: width, Height: height}, pixels)
	})
	if err != nil {
		return Picture{}, err
	}
	m.Learned(key.Path, o.info, facts)
	ppm := tiles.EncodePPM(nil, pixels, width, height)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.all+m.forgotten[key.Path] != forgotten {
		return Picture{}, errForgotten
	}
	m.made[key.Path] = true
	return m.Cache.Put(key, ppm, width, height)
}

// size is that of a picture of the page that is high pixels high, or less for a very wide page.
func size(box engine.PageBox, high int) (width, height int) {
	ratio := box.Width / box.Height
	if !(ratio > 0) {
		ratio = 1
	}
	height = high
	if ratio > maxRatio {
		height = max(1, int(math.Round(float64(high)*maxRatio/ratio)))
		ratio = float64(high) * maxRatio / float64(height)
	}
	return max(1, int(math.Round(float64(height)*ratio))), height
}
