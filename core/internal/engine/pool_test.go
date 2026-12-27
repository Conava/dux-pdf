package engine

import (
	"context"
	"errors"
	"io"
	goruntime "runtime"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

// takes is work of a fake that takes this long on the virtual clock of synctest.
func takes(d time.Duration) {
	time.Sleep(d) //nolint:forbidigo // virtual time, inside synctest only
}

func virtualSince(start time.Time) time.Duration {
	return time.Since(start) //nolint:forbidigo // virtual time, inside synctest only
}

var errNoInstance = errors.New("no memory for an instance")

// Calls on a hung source return only when they are interrupted, or for a deaf one when the test ends.
type fakeRuntime struct {
	deaf          bool
	broken        atomic.Bool
	killed        atomic.Int32
	refuse        func(started int32) error // what the instance started as this one says about its memory
	wasteful      atomic.Bool
	slow          atomic.Bool
	crashing      atomic.Bool
	failing       atomic.Bool // no instance starts
	drawing       func(paused func(waiting bool), stop func() bool)
	listing       func(stop func() bool)
	short         func()
	swollen       atomic.Bool
	hung          *Source
	release       chan struct{}
	started, live atomic.Int32
	renders       sync.Map // *Source to *atomic.Int32
}

func (r *fakeRuntime) start() (instance, error) {
	if r.failing.Load() {
		return nil, errNoInstance
	}
	number := r.started.Add(1)
	r.live.Add(1)
	return &fakeInstance{runtime: r, stopped: make(chan struct{}), number: number}, nil
}

func (r *fakeRuntime) close() {}

func (r *fakeRuntime) onShortage(free func()) { r.short = free }

func (r *fakeRuntime) rendersOf(src *Source) *atomic.Int32 {
	n, _ := r.renders.LoadOrStore(src, new(atomic.Int32))
	return n.(*atomic.Int32)
}

type fakeInstance struct {
	runtime *fakeRuntime
	stopped chan struct{}
	drawing atomic.Bool
	number  int32
	crashed bool
	paused  func(waiting bool)
}

func (i *fakeInstance) open(src *Source) (document, error) {
	return &fakeDoc{document: nil, instance: i, src: src}, nil
}
func (i *fakeInstance) broken() bool   { return i.runtime.broken.Load() || i.crashed }
func (i *fakeInstance) close()         { i.runtime.live.Add(-1) }
func (i *fakeInstance) swollen() bool  { return i.runtime.swollen.Load() }
func (i *fakeInstance) wasteful() bool { return i.runtime.wasteful.Load() }
func (i *fakeInstance) interrupt()     { close(i.stopped) }
func (i *fakeInstance) begin(_ uint64, _ bool, paused func(bool)) {
	i.paused = paused
}
func (i *fakeInstance) unfit() error {
	if i.crashed {
		return errCrashed
	}
	if i.runtime.refuse == nil {
		return nil
	}
	return i.runtime.refuse(i.number)
}
func (i *fakeInstance) kill() {
	if i.drawing.Load() {
		panic("killed an instance in the middle of a call")
	}
	i.runtime.live.Add(-1)
	i.runtime.killed.Add(1)
}

type fakeDoc struct {
	document
	instance *fakeInstance
	src      *Source
}

func (d *fakeDoc) draw(_ RenderRequest, stop func() bool) ([]byte, int, error) {
	d.instance.drawing.Store(true)
	defer d.instance.drawing.Store(false)
	d.instance.runtime.rendersOf(d.src).Add(1)
	if d.instance.runtime.slow.Load() {
		return nil, 0, errTimeout
	}
	if draw := d.instance.runtime.drawing; draw != nil {
		draw(d.instance.paused, stop)
	}
	if d.src == d.instance.runtime.hung {
		stopped := d.instance.stopped
		if d.instance.runtime.deaf {
			stopped = nil
		}
		select {
		case <-stopped:
			return nil, 0, errors.New("stopped")
		case <-d.instance.runtime.release:
		}
	}
	return make([]byte, 4), 4, nil
}
func (d *fakeDoc) Annots(_ int, stop func() bool) ([]RawAnnot, error) {
	d.instance.runtime.listing(stop)
	return nil, nil
}
func (d *fakeDoc) close() {
	if d.instance.runtime.crashing.Load() {
		d.instance.crashed = true
	}
}

func fakePool(hung *Source) (p *pool, rt *fakeRuntime, release func()) {
	rt = &fakeRuntime{hung: hung, release: make(chan struct{})}
	return newPool(func() (runtime, error) { return rt, nil }), rt, func() { close(rt.release) }
}

func renderOnce(p *pool, src *Source, prio Priority) error {
	return p.With(context.Background(), src, prio, func(d Doc) error {
		return d.Render(RenderRequest{Width: 1, Height: 1}, make([]byte, 4))
	})
}

func TestHungCallTimesOutWithoutHoldingUpOtherDocuments(t *testing.T) {
	for _, deaf := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			hung, other := &Source{}, &Source{}
			p, rt, release := fakePool(hung)
			rt.deaf = deaf
			gone := renderLimit
			if deaf {
				gone += stopWait
			}

			start := time.Now()
			results := make(chan error, renderSlots)
			for range renderSlots {
				go func() { results <- renderOnce(p, hung, Interactive) }()
			}
			synctest.Wait()
			for range 20 {
				require.NoError(t, renderOnce(p, other, Interactive))
			}
			assert.LessOrEqual(t, virtualSince(start), 200*time.Millisecond, "the other document waited")

			for range renderSlots {
				assert.Equal(t, CodeTimeout, CodeOf(<-results))
			}
			assert.Equal(t, gone, virtualSince(start))
			if !deaf {
				assert.EqualValues(t, renderSlots, rt.killed.Load(), "an interrupted worker is not used again")
			}

			// Every slot is free again, also when the calls go on.
			for range renderSlots {
				go func() { results <- renderOnce(p, other, Interactive) }()
			}
			for range renderSlots {
				require.NoError(t, <-results)
			}

			// From now on the source gets one slot at a time.
			before := rt.rendersOf(hung).Load()
			for range renderSlots {
				go func() { results <- renderOnce(p, hung, Interactive) }()
			}
			synctest.Wait()
			start = time.Now()
			require.NoError(t, renderOnce(p, other, Interactive))
			assert.Zero(t, virtualSince(start), "the other document waited")
			assert.EqualValues(t, 1, rt.rendersOf(hung).Load()-before)
			for range renderSlots {
				assert.Equal(t, CodeTimeout, CodeOf(<-results))
			}

			release()
			require.NoError(t, p.Close())
			synctest.Wait()
			assert.Zero(t, rt.live.Load())
		})
	}
}

