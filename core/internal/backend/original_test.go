package backend

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func TestAStartSaysWhereTheOriginalOfAnInterruptedSaveIsUntilThatWasRead(t *testing.T) {
	b := startBackend(t)
	backups := filepath.Join(os.Getenv("XDG_STATE_HOME"), "dpdf", "backup")
	require.NoError(t, os.MkdirAll(filepath.Join(backups, "1"), 0o700))
	// Whoever opens a pipe to look into it waits forever.
	path := filepath.Join(t.TempDir(), "report.pdf")
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(backups, "1", "report.pdf"), []byte("the original"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(backups, "1", ".path"), []byte(path), 0o600))
	kept := filepath.Join(backups, "1", "report.pdf")

	told := func(b *Backend) map[string]any {
		t.Helper()
		select {
		case event := <-events(t, b, "original"):
			return event
		case <-time.After(time.Minute):
			t.Fatal("no message")
		}
		return nil
	}
	event := told(b)
	assert.Equal(t, []any{path, kept}, []any{event["path"], event["kept"]})
	assert.Empty(t, listed(t, b))
	assert.Equal(t, event, told(b), "an interface that lost its connection gets it again")
	b = again(t, b)
	assert.Equal(t, event, told(b), "nobody has read it")

	ok(t, b, "original.told", map[string]any{"id": event["id"]})
	assert.Equal(t, "NOTFOUND", call(t, b, "original.told", map[string]any{"id": event["id"]})["code"])
	for range 2 {
		select {
		case event := <-events(t, b, "original"):
			t.Fatalf("another message: %v", event)
		case <-time.After(300 * time.Millisecond):
		}
		b = again(t, b)
	}
	data, err := os.ReadFile(kept)
	require.NoError(t, err)
	assert.Equal(t, "the original", string(data))
}

// leaveOriginal is what a save of path leaves when a crash cuts it off.
func leaveOriginal(t *testing.T, id, path, content string) (kept string) {
	t.Helper()
	folder := filepath.Join(os.Getenv("XDG_STATE_HOME"), "dpdf", "backup", id)
	require.NoError(t, os.MkdirAll(folder, 0o700))
	kept = filepath.Join(folder, strings.ToValidUTF8(filepath.Base(path), "_"))
	require.NoError(t, os.WriteFile(kept, []byte(content), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(folder, ".path"), []byte(path), 0o600))
	return kept
}

func TestAnOriginalIsPutBackOverTheSocket(t *testing.T) {
	b := startBackend(t)
	path := filepath.Join(t.TempDir(), "report.pdf")
	require.NoError(t, os.Mkdir(path, 0o700))
	kept := leaveOriginal(t, "1", path, "the original")
	told := events(t, b, "original")
	event := next(t, told)

	refused := call(t, b, "original.restore", map[string]any{"id": event["id"]})
	assert.Equal(t, []any{false, "INVALID"}, []any{refused["ok"], refused["code"]})
	why := maps.Clone(event)
	why["code"], why["damaged"] = "INVALID", false
	assert.Equal(t, why, next(t, told), "a window that closed the message shows it again")
	assert.Equal(t, why, next(t, events(t, b, "original")), "also one that lost its connection meanwhile")
	assert.FileExists(t, kept)
	b = again(t, b)
	assert.Equal(t, event, next(t, events(t, b, "original")), "and so does the next start")

	require.NoError(t, os.Remove(path))
	require.NoError(t, os.WriteFile(path, []byte("cut"), 0o600))
	replaced := ok(t, b, "original.restore", map[string]any{"id": event["id"]})["replaced"]
	require.IsType(t, "", replaced)
	assert.Equal(t, "cut", read(t, replaced.(string)))
	opened := fakeOpener(t)
	ok(t, b, "original.show", map[string]any{"path": replaced})
	assert.Equal(t, filepath.Dir(replaced.(string))+"\n", opened())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "the original", string(data))
	assert.Equal(t, "NOTFOUND", call(t, b, "original.restore", map[string]any{"id": event["id"]})["code"])
	b = again(t, b)
	told = events(t, b, "original")
	select {
	case event := <-told:
		t.Fatalf("another message: %v", event)
	case <-time.After(300 * time.Millisecond):
	}
	b.Close()

	require.NoError(t, os.Remove(path))
	leaveOriginal(t, "2", path, "the original")
	b = again(t, b)
	next(t, events(t, b, "original"))
	assert.NotContains(t, ok(t, b, "original.restore", map[string]any{"id": "2"}), "replaced", "the file was gone")
	assert.Equal(t, "the original", read(t, path))
}

