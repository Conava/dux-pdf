package engine

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
)

const (
	renderSlots     = 3
	backgroundSlots = 1
	idleAfter       = 15 * time.Second
	idleHidden      = time.Second
	idleSwollen     = 5 * time.Second
	maxRenewals     = 5
	patience        = 100 * time.Millisecond // how long a source waits while others hold every slot
	maxOpenSources  = 4
	maxRenders      = 2000 // PDFium keeps some memory for good, so a used instance is replaced
	closeWait       = time.Second
	stopWait        = 2 * time.Second
)

type runtime interface {
	start() (instance, error)
	onShortage(free func()) // free is called when a running instance waits for memory
	close()
}

type instance interface {
	open(src *Source) (document, error)
	broken() bool                                             // a call failed in a way that leaves PDFium's memory undefined
	begin(turn uint64, fresh bool, paused func(waiting bool)) // before every call; see linearMemory
	swollen() bool                                            // it holds much more memory than it needs at rest
	wasteful() bool                                           // it holds so much that it shouldn't be kept
	// unfit is not nil once results can't be trusted, for example because the instance was refused memory: PDFium
	// may go on and leave something out. Without a code it has nothing to do with the last call.
	unfit() error
	interrupt()
	close()
	kill() // closes without calling into PDFium; no call may be running
}

type pool struct {
	runtime func() (runtime, error)

	mu      sync.Mutex
	started runtime
	workers int
	lanes   [2]lane
	idle    []*worker
	stuck   int
	turns   uint64
	hidden  bool
	closed  bool
	drained chan struct{} // closed when nothing runs any more after Close
}

type lane struct {
	slots, running int
	sources        map[*Source]int // how many slots each source holds; nil when that doesn't matter
	stalled        bool            // a request waited for patience while every slot was taken
	waiting        []*waiter
}

type waiter struct {
	src   *Source
	prio  Priority
	ready chan struct{}
}

type worker struct {
	inst    instance
	docs    []openDoc // most recently used last
	calls   int
	renders int
	timer   *time.Timer
}

type openDoc struct {
	src *Source
	doc document
}

func newPool(start func() (runtime, error)) *pool {
	p := &pool{
		lanes:   [2]lane{{slots: renderSlots, sources: map[*Source]int{}}, {slots: backgroundSlots}},
		drained: make(chan struct{}),
	}
	p.runtime = sync.OnceValues(func() (runtime, error) {
		rt, err := start()
		if err != nil {
			return nil, fmt.Errorf("start PDFium: %w", err)
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.closed {
			rt.close()
			return nil, ErrClosed
		}
		rt.onShortage(func() { p.closeIdle(func(w *worker) bool { return w.inst.swollen() }) })
		p.started = rt
		return rt, nil
	})
	return p
}

func (p *pool) laneOf(prio Priority) *lane {
	if prio == Background {
		return &p.lanes[1]
	}
	return &p.lanes[0]
}

func (p *pool) With(ctx context.Context, src *Source, prio Priority, fn func(Doc) error) error {
	if err := p.enter(ctx, src, prio); err != nil {
		return err
	}
	w, err := p.worker(src)
	if err != nil {
		p.leave(src, prio)
		return err
	}
	return p.run(w, src, prio, fn)
}

// After a call that hung, a source gets one slot at a time. While the lane is stalled there is one more slot, for a
// source that has none.
func (l *lane) admits(src *Source) bool {
	slots, none := l.slots, l.sources[src] == 0
	if l.stalled && none {
		slots++
	}
	return l.running < slots && (none || src == nil || src.hung.Load() == 0)
}

func (l *lane) admit() {
	for at := 0; at < len(l.waiting); {
		if l.admits(l.waiting[at].src) {
			l.start(at)
		} else {
			at++
		}
	}
}

func (l *lane) start(at int) {
	w := l.waiting[at]
	l.waiting = slices.Delete(l.waiting, at, at+1)
	l.take(w.src)
	close(w.ready)
}

func (l *lane) take(src *Source) {
	l.running++
	if l.sources != nil {
		l.sources[src]++
	}
}

func (l *lane) give(src *Source) {
	l.running--
	l.stalled = l.stalled && l.running >= l.slots
	if l.sources == nil {
		return
	}
	if l.sources[src]--; l.sources[src] == 0 {
		delete(l.sources, src)
	}
}

func (p *pool) takeSlot(ctx context.Context, prio Priority) error { return p.enter(ctx, nil, prio) }

func (p *pool) freeSlot(prio Priority) { p.leave(nil, prio) }

// Slots go to the highest priority first, then to who waited longest.
func (p *pool) enter(ctx context.Context, src *Source, prio Priority) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrClosed
	}
	l := p.laneOf(prio)
	if l.admits(src) {
		l.take(src)
		p.mu.Unlock()
		return nil
	}
	mine := &waiter{src: src, prio: prio, ready: make(chan struct{})}
	at, _ := slices.BinarySearchFunc(l.waiting, prio+1, func(w *waiter, prio Priority) int { return int(w.prio - prio) })
	l.waiting = slices.Insert(l.waiting, at, mine)
	p.mu.Unlock()

	stall := time.AfterFunc(patience, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if l.sources != nil && l.running >= l.slots && slices.Contains(l.waiting, mine) {
			l.stalled = true
			l.admit()
		}
	})
	defer stall.Stop()
	select {
	case <-mine.ready:
	case <-ctx.Done():
		p.mu.Lock()
		at := slices.Index(l.waiting, mine)
		if at >= 0 {
			l.waiting = slices.Delete(l.waiting, at, at+1)
		}
		p.mu.Unlock()
		if at < 0 {
			p.leave(src, prio)
		}
		return ctx.Err()
	}
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		p.leave(src, prio)
		return ErrClosed
	}
	return nil
}

