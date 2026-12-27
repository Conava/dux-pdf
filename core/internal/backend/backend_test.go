package backend

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/filelock"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
	"github.com/Conava/dux-pdf/core/internal/session"
	"github.com/Conava/dux-pdf/core/internal/windows"
)

// Compiling PDFium takes 2 s, so the tests share the result.
var sharedCache string

// Longer than any test runs, so that a slow machine reaches no limit.
const never = time.Hour

func TestMain(m *testing.M) {
	engine.Unhurried()
	session.Unhurried()
	windows.Patience = func(string) time.Duration { return never }
	filelock.Patience = never
	sharedCache, _ = os.MkdirTemp("", "dpdf-backend")
	// A test must never find the folders of the developer's own app.
	for _, name := range []string{"XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME"} {
		os.Setenv(name, sharedCache)
	}
	// Not every machine has an emoji font.
	fonts, _ := filepath.Abs("../typeset/testdata")
	_ = os.Symlink(fonts, filepath.Join(sharedCache, "fonts"))
	os.Setenv("XDG_DATA_DIRS", sharedCache)
	os.Unsetenv(OpenEnv)
	if err := pdftest.LinkCompiled(sharedCache, filepath.Join(sharedCache, "compiled")); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(sharedCache)
	os.Exit(code)
}

func startBackend(t *testing.T) *Backend {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", pdftest.SocketDir(t))
	t.Setenv("XDG_CACHE_HOME", sharedCache)
	for _, name := range []string{"CONFIG", "DATA", "STATE"} {
		t.Setenv("XDG_"+name+"_HOME", t.TempDir())
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	b, err := Start(context.Background(), "dpdf", "test")
	require.NoError(t, err)
	t.Cleanup(b.Close)
	return b
}

func call(t *testing.T, b *Backend, method string, params map[string]any) map[string]any {
	t.Helper()
	client, err := ipc.Dial(b.SocketPath())
	require.NoError(t, err)
	defer client.Close()

	var resp *ipc.Response[any]
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		resp, err = client.Call(ipc.Request{ID: 1, Method: method, Params: params})
	}()
	await.Next(t, answered, "the answer to "+method)
	require.NoError(t, err)
	require.Empty(t, resp.Error)
	result, ok := (*resp.Result).(map[string]any)
	require.True(t, ok)
	return result
}

func events(t *testing.T, b *Backend, topic string) <-chan map[string]any {
	t.Helper()
	out, _ := listen(t, b, topic)
	return out
}

// listen also gives heard, which returns every event that was published before it was called and is not read yet.
func listen(t *testing.T, b *Backend, topic string) (out <-chan map[string]any, heard func() []map[string]any) {
	t.Helper()
	conn, err := net.Dial("unix", b.SocketPath())
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	lines := bufio.NewScanner(conn)
	require.True(t, lines.Scan(), "capabilities line")
	_, err = conn.Write([]byte(`{"id":1,"method":"subscribe","params":{"topics":["` + topic + `"]}}` + "\n"))
	require.NoError(t, err)
	require.True(t, lines.Scan(), "subscribe response")
	read := make(chan map[string]any, 1000)
	go func() {
		for lines.Scan() {
			var event struct {
				Data   map[string]any `json:"data"`
				Result map[string]any `json:"result"`
			}
			if json.Unmarshal(lines.Bytes(), &event) == nil {
				if event.Result["pong"] == true {
					event.Data = nil
				}
				read <- event.Data
			}
		}
	}()
	return read, func() (events []map[string]any) {
		t.Helper()
		// The server writes an event before it goes on, so the answer to a ping comes after all of them.
		_, err := conn.Write([]byte(`{"id":2,"method":"ping"}` + "\n"))
		require.NoError(t, err)
		for {
			event := await.Next(t, read, "the answer to the ping")
			if event == nil {
				return events
			}
			events = append(events, event)
		}
	}
}

// goroutine says whether there is one whose stack has all of parts, and that waits for something.
func goroutine(parts ...string) bool {
	stacks := make([]byte, 4<<20)
	for one := range strings.SplitSeq(string(stacks[:runtime.Stack(stacks, true)]), "\n\n") {
		header, _, _ := strings.Cut(one, "\n")
		found := !strings.Contains(header, "[running") && !strings.Contains(header, "[runnable")
		for _, part := range parts {
			found = found && strings.Contains(one, part)
		}
		if found {
			return true
		}
	}
	return false
}

