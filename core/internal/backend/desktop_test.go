package backend

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Conava/dux-pdf/core/internal/desktop"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/windows"
	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// desktopOf is the way to the two things a test can't do to its own process: end it, and hang a drive.
func desktopOf(t *testing.T, b *Backend) *desktopModule {
	t.Helper()
	for _, m := range b.modules {
		if d, ok := m.(*desktopModule); ok {
			return d
		}
	}
	t.Fatal("no desktop module")
	return nil
}

func TestUIRequestsWaitForTheWindowAndArriveInOrder(t *testing.T) {
	b := startBackend(t)
	socket := b.SocketPath()
	ok := map[string]any{"ok": true}
	assert.Equal(t, ok, call(t, b, "ui.open", map[string]any{"paths": []string{"/a.pdf", "/b.pdf"}}))
	assert.Equal(t, ok, call(t, b, "ui.open", map[string]any{"paths": []string{}, "new": true}))
	assert.Equal(t, ok, call(t, b, "ui.show", nil))

	conn, err := net.Dial("unix", socket)
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetDeadline(time.Now().Add(5*time.Second)))
	lines := bufio.NewScanner(conn)
	require.True(t, lines.Scan(), "capabilities")
	_, err = conn.Write([]byte(`{"id":1,"method":"subscribe","params":{"topics":["ui"]}}` + "\n"))
	require.NoError(t, err)
	require.True(t, lines.Scan(), "subscribe answer")
	next := func() string {
		require.True(t, lines.Scan(), "ui event")
		var event struct {
			Data json.RawMessage `json:"data"`
		}
		require.NoError(t, json.Unmarshal(lines.Bytes(), &event))
		return string(event.Data)
	}

	assert.JSONEq(t, `{"action":"open","paths":["/a.pdf","/b.pdf"],"new":false}`, next())
	assert.JSONEq(t, `{"action":"open","paths":[],"new":true}`, next())
	assert.JSONEq(t, `{"action":"show"}`, next())

	call(t, b, "ui.show", nil)
	assert.JSONEq(t, `{"action":"show"}`, next(), "nothing is delivered twice")
}

func TestDesktopRequestErrorsCarryTheContractCodes(t *testing.T) {
	b := startBackend(t)
	cases := []struct {
		name, method string
		params       map[string]any
		code         string
	}{
		{"nothing to open", "ui.open", map[string]any{"paths": []string{}}, "INVALID"},
		{"no portal", "dialog.open", map[string]any{"title": "Open", "kind": "pdf"}, "NOPORTAL"},
		{"no portal to save with", "dialog.save", map[string]any{"title": "Save", "name": "a.pdf"}, "NOPORTAL"},
		{"unknown dialog kind", "dialog.open", map[string]any{"kind": "movie"}, "INVALID"},
		{"relative path", "recent.remove", map[string]any{"path": "a.pdf"}, "INVALID"},
		{"page of no open document", "position.set", map[string]any{"docId": "d1", "page": "p1", "y": 0, "zoom": 1}, "NOTFOUND"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			answer := call(t, b, tc.method, tc.params)
			assert.Equal(t, false, answer["ok"])
			assert.Equal(t, tc.code, answer["code"])
		})
	}
}

func TestRecentListAndRemoveOverTheSocket(t *testing.T) {
	b := startBackend(t)
	file := filepath.Join(t.TempDir(), "a.pdf")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	desktop.New(ipc.NewEventBus()).RecentAdd(file)

	items := call(t, b, "recent.list", nil)["items"].([]any)
	require.Len(t, items, 1)
	item := items[0].(map[string]any)
	assert.Equal(t, file, item["path"])
	assert.Equal(t, "a.pdf", item["title"])
	assert.Equal(t, filepath.Dir(file), item["folder"])
	assert.Equal(t, true, item["exists"])
	_, err := time.Parse(time.RFC3339Nano, item["used"].(string))
	assert.NoError(t, err)

	assert.Equal(t, true, call(t, b, "recent.remove", map[string]any{"path": file})["ok"])
	assert.Empty(t, call(t, b, "recent.list", nil)["items"])
}

func storedPosition(path string) (desktop.Position, bool) {
	return desktop.New(ipc.NewEventBus()).Position(path)
}

