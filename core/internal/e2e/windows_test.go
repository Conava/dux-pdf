package e2e

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func twoWindows(t *testing.T) (one, two *app, path string) {
	t.Helper()
	one = startApp(t)
	root := filepath.Dir(one.runtime)
	path = filepath.Join(root, "text.pdf")
	require.NoError(t, os.WriteFile(path, pdftest.Text(1), 0o600))
	return one, startWindow(t, root), path
}

func next(t *testing.T, events <-chan map[string]any) map[string]any {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(10 * time.Second):
		t.Fatal("no event")
		return nil
	}
}

// It ends by a signal here, because nothing supervises it.
func (a *app) hasEnded() {
	a.t.Helper()
	select {
	case <-a.exited:
		a.done = true
	case <-time.After(10 * time.Second):
		a.t.Fatal("the app is still there")
	}
}

func (a *app) rotate(doc map[string]any) {
	a.t.Helper()
	page := doc["pages"].([]any)[0].([]any)[0]
	a.must("doc.setMode", map[string]any{"docId": doc["docId"], "mode": "edit"})
	a.must("doc.edit", map[string]any{"docId": doc["docId"], "baseRev": 1, "op": map[string]any{"type": "pages.rotate", "pages": []any{page}, "by": 90}})
}

func TestTheSameFileInTwoWindowsIsNeverOverwrittenWithoutAQuestion(t *testing.T) {
	one, two, path := twoWindows(t)
	first, second := one.must("doc.open", map[string]any{"path": path}), two.must("doc.open", map[string]any{"path": path})
	one.rotate(first)
	two.rotate(second)
	one.must("doc.save", map[string]any{"docId": first["docId"]})
	saved, err := os.ReadFile(path)
	require.NoError(t, err)

	assert.Equal(t, "CHANGED", two.call("doc.save", map[string]any{"docId": second["docId"]})["code"])

	now, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, saved, now)
	two.must("doc.save", map[string]any{"docId": second["docId"], "overwrite": true})
}

func TestAWindowSendsAFileToTheOneThatHasIt(t *testing.T) {
	one, two, path := twoWindows(t)
	other := filepath.Join(filepath.Dir(path), "other.pdf")
	link := filepath.Join(filepath.Dir(path), "link.pdf")
	require.NoError(t, os.WriteFile(other, pdftest.Links(), 0o600))
	require.NoError(t, os.Symlink(path, link))
	shown := one.subscribe("ui")
	doc := one.must("doc.open", map[string]any{"path": path})
	two.must("doc.open", map[string]any{"path": other})
	revealed := func(paths ...string) any {
		return two.must("ui.reveal", map[string]any{"paths": paths, "others": true})["revealed"]
	}

	assert.Equal(t, []any{link}, revealed(link, other), "its own file is not a matter of the others")
	assert.Equal(t, map[string]any{"action": "open", "paths": []any{path}, "new": false, "n": 1.0}, next(t, shown))

	one.rotate(doc)
	one.must("doc.save", map[string]any{"docId": doc["docId"]})
	assert.Equal(t, []any{path}, revealed(path), "what the window saved itself is its file")

	one.must("doc.close", map[string]any{"docId": doc["docId"]})
	assert.Empty(t, revealed(path), "a closed document")
	one.must("doc.open", map[string]any{"path": path})
	assert.Equal(t, []any{path}, revealed(path))

	rebuilt := path + ".new"
	require.NoError(t, os.WriteFile(rebuilt, pdftest.Links(), 0o600))
	require.NoError(t, os.Rename(rebuilt, path))
	assert.Empty(t, revealed(path), "a file rebuilt on disk is not the one that is open")
}

func TestQuittingAsksTheWindowAndKeepsUnsavedChanges(t *testing.T) {
	one, _, path := twoWindows(t)
	ui := one.subscribe("ui")
	answered := make(chan string, 1)
	conn, lines := one.dial()
	ask := func() {
		_, err := conn.Write([]byte(`{"id":1,"method":"ui.quit"}` + "\n"))
		require.NoError(t, err)
		go func() {
			line, _ := lines.ReadString('\n')
			answered <- line
		}()
		assert.Equal(t, map[string]any{"action": "quit"}, next(t, ui))
	}

	ask()
	one.must("ui.stay", nil)
	assert.Contains(t, <-answered, `"CANCELED"`)

	doc := one.must("doc.open", map[string]any{"path": path})
	one.rotate(doc)
	ask()
	for _, params := range []map[string]any{{"confirmed": true}, {"confirmed": true, "discard": []string{"d99"}}} {
		answer := one.call("ui.quit", params)
		assert.Equal(t, "UNSAVED", answer["code"])
		left := answer["documents"].([]any)
		require.Len(t, left, 1)
		assert.Equal(t, []any{doc["docId"], path}, []any{left[0].(map[string]any)["docId"], left[0].(map[string]any)["path"]})
	}
	assert.FileExists(t, one.socket, "it can still be reached")

	one.must("ui.quit", map[string]any{"confirmed": true, "discard": []any{doc["docId"]}})
	assert.NoFileExists(t, one.socket, "a file opened now needs another window")
	one.hasEnded()
	assert.NotContains(t, <-answered, `"ok":false`)
}