func TestAnOpenedDocumentDeliversTheTilesTheViewWants(t *testing.T) {
	b := startBackend(t)
	path := filepath.Join(t.TempDir(), "text.pdf")
	require.NoError(t, os.WriteFile(path, pdftest.Text(3), 0o600))
	tiles := events(t, b, "tiles")

	doc := call(t, b, "doc.open", map[string]any{"path": path})
	assert.Equal(t, true, doc["ok"])
	assert.Equal(t, float64(1024), doc["tilePx"])
	pages := doc["pages"].([]any)
	require.Len(t, pages, 3)
	second := pages[1].([]any)
	assert.InDelta(t, 595.276, second[1], 0.01)
	again := call(t, b, "doc.open", map[string]any{"path": path})
	assert.Equal(t, doc["docId"], again["docId"])
	assert.Equal(t, true, again["existing"])

	call(t, b, "view.set", map[string]any{
		"docId": doc["docId"], "channel": "pages", "seq": 1, "scale": 2.0,
		"pages": []any{map[string]any{"page": second[0], "rev": 1, "fit": 320, "tiles": [][]int{{0, 0}, {1, 1}}}},
	})
	got := map[string]map[string]any{}
	for len(got) < 3 {
		event := await.Next(t, tiles, "the three pictures")
		assert.Equal(t, doc["docId"], event["docId"])
		for _, image := range event["images"].([]any) {
			picture := image.(map[string]any)
			assert.FileExists(t, picture["path"].(string))
			delete(picture, "path")
			raw, _ := json.Marshal(picture)
			got[string(raw)] = picture
		}
	}
	id := second[0].(string)
	for _, want := range []string{
		`{"fit":320,"h":453,"page":"` + id + `","rev":1,"w":320}`,
		`{"c":0,"h":1024,"page":"` + id + `","r":0,"rev":1,"scale":2,"w":1024}`,
		`{"c":1,"h":660,"page":"` + id + `","r":1,"rev":1,"scale":2,"w":167}`,
	} {
		assert.Contains(t, got, want)
	}

	assert.Equal(t, true, call(t, b, "doc.close", map[string]any{"docId": doc["docId"]})["ok"])
	left, err := filepath.Glob(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "dpdf-tiles-*", "*"))
	require.NoError(t, err)
	assert.Empty(t, left)
	b.Close()
	left, err = filepath.Glob(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "dpdf-*"))
	require.NoError(t, err)
	assert.Empty(t, left, "closing leaves no tile folder and no socket")
}

func TestOpeningWhatIsNoPDFGivesACode(t *testing.T) {
	b := startBackend(t)
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, data, 0o600))
		return path
	}
	unreadable := write("unreadable.pdf", pdftest.Text(1))
	require.NoError(t, os.Chmod(unreadable, 0))
	for path, code := range map[string]string{
		filepath.Join(dir, "missing.pdf"):         "NOTFOUND",
		dir:                                       "NOTPDF",
		unreadable:                                "EACCES",
		write("text.pdf", pdftest.NotAPDF()):      "NOTPDF",
		write("cut.pdf", pdftest.CutOff()):        "DAMAGED",
		write("many.pdf", pdftest.ManyPages()):    "TOOMANY",
		write("password.pdf", pdftest.Password()): "PASSWORD",
	} {
		answer := call(t, b, "doc.open", map[string]any{"path": path})
		assert.Equal(t, false, answer["ok"], path)
		assert.Equal(t, code, answer["code"], path)
	}
	assert.Equal(t, "INVALID", call(t, b, "doc.open", nil)["code"])
	assert.Equal(t, "NODOC", call(t, b, "doc.close", map[string]any{"docId": "d9"})["code"])
	assert.Equal(t, "INVALID", call(t, b, "view.set", map[string]any{"docId": "d1", "channel": "nope"})["code"])
	assert.Equal(t, "INVALID", call(t, b, "view.set", map[string]any{"docId": 7, "channel": "pages"})["code"])
}

func TestNoPictureIsLostWhenListsArriveTogether(t *testing.T) {
	b := startBackend(t)
	path := filepath.Join(t.TempDir(), "text.pdf")
	require.NoError(t, os.WriteFile(path, pdftest.Text(1), 0o600))
	tiles := events(t, b, "tiles")
	doc := call(t, b, "doc.open", map[string]any{"path": path})
	page := doc["pages"].([]any)[0].([]any)
	conn, err := net.Dial("unix", b.SocketPath())
	require.NoError(t, err)
	defer conn.Close()
	seq := 0
	list := func(pages ...any) []byte {
		seq++
		raw, err := json.Marshal(map[string]any{"method": "view.set", "params": map[string]any{
			"docId": doc["docId"], "channel": "pages", "seq": seq, "replaces": seq - 1, "scale": 1, "pages": pages,
		}})
		require.NoError(t, err)
		return append(raw, '\n')
	}
	wanted := map[string]any{"page": page[0], "rev": page[3], "fit": 320}
	burst := list(wanted)
	// Requests are handled at the same time, so some of these pairs swap.
	for round := range 50 {
		_, err := conn.Write(burst)
		require.NoError(t, err)
		await.Next(t, tiles, fmt.Sprintf("the picture of round %d", round))
		burst = append(list(), list(wanted)...)
	}
}