func (p *pool) leave(src *Source, prio Priority) {
	p.mu.Lock()
	defer p.mu.Unlock()
	l := p.laneOf(prio)
	l.give(src)
	l.admit()
	p.checkDrained()
}

func (p *pool) running() int { return p.lanes[0].running + p.lanes[1].running }

func (p *pool) checkDrained() {
	if !p.closed || p.running() > 0 {
		return
	}
	select {
	case <-p.drained:
	default:
		close(p.drained)
	}
}

// The caller holds a slot.
func (p *pool) worker(src *Source) (*worker, error) {
	p.mu.Lock()
	if n := len(p.idle); n > 0 {
		best := slices.IndexFunc(p.idle, func(w *worker) bool { return w.has(src) })
		if best < 0 {
			best = n - 1
		}
		w := p.idle[best]
		p.idle = slices.Delete(p.idle, best, best+1)
		w.timer.Stop()
		p.mu.Unlock()
		return w, nil
	}
	p.mu.Unlock()

	rt, err := p.runtime()
	if err != nil {
		return nil, err
	}
	inst, err := rt.start()
	if err != nil {
		return nil, fmt.Errorf("start PDFium worker: %w", err)
	}
	p.count(1)
	return &worker{inst: inst}, nil
}

func (p *pool) closeWorker(w *worker) {
	if w.inst.broken() {
		p.discard(w)
		return
	}
	w.inst.close()
	p.count(-1)
}

func (p *pool) count(change int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.workers += change
	log.Debugf("engine: %d workers", p.workers)
}

func (p *pool) run(w *worker, src *Source, prio Priority, fn func(Doc) error) error {
	dog := newWatchdog()
	done := make(chan error, 1)
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		defer func() {
			if r := recover(); r != nil {
				log.Errorf("engine callback panic: %v\n%s", r, debug.Stack())
				done <- fmt.Errorf("engine callback panic: %v", r)
			}
		}()
		g := p.guard(w, src, dog)
		if _, err := ask(g, renderLimit, func(document) (struct{}, error) { return struct{}{}, nil }); err != nil {
			done <- err
			return
		}
		done <- fn(g)
	}()

	select {
	case err := <-done:
		if refused := w.inst.unfit(); refused != nil {
			err = refused
		}
		if errors.Is(err, errTimeout) {
			src.hung.Add(1)
		}
		p.release(w, src, prio)
		return err
	case <-dog.hung:
	}

	src.hung.Add(1)
	w.inst.interrupt()
	select {
	case <-returned:
		p.discard(w)
	case <-time.After(stopWait):
		log.Warnf("a PDFium call did not stop")
		p.mu.Lock()
		p.stuck++
		p.mu.Unlock()
		go func() {
			<-returned
			p.discard(w)
			p.mu.Lock()
			p.stuck--
			p.mu.Unlock()
		}()
	}
	p.leave(src, prio)
	return errTimeout
}

