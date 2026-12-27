package desktop

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

type fakeFileManager struct {
	shown  chan []string
	answer chan *dbus.Error
}

func (m *fakeFileManager) ShowItems(uris []string, _ string) *dbus.Error {
	m.shown <- uris
	return <-m.answer
}

func startFileManager(t *testing.T, address string) *fakeFileManager {
	t.Helper()
	conn, err := dbus.Connect(address)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	m := &fakeFileManager{shown: make(chan []string, 1), answer: make(chan *dbus.Error, 1)}
	require.NoError(t, conn.Export(m, "/org/freedesktop/FileManager1", "org.freedesktop.FileManager1"))
	reply, err := conn.RequestName("org.freedesktop.FileManager1", dbus.NameFlagDoNotQueue)
	require.NoError(t, err)
	require.Equal(t, dbus.RequestNameReplyPrimaryOwner, reply)
	return m
}

// fakeOpener is the only xdg-open there is. It writes down what it gets, then runs script.
func fakeOpener(t *testing.T, script string) (opened func() string) {
	t.Helper()
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	log := filepath.Join(bin, "log")
	require.NoError(t, os.WriteFile(filepath.Join(bin, "xdg-open"), []byte("#!/bin/sh\nprintf %s \"$*\" >'"+log+"'\n"+script+"\n"), 0o700))
	return func() string {
		got, _ := os.ReadFile(log)
		return string(got)
	}
}

func TestAFileIsShownInItsFolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "50% of \xff #1.pdf")
	m := startFileManager(t, privateBus(t)) // first, it needs the real PATH
	opened := fakeOpener(t, "exit 0")
	m.answer <- nil
	require.NoError(t, ShowFile(t.Context(), path))
	uri := (<-m.shown)[0]
	assert.True(t, strings.HasSuffix(uri, "/50%25%20of%20%FF%20%231.pdf"), uri)
	assert.Empty(t, opened(), "once is enough")

	m.answer <- dbus.MakeFailedError(os.ErrInvalid)
	require.NoError(t, ShowFile(t.Context(), path))
	assert.Equal(t, filepath.Dir(path), opened(), "the folder alone, after the file manager refused")
}

func TestWithoutAFileManagerOnTheBusTheFolderOpens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.pdf")
	for name, address := range map[string]string{"no bus": "unix:path=/nonexistent", "nobody on it": privateBus(t)} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)
			opened := fakeOpener(t, "exit 0")
			require.NoError(t, ShowFile(t.Context(), path))
			assert.Equal(t, filepath.Dir(path), opened())

			opened = fakeOpener(t, "exit 3")
			assert.Equal(t, "NOAPP", code(ShowFile(t.Context(), path)))
			assert.NotEmpty(t, opened())

			t.Setenv("PATH", t.TempDir())
			assert.Equal(t, "NOAPP", code(ShowFile(t.Context(), path)))
		})
	}
}

func TestShowingAFileDoesNotWaitForever(t *testing.T) {
	limit := showLimit
	showLimit = 100 * time.Millisecond // nothing here ever answers, so how long this is changes nothing
	t.Cleanup(func() { showLimit = limit })
	path := filepath.Join(t.TempDir(), "report.pdf")

	t.Run("for a file manager that hangs", func(t *testing.T) {
		m := startFileManager(t, privateBus(t))
		opened := fakeOpener(t, "exit 0")
		t.Cleanup(func() { m.answer <- nil })
		assert.Equal(t, "NOAPP", code(ShowFile(t.Context(), path)))
		assert.Empty(t, opened(), "it may still open the folder")
	})
	t.Run("for a bus that hangs", func(t *testing.T) {
		socket := filepath.Join(pdftest.SocketDir(t), "bus")
		silent, err := net.Listen("unix", socket)
		require.NoError(t, err)
		t.Cleanup(func() { silent.Close() })
		t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+socket)
		opened := fakeOpener(t, "exit 0")
		shown := make(chan error, 1)
		go func() { shown <- ShowFile(t.Context(), path) }()
		assert.Equal(t, "NOAPP", code(await.Next(t, shown, "it to give up")))
		assert.Empty(t, opened())
	})
}

func TestAnOpenerThatRunsInTheForegroundIsNotWaitedFor(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	release := filepath.Join(t.TempDir(), "release")
	require.NoError(t, syscall.Mkfifo(release, 0o600))
	// It runs until the test writes to the pipe.
	opened := fakeOpener(t, "read -r line <'"+release+"'")
	ctx, cancel := context.WithCancel(t.Context())
	shown := make(chan error, 1)
	go func() { shown <- ShowFile(ctx, filepath.Join(t.TempDir(), "report.pdf")) }()
	await.Until(t, func() bool { return opened() != "" }, "the opener to run")
	t.Cleanup(func() { require.NoError(t, os.WriteFile(release, []byte("\n"), 0o600)) })

	cancel()

	require.NoError(t, await.Next(t, shown, "ShowFile to leave the opener running"))
}
