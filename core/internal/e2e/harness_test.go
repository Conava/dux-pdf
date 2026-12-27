// Package e2e runs the backend in a process of its own, so that memory, crashes and a clean exit can be checked.
package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/backend"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/filelock"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
	"github.com/Conava/dux-pdf/core/internal/session"
	"github.com/Conava/dux-pdf/core/internal/windows"
)

const appEnv = "DPDF_E2E_APP"

// Only an app or a program that never answers takes this long.
const limit = 5 * time.Minute

// Compiling PDFium takes seconds, so the apps share the result.
var cacheDir string

func TestMain(m *testing.M) {
	if os.Getenv(appEnv) != "" {
		os.Exit(serve())
	}
	var err error
	if cacheDir, err = os.MkdirTemp("/tmp", "dpe-cache"); err != nil {
		panic(err)
	}
	if err := pdftest.LinkCompiled(cacheDir, filepath.Join(cacheDir, "compiled")); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(cacheDir)
	os.Exit(code)
}

// What a call may take at most while a test is about the limits.
const hurried = 10 * time.Second

func serve() int {
	// No test is about what an app gives up on or forgets after a while, and a slow machine must not get there.
	engine.Unhurried()
	session.Unhurried()
	windows.Patience = func(string) time.Duration { return time.Hour }
	filelock.Patience, backend.SettleTime = time.Hour, time.Hour
	b, err := backend.Start(context.Background(), "dpdf", "e2e")
	if err != nil {
		fmt.Fprintln(os.Stderr, "start:", err)
		return 1
	}
	fmt.Println(b.SocketPath())
	for lines := bufio.NewScanner(os.Stdin); lines.Scan(); {
		switch lines.Text() {
		case "hurry":
			engine.Hurry(hurried)
			fmt.Println("ok")
		case "unhurry":
			engine.Hurry(0)
			fmt.Println("ok")
		default: // a garbage collection, which has to stop every goroutine
			before := cpuTime()
			runtime.GC()
			fmt.Println(int64(before), int64(cpuTime()))
		}
	}
	b.Close()
	return 0
}

// cpuTime is what the process has worked so far. It stands still while the machine keeps it waiting.
func cpuTime() time.Duration {
	var used syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &used); err != nil {
		panic(err)
	}
	return time.Duration(used.Utime.Nano() + used.Stime.Nano())
}

type app struct {
	t       *testing.T
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  *bufio.Reader
	stderr  *syncBuffer
	root    string
	runtime string
	socket  string
	conn    net.Conn
	lines   *bufio.Reader
	lastID  int
	exited  chan error
	done    bool
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func startApp(t *testing.T) *app {
	t.Helper()
	// A socket path is limited to about 100 bytes, so no t.TempDir here.
	root, err := os.MkdirTemp("/tmp", "dpe")
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(root) })
	require.NoError(t, os.Mkdir(filepath.Join(root, "r"), 0o700))
	return startWindow(t, root)
}

func startWindow(t *testing.T, root string) *app {
	t.Helper()
	runtimeDir := filepath.Join(root, "r")
	env := []string{appEnv + "=1", "PATH=" + os.Getenv("PATH"), "HOME=" + root, "XDG_RUNTIME_DIR=" + runtimeDir,
		"XDG_CACHE_HOME=" + cacheDir, "DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent", "LANG=C.UTF-8", pdftest.NoExitSleep}
	for _, name := range []string{"CONFIG", "DATA", "STATE"} {
		env = append(env, "XDG_"+name+"_HOME="+filepath.Join(root, strings.ToLower(name)))
	}

	self, err := os.Executable()
	require.NoError(t, err)
	a := &app{t: t, cmd: exec.Command(self), stderr: &syncBuffer{}, root: root, runtime: runtimeDir, exited: make(chan error, 1)}
	a.cmd.Env, a.cmd.Stderr = env, a.stderr
	// The app must not outlive a test run that is killed.
	a.cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	a.stdin, err = a.cmd.StdinPipe()
	require.NoError(t, err)
	stdout, err := a.cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, a.cmd.Start())

	a.stdout = bufio.NewReader(stdout)
	socket, err := a.stdout.ReadString('\n')
	require.NoError(t, err, a.stderr.String())
	a.socket = strings.TrimSpace(socket)
	go func() { a.exited <- a.cmd.Wait() }()
	t.Cleanup(func() {
		if !a.done {
			_ = a.cmd.Process.Kill()
			<-a.exited
		}
		if t.Failed() {
			t.Logf("app log:\n%s", tail(a.stderr.String(), 6000))
		}
	})
	a.conn, a.lines = a.dial()
	return a
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func (a *app) dial() (net.Conn, *bufio.Reader) {
	a.t.Helper()
	conn, err := net.Dial("unix", a.socket)
	require.NoError(a.t, err)
	a.t.Cleanup(func() { conn.Close() })
	lines := bufio.NewReaderSize(conn, 1<<20)
	require.NoError(a.t, conn.SetReadDeadline(time.Now().Add(limit)))
	_, err = lines.ReadBytes('\n') // capabilities
	require.NoError(a.t, err)
	require.NoError(a.t, conn.SetReadDeadline(time.Time{}))
	return conn, lines
}

