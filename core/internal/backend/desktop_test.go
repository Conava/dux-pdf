package backend

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Conava/dux-pdf/core/internal/desktop"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
	"github.com/Conava/dux-pdf/core/internal/windows"
	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Only a socket that never answers takes this long.
const socketLimit = 5 * time.Minute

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
	require.NoError(t, conn.SetDeadline(time.Now().Add(socketLimit)))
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

	assert.JSONEq(t, `{"action":"open","paths":["/a.pdf","/b.pdf"],"new":false,"n":1}`, next())
	assert.JSONEq(t, `{"action":"open","paths":[],"new":true,"n":2}`, next())
	assert.JSONEq(t, `{"action":"show","n":3}`, next())

	call(t, b, "ui.show", nil)
	assert.JSONEq(t, `{"action":"show","n":4}`, next(), "nothing is delivered twice")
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
	require.NoError(t, conn.SetDeadline(time.Now().Add(socketLimit)))
	lines := bufio.NewScanner(conn)
	require.True(t, lines.Scan(), "capabilities")

	raw, err := json.Marshal(map[string]any{"method": "position.set", "params": map[string]any{
		"docId": opened["docId"], "page": pageID(opened, 4), "y": 12, "zoom": 1.25,
	}})
	require.NoError(t, err)
	_, err = conn.Write(append(raw, '\n'))
	require.NoError(t, err)

	await.Until(t, func() bool {
		at, ok := storedPosition(path)
		return ok && at == desktop.Position{Page: 4, Y: 12, Zoom: 1.25}
	}, "the position on disk")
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

	assert.True(t, await.Next(t, saved, "the end of the app"))
}

func TestAWindowStartsWithTheFilesItWasStartedFor(t *testing.T) {
	t.Setenv(OpenEnv, `{"paths":["/a.pdf"]}`)
	b := startBackend(t)
	assert.Empty(t, os.Getenv(OpenEnv), "the next window would open them too")

	assert.Equal(t, map[string]any{"action": "open", "paths": []any{"/a.pdf"}, "new": false, "n": float64(1)},
		await.Next(t, events(t, b, "ui"), "the request"))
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

// On the virtual clock, so the file that answers is in time on every machine.
func TestADriveThatHangsDoesNotHideWhatIsOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hangs := make(chan struct{})
		defer close(hangs)
		usual := windows.Patience
		windows.Patience = func(string) time.Duration { return windows.AnswerLimit }
		defer func() { windows.Patience = usual }()
		m := &desktopModule{socket: func() string { return "" }, file: func(path string) string {
			if path == "/drive/a.pdf" {
				<-hangs
			}
			return path
		}}
		began := time.Now()

		open := m.openFiles([]string{"/drive/a.pdf", "/b.pdf"})

		assert.Equal(t, map[string]string{"/b.pdf": "/b.pdf"}, open)
		assert.Less(t, time.Since(began), windows.AnswerLimit, "the caller has not given up yet") //nolint:forbidigo // the virtual clock of synctest
	})
}

type lookAlike struct {
	path, text string // text is the path on the socket
	pages      int
}

// Two of the names look the same to the user, and one reads like the end of an address.
func lookAlikes(t *testing.T) (dir string, files []lookAlike) {
	t.Helper()
	dir = t.TempDir()
	files = []lookAlike{
		{dir + "/caf\xe9.pdf", "file://" + dir + "/caf%E9.pdf", 1},
		{dir + "/caf\ufffd.pdf", dir + "/caf\ufffd.pdf", 2},
		{dir + "/caf%E9.pdf", dir + "/caf%E9.pdf", 3},
	}
	for _, f := range files {
		require.NoError(t, os.WriteFile(f.path, pdftest.Text(f.pages), 0o600))
	}
	return dir, files
}

// withTitle opens a file and changes it without saving.
func withTitle(t *testing.T, b *Backend, path, title string) map[string]any {
	t.Helper()
	d := ok(t, b, "doc.open", map[string]any{"path": path})
	ok(t, b, "doc.setMode", map[string]any{"docId": d["docId"], "mode": "edit"})
	edit := map[string]any{"docId": d["docId"], "baseRev": d["rev"], "op": map[string]any{"type": "meta.set", "title": title}}
	d["rev"] = ok(t, b, "doc.edit", edit)["rev"]
	return d
}

func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	files := map[string]string{}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		require.NoError(t, err)
		files[entry.Name()] = string(data)
	}
	return files
}