func TestTheTimeLimitOfACall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, rt, release := fakePool(nil)
		defer release()
		defer p.Close()
		src := &Source{}

		rt.drawing = func(paused func(bool), stop func() bool) {
			takes(renderLimit - 4*time.Second)
			paused(true)
			takes(3 * renderLimit)
			paused(false)
			takes(2 * time.Second)
			assert.False(t, stop(), "told to stop too early")
			takes(1500 * time.Millisecond)
			assert.True(t, stop(), "not told to stop before the limit")
		}
		require.NoError(t, renderOnce(p, src, Interactive), "waiting counted against the limit")

		rt.drawing = nil
		rt.slow.Store(true)
		assert.Equal(t, CodeTimeout, CodeOf(renderOnce(p, src, Interactive)))
		assert.EqualValues(t, 1, rt.live.Load(), "its worker is as good as before")

		entered, busy := make(chan struct{}, 2), make(chan struct{})
		for range 2 {
			go p.With(context.Background(), src, Interactive, func(Doc) error {
				entered <- struct{}{}
				<-busy
				return nil
			})
		}
		synctest.Wait()
		assert.Len(t, entered, 1, "a drawing that was stopped counts as hung, so its source gets one slot")
		close(busy)
	})
}

func TestALateDrawingIsNotHandedOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, rt, release := fakePool(nil)
		defer release()
		defer p.Close()
		rt.drawing = func(func(bool), func() bool) { takes(renderLimit + time.Second) }
		dst, drawn := []byte{1, 2, 3, 4}, make(chan error, 1)
		err := p.With(t.Context(), &Source{}, Interactive, func(d Doc) error {
			err := d.Render(RenderRequest{Width: 1, Height: 1}, dst)
			drawn <- err
			return err
		})
		assert.Equal(t, CodeTimeout, CodeOf(err))
		assert.Equal(t, CodeTimeout, CodeOf(<-drawn), "a late result was handed out")
		assert.Equal(t, []byte{1, 2, 3, 4}, dst, "its owner may be using it again")
	})
}

