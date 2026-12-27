package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/backend"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/filelock"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
	"github.com/Conava/dux-pdf/core/internal/session"
	"github.com/Conava/dux-pdf/core/internal/settings"
	"github.com/Conava/dux-pdf/core/internal/windows"
)

const windowEnv = "DPDF_TEST_WINDOW"

// Every desk has folders of its own, and all share what is compiled.
var compiled string

// The sockets of the windows that hang, each with how often the app gave one of them up.
var hung sync.Map

// However slow the machine is, only a window that was hung is given up, and it at once.
func unhurried() {
	engine.Unhurried()
	session.Unhurried()
	windows.Patience = func(socket string) time.Duration {
		if given, ok := hung.Load(socket); ok {
			given.(*atomic.Int32).Add(1)
			return 0
		}
		return never
	}
	startLimit, endLimit, launchPatience, filelock.Patience = never, never, never, never
}

// Longer than any test runs.
const never = time.Hour

// Nothing in here may reach the app the developer has open.
func TestMain(m *testing.M) {
	unhurried()
	if os.Getenv(windowEnv) != "" {
		os.Exit(serve())
	}
	os.Exit(inPrivate(m.Run))
}

func inPrivate(run func() int) int {
	// a socket's path has to be short
	root, err := os.MkdirTemp("/tmp", "dpc")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(root)
	compiled = filepath.Join(root, "compiled")
	setFolders(os.Setenv, root)
	return run()
}

func setFolders(set func(name, value string) error, root string) {
	for _, name := range []string{"XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "HOME"} {
		_ = set(name, root)
	}
	// What the running app hands on to the processes it starts, and what leads to its window.
	for _, name := range []string{envPrefix + "_SOCKET", backend.OpenEnv, envPrefix + "_SHELL_DIR", envPrefix + "_LOG_FILE", "WAYLAND_DISPLAY", "DISPLAY"} {
		_ = set(name, "")
	}
	_ = set("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
}

func serve() int {
	b, err := backend.Start(context.Background(), appID, "test")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	b.Close()
	return 0
}

type desk struct {
	t       *testing.T
	started atomic.Int32
}

func newDesk(t *testing.T, openIn string) *desk {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "dpc")
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(root) })
	setFolders(func(name, value string) error { t.Setenv(name, value); return nil }, root)
	require.NoError(t, pdftest.LinkCompiled(root, compiled))
	require.NoError(t, settings.New().Set(map[string]any{"openIn": openIn}))
	d := &desk{t: t}
	usual := start
	start = d.start
	t.Cleanup(func() { start = usual })
	t.Setenv(backend.OpenEnv, "")
	return d
}

func (d *desk) start() error {
	d.started.Add(1)
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(self)
	cmd.Env = append(os.Environ(), windowEnv+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	ended := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(ended)
	}()
	d.t.Cleanup(func() {
		stdin.Close()
		<-ended
	})
	return nil
}

// open is what `dpdf PATH...` does, also from several goroutines at once, which run can't.
func (d *desk) open(paths ...string) {
	d.t.Helper()
	assert.NoError(d.t, rootCmd.RunE(rootCmd, paths))
}

// call is a request that the window has to grant.
func (d *desk) call(socket, method string, params map[string]any) {
	d.t.Helper()
	answer, err := windows.Call(socket, method, params)
	require.NoError(d.t, err)
	require.Empty(d.t, answer.Error)
	require.Equal(d.t, true, (*answer.Result).(map[string]any)["ok"], method)
}

// A socket's file is there a moment before anybody listens. The app counts such a window as not started yet.
func listens(socket string) bool {
	conn, err := net.Dial("unix", socket)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func (d *desk) window(count int) string {
	d.t.Helper()
	await.Until(d.t, func() bool {
		sockets := windows.Sockets()
		return len(sockets) == count && !slices.ContainsFunc(sockets, func(socket string) bool { return !listens(socket) })
	}, fmt.Sprintf("%d windows", count))
	return windows.Sockets()[0]
}

func (d *desk) hang(socket string) {
	d.t.Helper()
	var pid int
	_, err := fmt.Sscanf(filepath.Base(socket), appID+"-%d.sock", &pid)
	require.NoError(d.t, err)
	require.NoError(d.t, syscall.Kill(pid, syscall.SIGSTOP))
	d.t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGCONT) })
	// Until every thread has stopped, the window may still answer.
	require.NoError(d.t, unix.Waitid(unix.P_PID, pid, nil, unix.WSTOPPED|unix.WNOWAIT, nil))
	hung.Store(socket, new(atomic.Int32))
}