func TestFilesWithLookAlikeNamesAreToldApart(t *testing.T) {
	t.Setenv(OpenEnv, `{"paths":["file:///d/a%20b.pdf"]}`)
	// The files are looked up in time, however slow the machine is.
	b := startBackend(t)
	shown := events(t, b, "ui")
	opening := func(n float64, paths ...any) map[string]any {
		return map[string]any{"action": "open", "paths": paths, "new": false, "n": n}
	}
	assert.Equal(t, opening(1, "/d/a b.pdf"), next(t, shown))
	ok(t, b, "ui.open", map[string]any{"paths": []string{"file:///d/a%20b.pdf", "file:///d/caf%E9.pdf", "/d/caf%E9.pdf"}})
	assert.Equal(t, opening(2, "/d/a b.pdf", "file:///d/caf%E9.pdf", "/d/caf%E9.pdf"), next(t, shown))

	dir, files := lookAlikes(t)
	for _, f := range files {
		assert.EqualValues(t, f.pages, ok(t, b, "source.inspect", map[string]any{"path": f.text})["pages"], f.text)
		opened := ok(t, b, "doc.open", map[string]any{"path": f.text})
		assert.Equal(t, f.text, opened["path"])
		assert.Len(t, opened["pages"], f.pages, f.text)
		if f == files[1] {
			ok(t, b, "doc.close", map[string]any{"docId": opened["docId"]})
		}
	}

	asked := []string{files[0].text, files[1].text, "file://localhost" + dir + "/caf%25E9.pdf", "file://" + dir + "/caf%E8.pdf"}
	revealed := []any{asked[0], asked[2]}
	assert.Equal(t, revealed, ok(t, b, "ui.reveal", map[string]any{"paths": asked})["revealed"], "spelled as they were asked for")
	assert.Equal(t, opening(3, files[0].text, files[2].text), next(t, shown))
	require.NoError(t, os.Symlink(b.SocketPath(), filepath.Join(filepath.Dir(b.SocketPath()), "dpdf-1.sock")))
	others := ok(t, b, "ui.reveal", map[string]any{"paths": asked, "others": true})
	assert.Equal(t, revealed, others["revealed"], "by what looks like another window")

	recent := func() []any {
		var paths []any
		for _, item := range ok(t, b, "recent.list", nil)["items"].([]any) {
			paths = append(paths, item.(map[string]any)["path"])
		}
		return paths
	}
	await.Until(t, func() bool { return len(recent()) == 3 }, "the three recent files")
	assert.ElementsMatch(t, []any{files[0].text, files[1].text, files[2].text}, recent())
	ok(t, b, "recent.remove", map[string]any{"path": files[0].text})
	assert.ElementsMatch(t, []any{files[1].text, files[2].text}, recent())
}

func TestAnAddressThatNamesNoFileIsRefusedAndNothingChanges(t *testing.T) {
	b := startBackend(t)
	dir := t.TempDir()
	// What is left of the address when the # cuts it off.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a"), pdftest.Text(1), 0o600))
	good := filepath.Join(dir, "good.pdf")
	require.NoError(t, os.WriteFile(good, pdftest.Text(1), 0o600))
	shown := events(t, b, "ui")
	d := withTitle(t, b, good, "New")
	locked := openFixture(t, b, pdftest.Locked())["docId"]
	before := contents(t, dir)

	for _, bad := range []string{"file://" + dir + "/a#b.pdf", "file://" + dir + "/" + strings.Repeat("a", 100_000) + "#.pdf"} {
		list := []string{good, bad}
		for _, request := range []struct {
			method string
			params map[string]any
		}{
			{"doc.open", map[string]any{"path": bad}},
			{"doc.save", map[string]any{"docId": d["docId"], "path": bad}},
			{"doc.unlock", map[string]any{"docId": locked, "as": "copy", "path": bad}},
			{"doc.edit", map[string]any{"docId": d["docId"], "baseRev": d["rev"], "op": map[string]any{
				"type": "pages.insert", "after": nil, "from": map[string]any{"kind": "file", "path": bad},
			}}},
			{"source.inspect", map[string]any{"path": bad}},
			{"recent.remove", map[string]any{"path": bad}},
			{"dialog.save", map[string]any{"folder": bad}},
			{"ui.open", map[string]any{"paths": list}},
			{"ui.reveal", map[string]any{"paths": list}},
			{"ui.reveal", map[string]any{"paths": list, "others": true}},
		} {
			answer := call(t, b, request.method, request.params)
			assert.Equal(t, "INVALID", answer["code"], request.method)
			message, _ := answer["message"].(string)
			assert.Contains(t, message, "not the address of a local file", request.method)
			assert.Less(t, len(message), 300, request.method)
		}
	}

	assert.Equal(t, before, contents(t, dir))
	ok(t, b, "ui.show", nil)
	assert.Equal(t, map[string]any{"action": "show", "n": float64(1)}, next(t, shown), "the window was asked for nothing before")
	assert.Equal(t, good, ok(t, b, "doc.save", map[string]any{"docId": d["docId"]})["path"])
}

// chooser stands in for the desktop's file dialog and always answers with the same file.
type chooser struct {
	conn    *dbus.Conn
	chosen  string
	folders chan any
}

func (c *chooser) OpenFile(sender dbus.Sender, _, _ string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	handle := dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/portal/desktop/request/%s/%s",
		strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_"), options["handle_token"].Value()))
	err := c.conn.Emit(handle, "org.freedesktop.portal.Request.Response", uint32(0),
		map[string]dbus.Variant{"uris": dbus.MakeVariant([]string{c.chosen})})
	if err != nil {
		return "", dbus.MakeFailedError(err)
	}
	return handle, nil
}

