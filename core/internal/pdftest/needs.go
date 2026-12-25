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