func (d *desk) ui(socket string, act func(conn net.Conn, request map[string]any)) {
	d.t.Helper()
	conn, err := net.Dial("unix", socket)
	require.NoError(d.t, err)
	d.t.Cleanup(func() { conn.Close() })
	_, err = fmt.Fprintln(conn, `{"id":1,"method":"subscribe","params":{"topics":["ui"]}}`)
	require.NoError(d.t, err)
	lines := bufio.NewScanner(conn)
	subscribed := make(chan bool, 1)
	go func() {
		capabilities := lines.Scan()
		subscribed <- capabilities && lines.Scan() // then the answer
		for lines.Scan() {
			var event struct{ Data map[string]any }
			if json.Unmarshal(lines.Bytes(), &event) == nil && event.Data != nil {
				act(conn, event.Data)
			}
		}
	}()
	require.True(d.t, await.Next(d.t, subscribed, "the window to take the subscription"))
}

func (d *desk) files(socket string, count int) string {
	d.t.Helper()
	asked := make(chan string, 100)
	d.ui(socket, func(_ net.Conn, request map[string]any) {
		paths, _ := request["paths"].([]any)
		for _, path := range paths {
			asked <- path.(string)
		}
	})
	var got []string
	for range count {
		got = append(got, await.Next(d.t, asked, fmt.Sprintf("another file after %v", got)))
	}
	slices.Sort(got)
	return strings.Join(got, " ")
}

// run is one call of the command line, with what it prints.
func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	out, err := os.CreateTemp(t.TempDir(), "stdout")
	require.NoError(t, err)
	defer out.Close()
	usual := os.Stdout
	os.Stdout = out
	defer func() {
		os.Stdout = usual
		resetFlags(rootCmd)
	}()
	// cobra reads os.Args in place of a nil list
	rootCmd.SetArgs(append([]string{}, args...))
	err = rootCmd.Execute()
	printed, readErr := os.ReadFile(out.Name())
	require.NoError(t, readErr)
	return string(printed), err
}

// cobra keeps the flags of one call for the next.
func resetFlags(cmd *cobra.Command) {
	for _, flags := range []*pflag.FlagSet{cmd.Flags(), cmd.PersistentFlags()} {
		flags.Visit(func(flag *pflag.Flag) {
			_ = flag.Value.Set(flag.DefValue)
			flag.Changed = false
		})
	}
	for _, sub := range cmd.Commands() {
		resetFlags(sub)
	}
}

func (d *desk) requests(socket string) func() map[string]any {
	d.t.Helper()
	asked := make(chan map[string]any, 100)
	d.ui(socket, func(_ net.Conn, request map[string]any) { asked <- request })
	return func() map[string]any {
		d.t.Helper()
		return await.Next(d.t, asked, "a request to the window")
	}
}

func TestTheCommandReachesTheWindow(t *testing.T) {
	d := newDesk(t, settings.Tab)
	_, err := run(t, "ipc", "ping")
	require.ErrorContains(t, err, "not running")
	version, err := run(t, "version")
	require.NoError(t, err)
	assert.Contains(t, version, "dpdf dev (commit unknown")

	_, err = run(t)
	require.NoError(t, err)
	socket := d.window(1)
	asked := d.requests(socket)
	assert.Equal(t, map[string]any{"action": "show", "n": float64(1)}, asked(), "without a file the window comes forward")

	_, err = run(t, "--new")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"action": "open", "paths": []any{}, "new": true, "n": float64(2)}, asked())

	printed, err := run(t, "ipc", "ui.open", "paths=/a.pdf")
	require.NoError(t, err)
	assert.JSONEq(t, `{"ok":true}`, printed)
	assert.Equal(t, map[string]any{"action": "open", "paths": []any{"/a.pdf"}, "new": false, "n": float64(3)}, asked())
	_, err = run(t, "ipc", "nope")
	assert.ErrorContains(t, err, "unknown method")

	t.Setenv(envPrefix+"_SOCKET", "/nonexistent.sock")
	_, err = run(t, "ipc", "ping")
	assert.Error(t, err, "the socket named in the environment counts")
	assert.EqualValues(t, 1, d.started.Load())
}

