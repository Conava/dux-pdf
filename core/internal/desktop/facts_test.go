package desktop

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAFileThatDoesNotAnswerHoldsUpNoList(t *testing.T) {
	sandbox(t)
	dir := t.TempDir()
	dead, good := filepath.Join(dir, "dead.pdf"), filepath.Join(dir, "good.pdf")
	require.NoError(t, os.WriteFile(good, []byte("%PDF-"), 0o600))
	m := newModule(t)
	m.RecentAdd(good)
	m.RecentAdd(dead)
	info, err := os.Stat(good)
	require.NoError(t, err)
	m.SetFacts(good, info, Facts{Pages: 3, Shape: 0.5})

	answers := make(chan struct{})
	t.Cleanup(func() { close(answers) })
	m.Stat = func(path string) (os.FileInfo, error) {
		if path == dead {
			<-answers
		}
		return os.Stat(path)
	}
	// The first list is late once only the dead one is left. The second one is never late, so it would not return if
	// it asked the dead one again.
	list := 0
	m.Late = func() func(int) <-chan time.Time {
		list++
		late := make(chan time.Time)
		close(late)
		first := list == 1
		return func(left int) <-chan time.Time {
			if first && left == 1 {
				return late
			}
			return nil
		}
	}

	for range 2 {
		items, err := m.Recent()

		require.NoError(t, err)
		require.Len(t, items, 2)
		assert.Equal(t, dead, items[0].Path)
		assert.True(t, items[0].Exists, "nothing says it is gone")
		assert.Zero(t, items[0].Pages)
		assert.Equal(t, good, items[1].Path)
		assert.Equal(t, 3, items[1].Pages)
	}
}

func TestFactsAndPositionKeepEachOtherOnDisk(t *testing.T) {
	sandbox(t)
	path := filepath.Join(t.TempDir(), "a.pdf")
	require.NoError(t, os.WriteFile(path, []byte("%PDF-"), 0o600))
	info, err := os.Stat(path)
	require.NoError(t, err)
	m := newModule(t)
	m.SetPosition(path, Position{Page: 2, Zoom: 1})
	m.Close()

	again := newModule(t)
	again.SetFacts(path, info, Facts{Pages: 9})
	again.Close()
	third := newModule(t)
	at, ok := third.Position(path)
	require.True(t, ok, "recording facts keeps the position")
	assert.Equal(t, 2, at.Page)
	third.SetPosition(path, Position{Page: 4, Zoom: 1})
	third.Close()

	last := newModule(t)
	last.Late = func() func(int) <-chan time.Time {
		return func(int) <-chan time.Time { return nil }
	}
	at, ok = last.Position(path)
	require.True(t, ok)
	assert.Equal(t, 4, at.Page)
	last.RecentAdd(path)
	items, err := last.Recent()
	require.NoError(t, err)
	assert.Equal(t, 9, items[0].Pages)
	assert.Equal(t, 5, items[0].Page)
}
