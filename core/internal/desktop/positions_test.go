package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

func positionsFile() string {
	return filepath.Join(os.Getenv("XDG_STATE_HOME"), "dpdf", "positions.json")
}

// JSON can't hold the bytes of the second path as they are.
func TestPositionsSurviveARestart(t *testing.T) {
	sandbox(t)
	const odd = "/d/\xfc 100%.pdf"
	m := newModule(t)
	m.SetPosition("/a.pdf", Position{Page: 3, Y: 12.5, Zoom: 1.5})
	m.SetPosition(odd, Position{Page: 2, Zoom: 1})
	m.Close()

	again := newModule(t)
	got, ok := again.Position("/a.pdf")
	require.True(t, ok)
	assert.Equal(t, Position{Page: 3, Y: 12.5, Zoom: 1.5}, got)
	got, ok = again.Position(odd)
	require.True(t, ok)
	assert.Equal(t, Position{Page: 2, Zoom: 1}, got)

	again.SetPosition(odd, Position{Page: 3, Zoom: 1})
	again.Close()
	data, err := os.ReadFile(positionsFile())
	require.NoError(t, err)
	assert.Equal(t, 2, strings.Count(string(data), `"path"`), "one entry for each path: %s", data)
}

// Older versions wrote no fit, and only the three known ones are stored.
func TestAPositionSaysWhichFitItHad(t *testing.T) {
	sandbox(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(positionsFile()), 0o700))
	require.NoError(t, os.WriteFile(positionsFile(),
		[]byte(`{"entries":[{"path":"file:///old.pdf","page":1,"y":2,"zoom":1.5}]}`), 0o600))
	m := newModule(t)
	stored := map[string]Position{}
	for _, fit := range []string{"width", "page", "none", "sideways"} {
		m.SetPosition("/"+fit+".pdf", Position{Page: 1, Zoom: 2, Fit: fit})
	}
	m.Close()

	again := newModule(t)
	for _, name := range []string{"old", "width", "page", "none", "sideways"} {
		got, ok := again.Position("/" + name + ".pdf")
		require.True(t, ok, name)
		stored[name] = got
	}
	assert.Equal(t, map[string]Position{
		"old":      {Page: 1, Y: 2, Zoom: 1.5},
		"width":    {Page: 1, Zoom: 2, Fit: "width"},
		"page":     {Page: 1, Zoom: 2, Fit: "page"},
		"none":     {Page: 1, Zoom: 2, Fit: "none"},
		"sideways": {Page: 1, Zoom: 2},
	}, stored)
}

func TestPositionsKeepTheNewest500(t *testing.T) {
	sandbox(t)
	m := newModule(t)
	for i := range 501 {
		m.SetPosition(fmt.Sprintf("/%d.pdf", i), Position{Page: i, Zoom: 1})
	}
	m.SetPosition("/1.pdf", Position{Page: 1, Zoom: 1})
	m.SetPosition("/new.pdf", Position{Zoom: 1})
	m.Close()

	again := newModule(t)
	for path, want := range map[string]bool{"/0.pdf": false, "/2.pdf": false, "/1.pdf": true, "/3.pdf": true, "/500.pdf": true, "/new.pdf": true} {
		_, ok := again.Position(path)
		assert.Equal(t, want, ok, path)
	}
}

// A window that is killed never closes its module.
func TestPositionsAreWrittenLaterNotPerChange(t *testing.T) {
	sandbox(t)
	synctest.Test(t, func(t *testing.T) {
		m := newModule(t)

		m.SetPosition("/a.pdf", Position{Page: 1, Zoom: 1})
		await.Pass(writeInterval - time.Millisecond)
		assert.NoFileExists(t, positionsFile())

		await.Pass(time.Millisecond)
		assert.FileExists(t, positionsFile())
	})
}

func TestDamagedPositionsCountAsEmpty(t *testing.T) {
	sandbox(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(positionsFile()), 0o700))
	require.NoError(t, os.WriteFile(positionsFile(), []byte(`{"entries":[{"path`), 0o600))
	m := newModule(t)

	_, ok := m.Position("/a.pdf")
	assert.False(t, ok)

	m.SetPosition("/a.pdf", Position{Page: 2, Zoom: 1})
	m.Close()
	_, ok = newModule(t).Position("/a.pdf")
	assert.True(t, ok)
}

func stuckDisk(m *Module) (writing, release chan struct{}) {
	writing, release = make(chan struct{}), make(chan struct{})
	var once sync.Once
	m.positions.interval = time.Millisecond
	m.positions.write = func(file string, data []byte) error {
		once.Do(func() {
			close(writing)
			<-release
		})
		return writePrivate(file, data)
	}
	return writing, release
}

func awaitWrite(t *testing.T, writing chan struct{}) {
	t.Helper()
	await.Next(t, writing, "a write")
}

func TestASlowDiskDoesNotHoldUpPositions(t *testing.T) {
	sandbox(t)
	m := newModule(t)
	writing, release := stuckDisk(m)
	m.SetPosition("/a.pdf", Position{Page: 1, Zoom: 1})
	awaitWrite(t, writing)
	defer close(release)

	answered := make(chan struct{})
	go func() {
		m.SetPosition("/b.pdf", Position{Zoom: 1})
		m.Position("/a.pdf")
		close(answered)
	}()

	await.Next(t, answered, "answers that don't wait for the disk")
}

func TestAnOlderWriteNeverReplacesANewerOne(t *testing.T) {
	sandbox(t)
	m := newModule(t)
	writing, release := stuckDisk(m)
	m.SetPosition("/a.pdf", Position{Page: 1, Zoom: 1})
	awaitWrite(t, writing)
	closed := make(chan struct{})
	go func() {
		m.SetPosition("/a.pdf", Position{Page: 9, Zoom: 1})
		m.Close()
		close(closed)
	}()
	// Close has to wait for the write under way; give a wrong one time to overtake it.
	// Nothing shows that Close waits. A machine too slow for the pause lets a wrong Close pass, never a right one fail.
	select {
	case <-closed:
	case <-time.After(200 * time.Millisecond): //nolint:forbidigo // only lets a wrong Close overtake
	}
	close(release)
	await.Next(t, closed, "Close")

	got, ok := newModule(t).Position("/a.pdf")
	require.True(t, ok)
	assert.Equal(t, 9, got.Page)
}

func TestWindowsKeepEachOthersPositions(t *testing.T) {
	sandbox(t)
	one, two := newModule(t), newModule(t)
	// Close writes what waits, and the module goes on working.
	one.SetPosition("/a.pdf", Position{Page: 1, Zoom: 1})
	one.Close()
	two.SetPosition("/b.pdf", Position{Page: 2, Zoom: 1})
	two.Close()

	one.SetPosition("/c.pdf", Position{Page: 3, Zoom: 1})
	one.Close()
	two.Close()

	for path, page := range map[string]int{"/a.pdf": 1, "/b.pdf": 2, "/c.pdf": 3} {
		got, ok := two.Position(path)
		assert.True(t, ok, path)
		assert.Equal(t, page, got.Page, path)
	}
	two.SetPosition("/a.pdf", Position{Page: 9, Zoom: 1})
	two.Close()
	got, _ := one.Position("/a.pdf")
	assert.Equal(t, 9, got.Page, "where the other window left it")
}