func TestAFileWhoseSavingWasCutOffTwiceHasOneMessage(t *testing.T) {
	b := startBackend(t)
	path := filepath.Join(t.TempDir(), "report\xff.pdf")
	require.NoError(t, os.WriteFile(path, []byte("cut again"), 0o600))
	first := leaveOriginal(t, "2", path, "the original")
	long := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(filepath.Dir(first), ".path"), long, long))
	second := leaveOriginal(t, "1", path, "cut")
	told := events(t, b, "original")
	event := next(t, told)
	assert.Equal(t, []any{first, []any{second}}, []any{event["kept"], event["later"]})

	replaced := ok(t, b, "original.restore", map[string]any{"id": event["id"]})["replaced"]
	require.IsType(t, "", replaced)
	assert.Equal(t, "cut again", read(t, replaced.(string)))
	assert.Equal(t, "the original", read(t, path))
	assert.Equal(t, "cut", read(t, second))
	b = again(t, b)
	select {
	case event := <-events(t, b, "original"):
		t.Fatalf("another message: %v", event)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestAStartDeletesWhatTheUserHasKnownOfForAMonth(t *testing.T) {
	b := startBackend(t)
	path := filepath.Join(t.TempDir(), "report.pdf")
	require.NoError(t, os.WriteFile(path, []byte("cut"), 0o600))
	kept := leaveOriginal(t, "1", path, "the original")
	event := next(t, events(t, b, "original"))
	ok(t, b, "original.told", map[string]any{"id": event["id"]})
	b = again(t, b)
	events(t, b, "original")
	time.Sleep(300 * time.Millisecond)
	assert.FileExists(t, kept)

	long := time.Now().Add(-31 * 24 * time.Hour)
	for _, file := range []string{kept, filepath.Join(filepath.Dir(kept), ".told"), filepath.Dir(kept)} {
		require.NoError(t, os.Chtimes(file, long, long))
	}
	b = again(t, b)
	events(t, b, "original")
	require.Eventually(t, func() bool {
		_, err := os.Lstat(filepath.Dir(kept))
		return os.IsNotExist(err)
	}, time.Minute, 10*time.Millisecond)
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

// fakeOpener is the only xdg-open there is.
func fakeOpener(t *testing.T) (opened func() string) {
	t.Helper()
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	log := filepath.Join(bin, "log")
	require.NoError(t, os.WriteFile(filepath.Join(bin, "xdg-open"), []byte("#!/bin/sh\necho \"$*\" >>'"+log+"'\n"), 0o700))
	return func() string { return read(t, log) }
}

func TestTheOriginalOfAFileWithAnUnreadableName(t *testing.T) {
	b := startBackend(t)
	bin, home := t.TempDir(), t.TempDir()
	log := filepath.Join(bin, "log")
	require.NoError(t, os.WriteFile(filepath.Join(bin, "xdg-open"), []byte("#!/bin/sh\necho \"$*\" >>'"+log+"'\n"), 0o700))
	t.Setenv("PATH", bin)
	t.Setenv("XDG_STATE_HOME", home+"/st\xff")
	dir, files := lookAlikes(t)
	original := pdftest.Text(4)
	kept := leaveOriginal(t, "1", files[0].path, string(original))

	event := next(t, events(t, b, "original"))
	address := "file://" + home + "/st%FF/dpdf/backup/1/caf_.pdf"
	assert.Equal(t, []any{files[0].text, address}, []any{event["path"], event["kept"]})
	for text, pages := range map[any]int{event["path"]: 1, event["kept"]: 4} {
		d := ok(t, b, "doc.open", map[string]any{"path": text})
		assert.Len(t, d["pages"], pages, text)
		ok(t, b, "doc.close", map[string]any{"docId": d["docId"]})
	}

	ok(t, b, "original.show", map[string]any{"path": event["kept"]})
	for path, code := range map[any]string{
		home + "/st\ufffd/dpdf/backup/1/caf_.pdf": "NOTFOUND", home + "/st%FF/dpdf/backup/1/caf_.pdf": "NOTFOUND",
		address + "#": "INVALID", 1: "INVALID", nil: "NOTFOUND",
	} {
		assert.Equal(t, code, call(t, b, "original.show", map[string]any{"path": path})["code"], path)
	}
	opened, err := os.ReadFile(log)
	require.NoError(t, err)
	assert.Equal(t, filepath.Dir(kept)+"\n", string(opened))

	want := contents(t, dir)
	cut := want[filepath.Base(files[0].path)]
	want[filepath.Base(files[0].path)] = string(original)
	replaced := ok(t, b, "original.restore", map[string]any{"id": event["id"]})["replaced"]
	require.IsType(t, "", replaced)
	folder, found := strings.CutPrefix(replaced.(string), "file://"+home+"/st%FF/dpdf/backup/")
	require.True(t, found, replaced)
	path := home + "/st\xff/dpdf/backup/" + folder
	assert.Equal(t, cut, read(t, path))
	ok(t, b, "original.show", map[string]any{"path": replaced})
	opened, err = os.ReadFile(log)
	require.NoError(t, err)
	assert.Equal(t, filepath.Dir(kept)+"\n"+filepath.Dir(path)+"\n", string(opened))
	assert.Equal(t, want, contents(t, dir))
}

func TestTheFolderOfAKeptOriginalOpens(t *testing.T) {
	b := startBackend(t)
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	require.NoError(t, os.WriteFile(filepath.Join(bin, "xdg-open"), []byte("#!/bin/sh\necho \"$*\" >>'"+log+"'\n"), 0o700))
	t.Setenv("PATH", bin)
	kept := leaveOriginal(t, "1", "/gone/report.pdf", "the original")

	ok(t, b, "original.show", map[string]any{"path": kept})
	other := filepath.Join(t.TempDir(), "report.pdf")
	require.NoError(t, os.WriteFile(other, nil, 0o600))
	for _, path := range []string{other, filepath.Dir(kept), ""} {
		assert.Equal(t, "NOTFOUND", call(t, b, "original.show", map[string]any{"path": path})["code"], path)
	}
	opened, err := os.ReadFile(log)
	require.NoError(t, err)
	assert.Equal(t, []string{filepath.Dir(kept)}, strings.Fields(string(opened)))

	t.Setenv("PATH", t.TempDir())
	assert.Equal(t, "NOAPP", call(t, b, "original.show", map[string]any{"path": kept})["code"])
}

func TestTheReplacedVersionAgesOnlyOnceTheUserHasBeenToldOfIt(t *testing.T) {
	b := startBackend(t)
	path := filepath.Join(t.TempDir(), "report.pdf")
	require.NoError(t, os.WriteFile(path, []byte("newer"), 0o600))
	leaveOriginal(t, "1", path, "the original")
	event := next(t, events(t, b, "original"))
	answer := ok(t, b, "original.restore", map[string]any{"id": event["id"]})
	replaced := answer["replaced"].(string)
	mark := filepath.Join(filepath.Dir(replaced), ".told")
	assert.NoFileExists(t, mark)

	ok(t, b, "original.told", map[string]any{"id": event["id"]})
	assert.FileExists(t, mark)
	assert.Equal(t, "NOTFOUND", call(t, b, "original.told", map[string]any{"id": event["id"]})["code"])
}