func (c *chooser) SaveFile(sender dbus.Sender, parent, title string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	c.folders <- options["current_folder"].Value()
	return c.OpenFile(sender, parent, title, options)
}

func startChooser(t *testing.T, chosen string) *chooser {
	t.Helper()
	dir := pdftest.SocketDir(t)
	config := filepath.Join(dir, "bus.conf")
	// Without a service directory the bus can't start the real dialog.
	require.NoError(t, os.WriteFile(config, fmt.Appendf(nil, `<busconfig><type>session</type><listen>unix:dir=%s</listen>
		<policy context="default"><allow send_destination="*"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`, dir), 0o600))
	bus := exec.Command(pdftest.Program(t, "dbus-daemon"), "--config-file="+config, "--nofork", "--print-address=1")
	bus.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	out, err := bus.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, bus.Start())
	t.Cleanup(func() {
		_ = bus.Process.Kill()
		_ = bus.Wait()
	})
	address, err := bufio.NewReader(out).ReadString('\n')
	require.NoError(t, err)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
	conn, err := dbus.ConnectSessionBus()
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	c := &chooser{conn: conn, chosen: chosen, folders: make(chan any, 1)}
	require.NoError(t, conn.Export(c, "/org/freedesktop/portal/desktop", "org.freedesktop.portal.FileChooser"))
	_, err = conn.RequestName("org.freedesktop.portal.Desktop", dbus.NameFlagDoNotQueue)
	require.NoError(t, err)
	return c
}

func TestDialogsTakeAndGiveFilesWithUnreadableNames(t *testing.T) {
	b := startBackend(t)
	c := startChooser(t, "file:///b%FF/caf%E9.pdf")

	assert.Equal(t, []any{"file:///b%FF/caf%E9.pdf"}, ok(t, b, "dialog.open", nil)["paths"])
	for text, folder := range map[string]string{"file:///b%FF": "/b\xff", "/b%FF": "/b%FF"} {
		assert.Equal(t, "file:///b%FF/caf%E9.pdf", ok(t, b, "dialog.save", map[string]any{"folder": text})["path"])
		assert.Equal(t, append([]byte(folder), 0), <-c.folders)
	}
}

// uiEvents is a window: it subscribes and returns the ui events as they come.
func uiEvents(t *testing.T, b *Backend) func() map[string]any {
	t.Helper()
	ch := events(t, b, "ui")
	return func() map[string]any {
		t.Helper()
		return await.Next(t, ch, "a ui event")
	}
}

func TestAQuitIsRefusedWhenTheWindowHasNotSeenTheLastRequest(t *testing.T) {
	b := startBackend(t)
	ended := make(chan struct{}, 1)
	desktopOf(t, b).terminate = func() { ended <- struct{}{} }
	next := uiEvents(t, b)
	call(t, b, "ui.show", nil)
	first := next()["n"].(float64)

	waiting := make(chan map[string]any, 1)
	go func() { waiting <- call(t, b, "ui.quit", nil) }()
	assert.Equal(t, "quit", next()["action"])
	call(t, b, "ui.open", map[string]any{"paths": []string{"/a.pdf"}})

	refused := call(t, b, "ui.quit", map[string]any{"confirmed": true, "seen": first})
	assert.Equal(t, "OPENED", refused["code"])
	opened := next()
	assert.Equal(t, "open", opened["action"])
	assert.Equal(t, opened["n"], refused["n"])
	assert.Greater(t, opened["n"].(float64), first)
	answer := await.Next(t, waiting, "the answer to the quit that waits")
	assert.Equal(t, "CANCELED", answer["code"], "whoever waits for the quit hears that it won't come")
	assert.Empty(t, ended)
	require.FileExists(t, b.SocketPath())

	assert.Equal(t, true, call(t, b, "ui.quit", map[string]any{"confirmed": true, "seen": opened["n"]})["ok"])
	await.Next(t, ended, "the end of the app")
}

func TestAWindowThatAgreedToQuitTakesNothingMore(t *testing.T) {
	b := startBackend(t)
	desktopOf(t, b).terminate = func() {}
	// connected before the quit, as a launch that found the socket just in time
	client, err := ipc.Dial(b.SocketPath())
	require.NoError(t, err)
	defer client.Close()
	require.Equal(t, true, call(t, b, "ui.quit", map[string]any{"confirmed": true, "seen": 0})["ok"])

	for i, method := range []string{"ui.show", "ui.open", "ui.reveal"} {
		resp, err := client.Call(ipc.Request{ID: i + 1, Method: method, Params: map[string]any{"paths": []string{"/a.pdf"}}})
		require.NoError(t, err)
		assert.Equal(t, false, (*resp.Result).(map[string]any)["ok"], method)
	}
}