func TestAWorkerThatShouldNotBeUsedAgainIsGone(t *testing.T) {
	tests := map[string]struct {
		set       func(*fakeRuntime)
		forgotten bool // the source, while the call runs
		code      string
		killed    int32
	}{
		"broken": {set: func(rt *fakeRuntime) { rt.broken.Store(true) }, killed: 1},
		// PDFium itself reports no error then.
		"refused memory": {set: func(rt *fakeRuntime) {
			rt.refuse = func(int32) error { return newError(CodeTooLarge, "too much") }
			rt.broken.Store(true)
		}, code: CodeTooLarge, killed: 1},
		"wasteful":         {set: func(rt *fakeRuntime) { rt.wasteful.Store(true) }},
		"source forgotten": {set: func(*fakeRuntime) {}, forgotten: true},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			p, rt, release := fakePool(nil)
			defer release()
			defer p.Close()
			test.set(rt)
			src := &Source{}
			err := p.With(context.Background(), src, Interactive, func(d Doc) error {
				if test.forgotten {
					p.Forget(src)
					assert.EqualValues(t, 1, rt.live.Load(), "closed under a running call")
				}
				return d.Render(RenderRequest{Width: 1, Height: 1}, make([]byte, 4))
			})
			assert.Equal(t, test.code, CodeOf(err))
			if test.code == "" {
				assert.NoError(t, err)
			}
			assert.Zero(t, rt.live.Load())
			assert.Equal(t, test.killed, rt.killed.Load())
		})
	}
}

func TestIdleWorkersGoWhenMemoryIsShortOrNobodyLooks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := &Source{}
		p, rt, release := fakePool(nil)
		defer release()
		defer p.Close()

		require.NoError(t, renderOnce(p, src, Interactive))
		rt.short()
		assert.EqualValues(t, 1, rt.live.Load(), "a small one stays")
		await.Pass(idleAfter - time.Second)
		require.NoError(t, renderOnce(p, src, Interactive))
		assert.EqualValues(t, 1, rt.started.Load(), "the idle worker is used again")
		await.Pass(idleAfter)
		assert.Zero(t, rt.live.Load())

		rt.swollen.Store(true)
		require.NoError(t, renderOnce(p, src, Interactive))
		rt.short()
		assert.Zero(t, rt.live.Load(), "a large one makes room")
		require.NoError(t, renderOnce(p, src, Interactive))
		await.Pass(idleSwollen)
		assert.Zero(t, rt.live.Load(), "a large one rests shorter")
		rt.swollen.Store(false)

		require.NoError(t, renderOnce(p, src, Interactive))
		p.Trim(true)
		synctest.Wait()
		assert.Zero(t, rt.live.Load())

		before := rt.started.Load()
		for range 10 {
			require.NoError(t, renderOnce(p, src, Background))
			await.Pass(idleHidden / 2)
		}
		assert.EqualValues(t, 1, rt.started.Load()-before, "work goes on with one worker while hidden")
		await.Pass(idleHidden)
		assert.Zero(t, rt.live.Load())

		forced := func() uint32 {
			var stats goruntime.MemStats
			goruntime.ReadMemStats(&stats)
			return stats.NumForcedGC
		}
		collected := forced()
		p.Trim(true)
		assert.Greater(t, forced(), collected, "hiding returns memory also without an idle worker")
	})
}

func TestWaitingRequestsRunByPriorityAndCanGiveUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, release := fakePool(nil)
		defer release()
		defer p.Close()
		src := &Source{}

		busy := make(chan struct{})
		for range renderSlots {
			go p.With(context.Background(), src, Interactive, func(Doc) error { <-busy; return nil })
		}
		synctest.Wait()

		require.NoError(t, renderOnce(p, src, Background), "background work has a slot of its own")

		ctx, cancel := context.WithCancel(context.Background())
		gaveUp := make(chan error, 1)
		go func() { gaveUp <- p.With(ctx, src, Interactive, func(Doc) error { return nil }) }()
		synctest.Wait()
		cancel()
		assert.ErrorIs(t, <-gaveUp, context.Canceled)

		order := make(chan Priority, 2)
		for _, prio := range []Priority{Prefetch, Interactive} {
			go p.With(context.Background(), src, prio, func(Doc) error { order <- prio; takes(time.Second); return nil })
			synctest.Wait()
		}
		busy <- struct{}{}
		assert.Equal(t, Interactive, <-order)
		assert.Equal(t, Prefetch, <-order)
		close(busy)
	})
}

func TestAClosedEngineRunsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, rt, release := fakePool(nil)
		defer release()
		busy := make(chan struct{})
		results := make(chan error, renderSlots)
		for range renderSlots {
			go func() {
				results <- p.With(context.Background(), &Source{}, Interactive, func(Doc) error { <-busy; return nil })
			}()
		}
		synctest.Wait()
		waiting := make(chan error, 1)
		go func() { waiting <- renderOnce(p, &Source{}, Interactive) }()
		synctest.Wait()

		assert.Error(t, p.Close(), "closed while calls were running")
		assert.ErrorIs(t, <-waiting, ErrClosed)
		assert.ErrorIs(t, renderOnce(p, &Source{}, Interactive), ErrClosed)
		assert.NoError(t, p.Close(), "a second Close")

		close(busy)
		for range renderSlots {
			assert.NoError(t, <-results)
		}
		assert.Zero(t, rt.live.Load())
	})
}

func TestAWorkerThatCanNotStartIsAnErrorAndHoldsNoSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, rt, release := fakePool(nil)
		defer release()
		defer p.Close()
		rt.failing.Store(true)
		for range renderSlots + 1 {
			assert.ErrorIs(t, renderOnce(p, &Source{}, Interactive), errNoInstance)
			assert.ErrorIs(t, p.Assemble(context.Background(), Assembly{Base: &Source{}}, io.Discard), errNoInstance)
		}
		rt.failing.Store(false)
		require.NoError(t, renderOnce(p, &Source{}, Interactive))
		require.NoError(t, renderOnce(p, &Source{}, Background))

		broken := errors.New("broken module")
		none := newPool(func() (runtime, error) { return nil, broken })
		defer none.Close()
		assert.ErrorIs(t, renderOnce(none, &Source{}, Interactive), broken)
	})
}

func TestPanicInACallbackIsAnError(t *testing.T) {
	p, _, release := fakePool(nil)
	defer release()
	defer p.Close()
	err := p.With(context.Background(), &Source{}, Interactive, func(Doc) error { panic("boom") })
	assert.ErrorContains(t, err, "boom")
	require.NoError(t, renderOnce(p, &Source{}, Interactive))
}

func TestACallThatLackedMemoryBecauseOfOthersRunsAgainOnANewInstance(t *testing.T) {
	p, rt, release := fakePool(nil)
	defer release()
	defer p.Close()
	src := &Source{}
	rt.refuse = func(started int32) error {
		if started <= 2 {
			return ErrNoMemory
		}
		return nil
	}
	ran := 0
	require.NoError(t, p.With(context.Background(), src, Interactive, func(d Doc) error {
		ran++
		return d.Render(RenderRequest{Width: 1, Height: 1}, make([]byte, 4))
	}))
	assert.Equal(t, 1, ran, "the callback itself runs once")
	assert.EqualValues(t, 3, rt.started.Load())
	assert.EqualValues(t, 1, rt.live.Load())

	rt.refuse = func(int32) error { return ErrNoMemory }
	err := renderOnce(p, src, Interactive)
	assert.ErrorIs(t, err, ErrNoMemory)
	assert.Empty(t, CodeOf(err), "it says nothing about the page")
}

func TestACrashWhileAnotherDocumentIsClosedHurtsNobody(t *testing.T) {
	p, rt, release := fakePool(nil)
	defer release()
	defer p.Close()
	for range maxOpenSources {
		require.NoError(t, renderOnce(p, &Source{}, Interactive))
	}
	rt.crashing.Store(true)
	require.NoError(t, renderOnce(p, &Source{}, Interactive))
	assert.EqualValues(t, 2, rt.started.Load())
	assert.EqualValues(t, 1, rt.live.Load())
}
