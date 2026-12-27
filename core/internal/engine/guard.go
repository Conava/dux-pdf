package engine

import (
	"sync"
	"sync/atomic"
	"time"
)

// Unhurried changes these.
var (
	renderLimit   = 10 * time.Second
	textLimit     = 30 * time.Second
	assembleLimit = 120 * time.Second
	widthLimit    = 2 * time.Second
	startWait     = time.Minute // for a worker to start
)

// Unhurried makes the time limits of calls so long that only a call that hangs reaches one. It is for tests, whose
// results must not depend on how fast the machine is, and has to be called before an engine is used.
func Unhurried() {
	renderLimit, textLimit, assembleLimit = time.Hour, time.Hour, time.Hour
	signatureLimit, memoryWait, widthLimit, startWait = time.Hour, time.Hour, time.Hour, time.Hour
}

const stopBefore = time.Second // how long before its limit a drawing is told to stop

var hurry atomic.Int64

// Hurry cuts the time limit of every call to at most this, until it is called with 0. It is for tests of the limits in
// an app that is otherwise Unhurried, and safe while calls run.
func Hurry(most time.Duration) { hurry.Store(int64(most)) }

// guarded adds time limits to it and makes it a Doc.
type document interface {
	Pages() ([]PageBox, error)
	Box(page int) (PageBox, error)
	// These loop over what a file lists, and end when stop says that nobody waits for them any more.
	Info(stop func() bool) (DocInfo, error)
	Outline(stop func() bool) ([]OutlineItem, error)
	Links(page int, stop func() bool) ([]Link, error)
	Annots(page int, stop func() bool) ([]RawAnnot, error)
	Text(page int) (PageText, error)
	// The picture stays valid until the next call.
	draw(r RenderRequest, stop func() bool) (pixels []byte, stride int, err error)
	close()
}

type watchdog struct {
	hung chan struct{}

	mu      sync.Mutex
	call    int
	running bool
	expired bool
	timer   *time.Timer
	since   time.Time
	left    time.Duration // of the limit, at the time since
}

func newWatchdog() *watchdog { return &watchdog{hung: make(chan struct{})} }

func (w *watchdog) begin(limit time.Duration) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.expired {
		return false
	}
	w.call++
	w.running = true
	w.left = limit
	w.count()
	return true
}

func (w *watchdog) count() {
	call := w.call
	w.since = time.Now()
	w.timer = time.AfterFunc(w.left, func() { w.expire(call) })
}

// The time stops while a call waits for its turn.
func (w *watchdog) pause(waiting bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case !w.running || w.expired:
	case waiting:
		w.timer.Stop()
		w.left -= time.Since(w.since)
		w.call++ // the timer may have fired just now
	default:
		w.count()
	}
}

func (w *watchdog) nearlyOver(left time.Duration) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.expired || w.left-time.Since(w.since) < left
}

func (w *watchdog) end() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.running = false
	w.timer.Stop()
	return !w.expired
}

func (w *watchdog) expire(call int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.running || w.call != call {
		return
	}
	w.expired = true
	close(w.hung)
}

func (w *watchdog) hasExpired() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.expired
}

func limited[T any](w *watchdog, limit time.Duration, call func() (T, error)) (T, error) {
	var none T
	if most := time.Duration(hurry.Load()); most > 0 {
		limit = min(limit, most)
	}
	if !w.begin(limit) {
		return none, errTimeout
	}
	result, err := call()
	if !w.end() {
		return none, errTimeout
	}
	return result, err
}

var errTimeout = newError(CodeTimeout, "PDFium did not answer in time")

// The worker below it may be replaced between two calls.
type guarded struct {
	open  func() (document, error)
	dog   *watchdog
	renew func() bool // replaces a worker that lacked memory because of something else than the last call
}

func ask[T any](g guarded, limit time.Duration, call func(document) (T, error)) (T, error) {
	for {
		result, err := limited(g.dog, limit, func() (T, error) {
			doc, err := g.open()
			if err != nil {
				var none T
				return none, err
			}
			return call(doc)
		})
		if g.renew == nil || !g.renew() {
			return result, err
		}
	}
}

func (g guarded) Pages() ([]PageBox, error) { return ask(g, renderLimit, document.Pages) }

func (g guarded) Box(page int) (PageBox, error) {
	return ask(g, renderLimit, func(d document) (PageBox, error) { return d.Box(page) })
}

func (g guarded) Info() (DocInfo, error) {
	return ask(g, renderLimit, func(d document) (DocInfo, error) { return d.Info(g.dog.hasExpired) })
}

func (g guarded) Outline() ([]OutlineItem, error) {
	return ask(g, renderLimit, func(d document) ([]OutlineItem, error) { return d.Outline(g.dog.hasExpired) })
}

func (g guarded) Links(page int) ([]Link, error) {
	return ask(g, renderLimit, func(d document) ([]Link, error) { return d.Links(page, g.dog.hasExpired) })
}

func (g guarded) Annots(page int) ([]RawAnnot, error) {
	return ask(g, renderLimit, func(d document) ([]RawAnnot, error) { return d.Annots(page, g.dog.hasExpired) })
}

func (g guarded) Text(page int) (PageText, error) {
	return ask(g, textLimit, func(d document) (PageText, error) { return d.Text(page) })
}

func (g guarded) Render(r RenderRequest, dst []byte) error {
	if err := r.check(len(dst)); err != nil {
		return err
	}
	type picture struct {
		pixels []byte
		stride int
	}
	// go-pdfium keeps the function below for good when the drawing crashes, so it must not hold on to the document.
	dog := g.dog
	// dst is filled only after the call came back in time: past the limit its owner may use it again.
	pic, err := ask(g, renderLimit, func(d document) (picture, error) {
		pixels, stride, err := d.draw(r, func() bool { return dog.nearlyOver(stopBefore) })
		return picture{pixels, stride}, err
	})
	if err != nil {
		return err
	}
	row := r.Width * 4
	for y := range r.Height {
		copy(dst[y*row:(y+1)*row], pic.pixels[y*pic.stride:])
	}
	return nil
}

const (
	maxSide = 100_000
	maxArea = 64 << 20
)

func (r RenderRequest) check(size int) error {
	switch {
	case r.W > maxSide || r.H > maxSide || r.Width > maxSide || r.Height > maxSide:
		return newError(CodeTooLarge, "page of %dx%d pixels is too large", r.W, r.H)
	case r.Width < 1 || r.Height < 1 || r.Width*r.Height > maxArea:
		return newError(CodeTooLarge, "can't draw %dx%d pixels", r.Width, r.Height)
	case size < r.Width*r.Height*4:
		return newError(CodeTooLarge, "%d bytes are too few for %dx%d pixels", size, r.Width, r.Height)
	}
	return nil
}