func TestTheCommandSendsNoPathThatNamesAnotherFile(t *testing.T) {
	d := newDesk(t, settings.Tab)
	require.NoError(t, d.start())
	asked := d.requests(d.window(1))

	for _, tc := range []struct{ name, arg string }{
		{"op", "op={\"path\":\"/d/caf\xe9.pdf\"}"},
		{"paths", "paths=[\"/d/caf\xe9.pdf\"]"},
		{"path", "path=caf\xe9.pdf"},
		{"folder", "folder=file:///d/caf\xe9"},
		{"query", "query=/caf\xe9"},
		{"\x1b[31m", "\x1b[31m=/caf\xe9"},
		{"path", `path="/d/caf\udce9.pdf"`},
		{"op", `op={"pages":[{"path":"/d/caf\udce9.pdf"}]}`},
		{"paths", `paths=["/d/a.pdf", "/d/caf\ud83d.pdf"]`},
	} {
		_, err := run(t, "ipc", "ui.open", "paths=/refused.pdf", tc.arg)
		assert.ErrorContains(t, err, fmt.Sprintf("%q isn't valid UTF-8", tc.name))
		assert.ErrorContains(t, err, "file://")
	}
	_, err := run(t, "ipc", "ui.open", "paths=/d/caf\xe9.pdf", "paths=file:///d/caf%E8.pdf", "paths=/d/caf%E9.pdf", "paths=/d/caf\uFFFD.pdf",
		`paths=["/d/\ud83d\ude00.pdf", "/d/caf\\udce9.pdf"]`, `paths=/d/caf\udce9.pdf`, `op={"a":1,"a":2}`, "path=/d/caf\xe9.pdf", "folder=/d/caf\xe9")
	require.NoError(t, err)

	assert.Equal(t, []any{"file:///d/caf%E9.pdf", "file:///d/caf%E8.pdf", "/d/caf%E9.pdf", "/d/caf\uFFFD.pdf",
		"/d/\U0001F600.pdf", `/d/caf\udce9.pdf`, `/d/caf\udce9.pdf`}, asked()["paths"],
		"the first request that arrives, so nothing refused was sent")
}

func TestFilesGoToTabsOfTheWindowUsedLast(t *testing.T) {
	d := newDesk(t, settings.Tab)
	d.open("/a.pdf")
	first := d.window(1)
	require.NoError(t, d.start())
	require.NotEqual(t, first, d.window(2), "a new window is used last")
	d.call(first, "ui.focused", nil)

	d.open("/b.pdf", "/c.pdf")

	assert.Equal(t, "/a.pdf /b.pdf /c.pdf", d.files(first, 3))
	assert.EqualValues(t, 2, d.started.Load())
}

func TestEachFileGetsAWindow(t *testing.T) {
	d := newDesk(t, settings.Window)
	_, err := run(t, "--new", "/a.pdf", "/b.pdf", "/caf\xe9.pdf")
	require.NoError(t, err)
	d.window(4)
	var all []string
	for _, socket := range windows.Sockets() {
		request := d.requests(socket)()
		all = append(all, fmt.Sprint(request["paths"], request["new"]))
	}
	assert.ElementsMatch(t, []string{"[/a.pdf] false", "[/b.pdf] false", "[file:///caf%E9.pdf] false", "[] true"}, all)
}

func TestLaunchesAtTheSameMomentShareAWindow(t *testing.T) {
	d := newDesk(t, settings.Tab)
	var all sync.WaitGroup
	for i := range 4 {
		all.Go(func() { d.open(fmt.Sprintf("/%d.pdf", i)) })
	}
	all.Go(func() { d.open() })
	all.Wait()
	assert.Equal(t, "/0.pdf /1.pdf /2.pdf /3.pdf", d.files(d.window(1), 4))
	assert.EqualValues(t, 1, d.started.Load())
}

func TestAWindowThatHangsHoldsNothingUp(t *testing.T) {
	d := newDesk(t, settings.Tab)
	d.open("/a.pdf")
	d.hang(d.window(1))
	found := make(chan error, 1)
	go func() { _, err := run(t, "ipc", "ping"); found <- err }()
	assert.ErrorContains(t, await.Next(t, found, "ping to give up on the window"), "not running")

	d.open("/b.pdf")

	assert.Equal(t, "/b.pdf", d.files(d.window(2), 1))
}

func TestAFileThatIsOpenComesForwardWhereItIs(t *testing.T) {
	d := newDesk(t, settings.Tab)
	require.NoError(t, d.start())
	holder := d.window(1)
	dir := t.TempDir()
	path, link, other := filepath.Join(dir, "a.pdf"), filepath.Join(dir, "link.pdf"), filepath.Join(dir, "b.pdf")
	require.NoError(t, os.WriteFile(path, pdftest.Text(1), 0o600))
	require.NoError(t, os.WriteFile(other, pdftest.Links(), 0o600))
	require.NoError(t, os.Symlink(path, link))
	d.call(holder, "doc.open", map[string]any{"path": path})
	require.NoError(t, d.start())
	used := d.window(2)

	d.open(path)
	d.open(link, other)
	require.NoError(t, settings.New().Set(map[string]any{"openIn": settings.Window}))
	d.open(link)

	assert.Equal(t, strings.Join([]string{path, path, path}, " "), d.files(holder, 3))
	assert.Equal(t, other, d.files(used, 1), "in tabs, what nobody has goes to the window used last")
	assert.EqualValues(t, 2, d.started.Load())
}

