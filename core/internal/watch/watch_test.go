package watch

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeveralWritesInARowAreOneChange(t *testing.T) {
	before := Quiet
	Quiet = time.Second // longer than a busy machine pauses between two writes
	t.Cleanup(func() { Quiet = before })
	var w Watcher
	t.Cleanup(w.Close)
	path, other := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	changes, others := make(chan time.Time, 10), make(chan time.Time, 10)
	_, err := w.Add(func() { changes <- time.Now() }, path, path)
	require.NoError(t, err)
	stop, err := w.Add(func() { others <- time.Now() }, other)
	require.NoError(t, err)
	<-changes
	<-others
	stop()

	var last time.Time
	for range 10 {
		time.Sleep(Quiet / 5)
		last = time.Now()
		require.NoError(t, os.WriteFile(path, []byte("text"), 0o600))
		require.NoError(t, os.WriteFile(other, []byte("text"), 0o600))
	}
	assert.GreaterOrEqual(t, (<-changes).Sub(last), Quiet)
	time.Sleep(Quiet * 3 / 2)
	assert.Empty(t, changes)
	assert.Empty(t, others, "after stop")

	w.Close()
	_, err = w.Add(func() {}, path)
	assert.ErrorIs(t, err, errClosed)
}