func TestPositionSetWithoutAnIdIsStoredSilently(t *testing.T) {
	b := startBackend(t)
	path := writeFixture(t, "long.pdf", pdftest.Text(5))
	opened := call(t, b, "doc.open", map[string]any{"path": path})
	conn, err := net.Dial("unix", b.SocketPath())
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetDeadline(time.Now().Add(30*time.Second)))
	lines := bufio.NewScanner(conn)
	require.True(t, lines.Scan(), "capabilities")

	raw, err := json.Marshal(map[string]any{"method": "position.set", "params": map[string]any{
		"docId": opened["docId"], "page": pageID(opened, 4), "y": 12, "zoom": 1.25,
	}})
	require.NoError(t, err)
	_, err = conn.Write(append(raw, '\n'))
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		at, ok := storedPosition(path)
		return ok && at == desktop.Position{Page: 4, Y: 12, Zoom: 1.25}
	}, 10*time.Second, 50*time.Millisecond)
	_, err = conn.Write([]byte(`{"id":7,"method":"ping"}` + "\n"))
	require.NoError(t, err)
	require.True(t, lines.Scan())
	assert.Contains(t, lines.Text(), `"id":7`, "position.set got no answer of its own")
}

func TestQuitSavesWhatIsWaitingFirst(t *testing.T) {
	b := startBackend(t)
	path := writeFixture(t, "long.pdf", pdftest.Text(5))
	opened := call(t, b, "doc.open", map[string]any{"path": path})
	saved := make(chan bool, 1)
	desktopOf(t, b).terminate = func() {
		_, ok := storedPosition(path)
		saved <- ok
	}
	at := map[string]any{"docId": opened["docId"], "page": pageID(opened, 1), "y": 1.0, "zoom": 1.0}
	require.Equal(t, true, call(t, b, "position.set", at)["ok"])

	assert.Equal(t, true, call(t, b, "ui.quit", map[string]any{"confirmed": true})["ok"])

	select {
	case written := <-saved:
		assert.True(t, written)
	case <-time.After(5 * time.Second):
		t.Fatal("not terminated")
	}
}

func TestAWindowStartsWithTheFilesItWasStartedFor(t *testing.T) {
	t.Setenv(OpenEnv, `{"paths":["/a.pdf"]}`)
	b := startBackend(t)
	assert.Empty(t, os.Getenv(OpenEnv), "the next window would open them too")

	select {
	case event := <-events(t, b, "ui"):
		assert.Equal(t, map[string]any{"action": "open", "paths": []any{"/a.pdf"}, "new": false}, event)
	case <-time.After(5 * time.Second):
		t.Fatal("no request")
	}
}

func TestEveryMethodIsDescribedAndNoOtherServed(t *testing.T) {
	b := startBackend(t)
	served := []string{"ping", "subscribe", "unsubscribe"}
	for _, name := range reflect.ValueOf(b.routes()).Elem().FieldByName("exact").MapKeys() {
		served = append(served, name.String())
	}
	assert.ElementsMatch(t, served, Methods.Names())
	assert.Len(t, call(t, b, "describe", nil)["methods"], len(served))
	assert.Equal(t, map[string]any{"version": "test", "apiVersion": float64(APIVersion)}, call(t, b, "version", nil))

	client, err := ipc.Dial(b.SocketPath())
	require.NoError(t, err)
	defer client.Close()
	resp, err := client.Call(ipc.Request{ID: 1, Method: "nope"})
	require.NoError(t, err)
	assert.Contains(t, resp.Error, "unknown method")
}

func TestADriveThatHangsDoesNotHideWhatIsOpen(t *testing.T) {
	b := startBackend(t)
	hangs := make(chan struct{})
	t.Cleanup(func() { close(hangs) })
	desktopOf(t, b).file = func(path string) string {
		if path == "/drive/a.pdf" {
			<-hangs
		}
		return path
	}
	began := time.Now()

	answer := call(t, b, "ui.reveal", map[string]any{"paths": []string{"/drive/a.pdf", "/b.pdf"}})

	assert.Equal(t, []any{"/b.pdf"}, answer["revealed"])
	assert.Less(t, time.Since(began), windows.AnswerLimit)
}