func TestAWindowThatHangsCostsItsLimitOnce(t *testing.T) {
	d := newDesk(t, settings.Tab)
	require.NoError(t, d.start())
	ready := d.window(1)
	require.NoError(t, d.start())
	var silent string
	d.window(2)
	for _, socket := range windows.Sockets() {
		if socket != ready {
			silent = socket
		}
	}
	d.hang(silent)

	d.open("/a.pdf", "/b.pdf", "/c.pdf")

	given, _ := hung.Load(silent)
	assert.EqualValues(t, 1, given.(*atomic.Int32).Load(), "asked again after it didn't answer")
	assert.Equal(t, "/a.pdf /b.pdf /c.pdf", d.files(ready, 3))
}

func TestAFileOpensAlthoughTheLaunchesBeforeItTakeTooLong(t *testing.T) {
	d := newDesk(t, settings.Tab)
	usual := launchPatience
	launchPatience = 100 * time.Millisecond // the lock is never free, so how long this is changes nothing
	t.Cleanup(func() { launchPatience = usual })
	require.NoError(t, filelock.Do("launch", never, func() error {
		d.open("/a.pdf")
		return nil
	}))
	assert.Equal(t, "/a.pdf", d.files(d.window(1), 1))
}

func TestKillAndRestartAskEveryWindowAndStopAtANo(t *testing.T) {
	d := newDesk(t, settings.Window)
	ui := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(ui, "shell.qml"), nil, 0o600))
	d.open("/a.pdf", "/b.pdf")
	d.window(2)
	kept := windows.Sockets()[1]
	var agreed atomic.Bool
	answer := func(socket string) {
		d.ui(socket, func(conn net.Conn, request map[string]any) {
			switch {
			case request["action"] != "quit":
			case socket == kept && !agreed.Load():
				fmt.Fprintln(conn, `{"method":"ui.stay"}`)
			default:
				fmt.Fprintln(conn, `{"method":"ui.quit","params":{"confirmed":true}}`)
			}
		})
	}
	for _, socket := range windows.Sockets() {
		answer(socket)
	}

	_, err := run(t, "kill")
	assert.ErrorContains(t, err, "stays open")
	assert.Equal(t, []string{kept}, windows.Sockets())
	_, err = run(t, "restart", "-c", ui)
	assert.ErrorContains(t, err, "stays open")
	assert.EqualValues(t, 2, d.started.Load(), "nothing starts while a window stays")

	agreed.Store(true)
	for i, args := range [][]string{{"restart", "-c", ui}, {"restart-detached", "999999999"}} {
		before := windows.Sockets()
		_, err = run(t, args...)
		require.NoError(t, err, args)
		await.Until(t, func() bool {
			now := windows.Sockets()
			return len(now) == 1 && !slices.Contains(before, now[0])
		}, fmt.Sprintf("%v to close the window and start another", args))
		assert.EqualValues(t, 3+i, d.started.Load())
		answer(d.window(1))
	}
	_, err = run(t, "kill")
	require.NoError(t, err)
	assert.Empty(t, windows.Sockets())

	// --force asks nobody and ends what the pid files name.
	stuck := exec.Command("sleep", "infinity")
	stuck.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	require.NoError(t, stuck.Start())
	t.Cleanup(func() { _ = stuck.Process.Kill() })
	ended := make(chan error, 1)
	go func() { ended <- stuck.Wait() }()
	pidFile := filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), appID+"-999999999.pid")
	require.NoError(t, os.WriteFile(pidFile, fmt.Append(nil, stuck.Process.Pid), 0o600))
	_, err = run(t, "kill", "--force")
	require.NoError(t, err)
	await.Next(t, ended, "kill --force to end it")
}

func TestASocketLeftBehindCountsForNothing(t *testing.T) {
	d := newDesk(t, settings.Tab)
	listener, err := net.Listen("unix", filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), appID+"-999999999.sock"))
	require.NoError(t, err)
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	listener.Close()

	_, err = run(t, "kill")
	assert.NoError(t, err)
	d.open("/a.pdf")
	assert.EqualValues(t, 1, d.started.Load())
}