func (a *app) call(method string, params map[string]any) map[string]any {
	a.t.Helper()
	a.lastID++
	raw, err := json.Marshal(map[string]any{"id": a.lastID, "method": method, "params": params})
	require.NoError(a.t, err)
	require.NoError(a.t, a.conn.SetDeadline(time.Now().Add(limit)))
	_, err = a.conn.Write(append(raw, '\n'))
	require.NoError(a.t, err, "%s: the app is gone", method)
	line, err := a.lines.ReadBytes('\n')
	require.NoError(a.t, err, "%s %v: no answer", method, params)
	var response struct {
		ID     int            `json:"id"`
		Result map[string]any `json:"result"`
		Error  string         `json:"error"`
	}
	require.NoError(a.t, json.Unmarshal(line, &response))
	require.Equal(a.t, a.lastID, response.ID)
	require.Empty(a.t, response.Error, method)
	return response.Result
}

func (a *app) must(method string, params map[string]any) map[string]any {
	a.t.Helper()
	result := a.call(method, params)
	require.Equal(a.t, true, result["ok"], "%s %v: %v %v", method, params, result["code"], result["message"])
	return result
}

func (a *app) subscribe(topic string) <-chan map[string]any {
	a.t.Helper()
	conn, lines := a.dial()
	_, err := conn.Write([]byte(`{"id":1,"method":"subscribe","params":{"topics":["` + topic + `"]}}` + "\n"))
	require.NoError(a.t, err)
	_, err = lines.ReadBytes('\n')
	require.NoError(a.t, err)
	out := make(chan map[string]any, 1000)
	go func() {
		for {
			line, err := lines.ReadBytes('\n')
			if err != nil {
				return
			}
			var event struct {
				Data map[string]any `json:"data"`
			}
			if json.Unmarshal(line, &event) == nil && event.Data != nil {
				out <- event.Data
			}
		}
	}()
	return out
}

func (a *app) peakMemory() int64 {
	a.t.Helper()
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", a.cmd.Process.Pid))
	require.NoError(a.t, err)
	for line := range strings.Lines(string(status)) {
		if rest, ok := strings.CutPrefix(line, "VmHWM:"); ok {
			kb, err := strconv.ParseInt(strings.Fields(rest)[0], 10, 64)
			require.NoError(a.t, err)
			return kb << 10
		}
	}
	a.t.Fatal("no VmHWM in /proc status")
	return 0
}

// tell sends the app a line on its input and returns the line it answers with.
func (a *app) tell(line, what string) string {
	a.t.Helper()
	_, err := io.WriteString(a.stdin, line+"\n")
	require.NoError(a.t, err)
	answered := make(chan string, 1)
	go func() {
		answer, _ := a.stdout.ReadString('\n')
		answered <- answer
	}()
	return await.Next(a.t, answered, what)
}

// hurry gives the calls into PDFium that start from now on a short limit, unhurry a long one again.
func (a *app) hurry() {
	a.t.Helper()
	require.Equal(a.t, "ok\n", a.tell("hurry", "short limits"))
}

func (a *app) unhurry() {
	a.t.Helper()
	require.Equal(a.t, "ok\n", a.tell("unhurry", "long limits"))
}

// collect forces a garbage collection in the app, waits for its end and returns the app's CPU time before and after.
func (a *app) collect() (before, after time.Duration) {
	a.t.Helper()
	_, err := fmt.Sscan(a.tell("gc", "the end of a garbage collection"), &before, &after)
	require.NoError(a.t, err)
	return before, after
}

// kill ends the app like a crash does.
func (a *app) kill() {
	a.t.Helper()
	require.NoError(a.t, a.cmd.Process.Kill())
	<-a.exited
	a.done = true
}

func (a *app) quit() {
	a.t.Helper()
	require.NoError(a.t, a.stdin.Close())
	err := await.Next(a.t, a.exited, "the app to quit")
	a.done = true
	require.NoError(a.t, err, "%s", tail(a.stderr.String(), 4000))
	log := a.stderr.String()
	assert.NotContains(a.t, log, "panic:")
	assert.NotContains(a.t, log, "fatal error:")
	left, err := filepath.Glob(filepath.Join(a.runtime, "dpdf-*"))
	require.NoError(a.t, err)
	assert.Empty(a.t, left, "socket or tile folder left behind")
}
