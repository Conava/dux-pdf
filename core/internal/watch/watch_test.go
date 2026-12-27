package watch

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

// fakeTimer runs out when the test says so.
type fakeTimer struct {
	f       func()
	resets  atomic.Int32
	stopped atomic.Bool
}

func (t *fakeTimer) Stop() bool { t.stopped.Store(true); return true }

func (t *fakeTimer) Reset(d time.Duration) bool {
	if d == Quiet {
		t.resets.Add(1)
	}
	return true
}

func TestSeveralWritesInARowAreOneChange(t *testing.T) {
	var timers []*fakeTimer
	usual := afterFunc
	afterFunc = func(d time.Duration, f func()) timer {
		assert.Equal(t, Quiet, d)
		made := &fakeTimer{f: f}
		timers = append(timers, made)
		return made
	}
	t.Cleanup(func() { afterFunc = usual })
	var w Watcher
	t.Cleanup(w.Close)
	path, other := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	changes := 0
	_, err := w.Add(func() { changes++ }, path, path)
	require.NoError(t, err)
	stop, err := w.Add(func() {}, other)
	require.NoError(t, err)
	require.Len(t, timers, 2)
	watched, stopped := timers[0], timers[1]
	watched.f()
	assert.Equal(t, 1, changes, "the first call comes in any case")
	stop()
	assert.True(t, stopped.stopped.Load())

	for range 10 {
		before := watched.resets.Load()
		// One queue holds the events of both files, so the one of other has been handled when the one of path has.
		require.NoError(t, os.WriteFile(other, []byte("text"), 0o600))
		require.NoError(t, os.WriteFile(path, []byte("text"), 0o600))
		await.Until(t, func() bool { return watched.resets.Load() > before }, "the wait to start again")
	}
	assert.Equal(t, 1, changes, "every write starts the wait again")
	assert.Zero(t, stopped.resets.Load(), "after stop")
	assert.Len(t, timers, 2)

	w.Close()
	assert.True(t, watched.stopped.Load())
	_, err = w.Add(func() {}, path)
	assert.ErrorIs(t, err, errClosed)
}

// With the timer of the system.
func TestAChangeIsReportedAfterTheQuietTime(t *testing.T) {
	var w Watcher
	t.Cleanup(w.Close)
	path := filepath.Join(t.TempDir(), "a")
	changes := make(chan struct{}, 100)
	_, err := w.Add(func() { changes <- struct{}{} }, path)
	require.NoError(t, err)
	await.Next(t, changes, "the first call")

	require.NoError(t, os.WriteFile(path, []byte("text"), 0o600))

	await.Next(t, changes, "the change")
}