// A call that failed for what others did, or an earlier call on this worker, is made again on a new one.
func (p *pool) guard(w *worker, src *Source, dog *watchdog) guarded {
	p.mu.Lock()
	p.turns++
	turn := p.turns
	p.mu.Unlock()
	w.renders++
	renewed := 0
	return guarded{
		dog: dog,
		open: func() (document, error) {
			// The first call only opens the document.
			w.inst.begin(turn, w.calls <= 1, dog.pause)
			w.calls++
			return w.open(src)
		},
		renew: func() bool {
			if err := w.inst.unfit(); err == nil || CodeOf(err) != "" || renewed >= maxRenewals || dog.hasExpired() {
				return false
			}
			renewed++
			rt, err := p.runtime()
			if err != nil {
				return false
			}
			w.inst.kill()
			inst, err := rt.start()
			if err != nil {
				log.Warnf("start PDFium worker: %v", err)
				return false
			}
			w.inst, w.docs, w.calls = inst, nil, 1
			return true
		},
	}
}

func (p *pool) discard(w *worker) {
	w.inst.kill()
	p.count(-1)
}

func (w *worker) has(src *Source) bool {
	return slices.ContainsFunc(w.docs, func(d openDoc) bool { return d.src == src })
}

func (w *worker) open(src *Source) (document, error) {
	if i := slices.IndexFunc(w.docs, func(d openDoc) bool { return d.src == src }); i >= 0 {
		d := w.docs[i]
		w.docs = append(slices.Delete(w.docs, i, i+1), d)
		return d.doc, nil
	}
	if len(w.docs) >= maxOpenSources {
		w.docs[0].doc.close()
		w.docs = slices.Delete(w.docs, 0, 1)
		if err := w.inst.unfit(); err != nil {
			return nil, err
		}
	}
	doc, err := w.inst.open(src)
	if err != nil {
		return nil, err
	}
	w.docs = append(w.docs, openDoc{src: src, doc: doc})
	return doc, nil
}

func (p *pool) release(w *worker, src *Source, prio Priority) {
	p.mu.Lock()
	keep := !p.closed && w.renders < maxRenders && !w.inst.broken() && !w.inst.wasteful() &&
		!slices.ContainsFunc(w.docs, func(d openDoc) bool { return d.src.forgotten.Load() })
	if keep {
		rest := idleAfter
		switch {
		case p.hidden:
			rest = idleHidden
		case w.inst.swollen():
			rest = idleSwollen
		}
		w.timer = time.AfterFunc(rest, func() { p.closeIdle(func(other *worker) bool { return other == w }) })
		p.idle = append(p.idle, w)
	}
	p.mu.Unlock()
	if !keep {
		p.closeWorker(w)
	}
	p.leave(src, prio)
	if !keep {
		p.returnMemory()
	}
}

func (p *pool) closeIdle(which func(*worker) bool) {
	if p.dropIdle(which) {
		p.returnMemory()
	}
}

func (p *pool) dropIdle(which func(*worker) bool) (any bool) {
	p.mu.Lock()
	var gone []*worker
	p.idle = slices.DeleteFunc(p.idle, func(w *worker) bool {
		if !which(w) {
			return false
		}
		w.timer.Stop()
		gone = append(gone, w)
		return true
	})
	p.mu.Unlock()
	for _, w := range gone {
		p.closeWorker(w)
	}
	return len(gone) > 0
}

func (p *pool) returnMemory() {
	p.mu.Lock()
	resting := !p.closed && len(p.idle)+p.running() == 0
	p.mu.Unlock()
	if resting {
		debug.FreeOSMemory()
	}
}

func (p *pool) Trim(hidden bool) {
	p.mu.Lock()
	p.hidden = hidden
	p.mu.Unlock()
	if hidden {
		p.dropIdle(func(*worker) bool { return true })
		p.returnMemory() // the window gave up more than workers
	}
}

func (p *pool) Forget(src *Source) {
	src.forgotten.Store(true)
	p.closeIdle(func(w *worker) bool { return w.has(src) })
}

// A runtime with a stuck call is left alone, because closing it would wait for that call.
func (p *pool) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	for i := range p.lanes {
		l := &p.lanes[i]
		for len(l.waiting) > 0 {
			l.start(0)
		}
	}
	p.checkDrained()
	p.mu.Unlock()
	p.closeIdle(func(*worker) bool { return true })

	select {
	case <-p.drained:
	case <-time.After(closeWait):
		return errors.New("engine closed while a call was running")
	}
	p.mu.Lock()
	rt, stuck := p.started, p.stuck
	p.started = nil
	p.mu.Unlock()
	if rt != nil && stuck == 0 {
		rt.close()
	}
	return nil
}
