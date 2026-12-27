// Package enginetest gives the tests of a package one engine to share, since starting one checks and prepares all of
// PDFium, which takes over a second under the race detector. It is apart from pdftest, which the tests of the engine
// use.
package enginetest

import (
	"bytes"
	"context"
	"io"
	"sync"
	"testing"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

func init() {
	engine.Unhurried()
	engine.WithoutSystemFonts()
}

var (
	mu      sync.Mutex
	engines = map[string]engine.Engine{}
)

func of(cache string) engine.Engine {
	mu.Lock()
	defer mu.Unlock()
	if engines[cache] == nil {
		engines[cache] = engine.New(cache)
	}
	return engines[cache]
}

// Warm waits until the shared engine has started, so that no test has to.
func Warm(cache string) error {
	data := pdftest.Text(1)
	src, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), "")
	if err != nil {
		return err
	}
	e := of(cache)
	defer e.Forget(src)
	return e.With(context.Background(), src, engine.Interactive, func(engine.Doc) error { return nil })
}

// Start gives a test the shared engine as if it were its own: it is closed when the test ends, no call may be running
// then, and no document stays open for the next test. A test that lets a call run into its time limit, or that needs
// limits of its own, starts its own engine.
func Start(t testing.TB, cache string) engine.Engine {
	t.Helper()
	l := &lease{Engine: of(cache), t: t}
	t.Cleanup(func() {
		_ = l.Close()
		done := make(chan struct{})
		go func() { l.calls.Wait(); close(done) }()
		await.Next(t, done, "a call into the shared engine to end")
		// Hiding the window closes every idle worker with its documents.
		l.Trim(true)
		l.Trim(false)
	})
	return l
}

type lease struct {
	engine.Engine
	t      testing.TB
	mu     sync.Mutex
	closed bool
	calls  sync.WaitGroup
}

func (l *lease) enter() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return false
	}
	l.calls.Add(1)
	return true
}

func (l *lease) done(err error) error {
	defer l.calls.Done()
	if engine.CodeOf(err) == engine.CodeTimeout {
		l.t.Error("a call ran into its time limit on the shared engine, which may keep its worker")
	}
	return err
}

func (l *lease) With(ctx context.Context, src *engine.Source, prio engine.Priority, fn func(engine.Doc) error) error {
	if !l.enter() {
		return engine.ErrClosed
	}
	return l.done(l.Engine.With(ctx, src, prio, fn))
}

func (l *lease) Assemble(ctx context.Context, plan engine.Assembly, w io.Writer) error {
	if !l.enter() {
		return engine.ErrClosed
	}
	return l.done(l.Engine.Assemble(ctx, plan, w))
}

func (l *lease) Print(ctx context.Context, src *engine.Source, sheet engine.Sheet, w io.Writer) error {
	if !l.enter() {
		return engine.ErrClosed
	}
	return l.done(l.Engine.Print(ctx, src, sheet, w))
}

func (l *lease) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	return nil
}
