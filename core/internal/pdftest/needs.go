package pdftest

import (
	"os"
	"os/exec"
	"testing"
)

// CI has everything the tests need, so there it fails.
func Missing(t testing.TB, what string) {
	t.Helper()
	if os.Getenv("CI") != "" {
		t.Fatal("missing:", what)
	}
	t.Skip("missing:", what)
}

func Program(t testing.TB, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		Missing(t, name)
	}
	return path
}

// NoExitSleep lets a test binary that is started as a child end at once. Under the race detector it would wait a
// second first. Children that get the test's environment have it from init.
const NoExitSleep = "GORACE=atexit_sleep_ms=0"

func init() {
	if os.Getenv("GORACE") == "" {
		_ = os.Setenv("GORACE", "atexit_sleep_ms=0")
	}
}

// SocketDir is t.TempDir for sockets. Their path is limited to about 100 bytes, which a TMPDIR can use up.
func SocketDir(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "dpdf")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// TooSlowWithRace skips a test whose point is the size of its input and that starts no goroutines of its own, so the
// race detector finds nothing there and only makes it many times slower. It still runs without -race.
func TooSlowWithRace(t testing.TB) {
	t.Helper()
	if RaceDetector {
		t.Skip("large input and nothing concurrent: runs without -race")
	}
}
