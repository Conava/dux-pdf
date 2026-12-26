package backend

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/session"
)

func TestSavingOverTheSocket(t *testing.T) {
	b := startBackend(t)
	docs := events(t, b, "doc")
	signed, err := os.ReadFile("../pdfwrite/testdata/signed.pdf")
	require.NoError(t, err)
	opened := openFixture(t, b, append([]byte("junk\n"), signed...))
	id, path := opened["docId"], opened["path"].(string)
	require.Equal(t, true, call(t, b, "doc.setMode", map[string]any{"docId": id, "mode": "edit"})["ok"])
	next(t, docs)
	edited := call(t, b, "doc.edit", map[string]any{"docId": id, "baseRev": 1, "op": map[string]any{"type": "meta.set", "title": "New"}})
	require.Equal(t, true, edited["ok"], edited)
	assert.Equal(t, true, next(t, docs)["metaChanged"])

	assert.Equal(t, "INVALID", call(t, b, "doc.close", map[string]any{"docId": id})["code"], "unsaved changes")
	refused := call(t, b, "doc.save", map[string]any{"docId": id})
	assert.Equal(t, "SIGNED", refused["code"])
	assert.Equal(t, "file", refused["effect"])
	saved := call(t, b, "doc.save", map[string]any{"docId": id, "confirmSigned": true})
	assert.Equal(t, map[string]any{"ok": true, "path": path, "title": "test.pdf", "savedRev": 2.0}, saved)
	event := next(t, docs)
	assert.Equal(t, false, event["dirty"])
	assert.NotContains(t, event, "metaChanged", "saving changes no metadata")
	assert.Equal(t, 2.0, event["savedRev"])

	require.NoError(t, os.WriteFile(path, []byte("other"), 0o600))
	call(t, b, "doc.edit", map[string]any{"docId": id, "baseRev": 2, "op": map[string]any{"type": "meta.set", "title": "Newer"}})
	assert.Equal(t, "CHANGED", call(t, b, "doc.save", map[string]any{"docId": id})["code"])
	assert.Equal(t, true, call(t, b, "doc.save", map[string]any{"docId": id, "overwrite": true})["ok"])

	require.Equal(t, true, call(t, b, "doc.edit", map[string]any{"docId": id, "baseRev": 3, "op": map[string]any{"type": "meta.set", "title": "Last"}})["ok"])
	assert.Equal(t, true, call(t, b, "doc.close", map[string]any{"docId": id, "discard": true})["ok"], "given up")
}

func TestUnlockingOverTheSocketGoesOnWhereReadingStopped(t *testing.T) {
	b := startBackend(t)
	opened := openFixture(t, b, pdftest.Locked())
	id, path := opened["docId"], opened["path"].(string)
	call(t, b, "position.set", map[string]any{"docId": id, "page": pageID(opened, 2), "y": 120.0, "zoom": 1.5})

	assert.Equal(t, "INVALID", call(t, b, "doc.unlock", map[string]any{"docId": id})["code"])
	require.NoError(t, os.Chmod(filepath.Dir(path), 0o500))
	assert.Equal(t, "EACCES", call(t, b, "doc.unlock", map[string]any{"docId": id, "as": "copy"})["code"])
	require.NoError(t, os.Chmod(filepath.Dir(path), 0o700))

	unlocked := call(t, b, "doc.unlock", map[string]any{"docId": id, "as": "same"})
	require.Equal(t, true, unlocked["ok"], unlocked)
	assert.Equal(t, id, unlocked["replaces"])
	assert.Equal(t, path, unlocked["path"])
	assert.Equal(t, "edit", unlocked["mode"])
	assert.Equal(t, true, unlocked["canEdit"])
	assert.Equal(t, map[string]any{"page": pageID(unlocked, 2), "y": 120.0, "zoom": 1.5}, unlocked["position"])
	assert.Equal(t, "NODOC", call(t, b, "doc.save", map[string]any{"docId": id})["code"])
}

func TestSavingTouchesOnlyTheFileThatIsMeant(t *testing.T) {
	b := startBackend(t)
	dir, files := lookAlikes(t)
	changes := 0
	changed := func(f lookAlike) map[string]any {
		changes++
		return withTitle(t, b, f.text, strconv.Itoa(changes))
	}
	// save returns the names of the files that are new or different after it.
	save := func(d map[string]any, method string, params map[string]any, text string) (names []string) {
		t.Helper()
		before := contents(t, dir)
		params["docId"] = d["docId"]
		answer := ok(t, b, method, params)
		assert.Equal(t, text, answer["path"])
		after := contents(t, dir)
		for name, content := range after {
			if before[name] != content {
				names = append(names, name)
			}
			delete(before, name)
		}
		assert.Empty(t, before, "a file is gone")
		open := d["docId"]
		if unlocked, isNew := answer["docId"]; isNew {
			open = unlocked
		}
		ok(t, b, "doc.close", map[string]any{"docId": open})
		return names
	}

	for i, f := range files {
		assert.Equal(t, []string{filepath.Base(f.path)}, save(changed(f), "doc.save", map[string]any{}, f.text))
		other := files[(i+1)%len(files)]
		assert.Equal(t, []string{filepath.Base(other.path)},
			save(changed(f), "doc.save", map[string]any{"path": other.text}, other.text), "over a file that is there")
	}
	address := "file://" + dir + "/%E8%23.pdf"
	assert.Equal(t, []string{"\xe8#.pdf"}, save(changed(files[2]), "doc.save", map[string]any{"path": address}, address))
	locked := ok(t, b, "doc.open", map[string]any{"path": writeFixture(t, "locked.pdf", pdftest.Locked())})
	assert.Equal(t, []string{"caf\xe9.pdf"},
		save(locked, "doc.unlock", map[string]any{"as": "copy", "path": files[0].text}, files[0].text))
}

// dpdf ipc sends path=2024 as a number, and a path that is given twice as a list.
func TestAPathThatIsNoTextIsRefusedAndNothingIsWritten(t *testing.T) {
	b := startBackend(t)
	dir := t.TempDir()
	plain, locked := filepath.Join(dir, "plain.pdf"), filepath.Join(dir, "locked.pdf")
	require.NoError(t, os.WriteFile(plain, pdftest.Text(1), 0o600))
	require.NoError(t, os.WriteFile(locked, pdftest.Locked(), 0o600))
	before := contents(t, dir)
	edited := withTitle(t, b, plain, "New")["docId"]
	open := func() any { return ok(t, b, "doc.open", map[string]any{"path": locked})["docId"] }

	for _, path := range []any{2024, []string{filepath.Join(dir, "a.pdf"), filepath.Join(dir, "b.pdf")}} {
		for method, params := range map[string]map[string]any{
			"doc.save":           {"docId": edited, "path": path},
			"doc.unlock as copy": {"docId": open(), "as": "copy", "path": path},
			"doc.unlock as same": {"docId": open(), "as": "same", "path": path},
		} {
			name, _, _ := strings.Cut(method, " ")
			assert.Equal(t, "INVALID", call(t, b, name, params)["code"], "%s %v", method, path)
			assert.Equal(t, before, contents(t, dir), "%s %v", method, path)
		}
	}

	assert.Equal(t, plain, ok(t, b, "doc.save", map[string]any{"docId": edited, "path": nil})["path"], "null means none")
}

// A full disk, a failing one and a save that leaves the original elsewhere can't be caused from outside.
func TestWhatFailsOnDiskReachesTheWindowWithItsCode(t *testing.T) {
	cases := []struct {
		err        error
		code, kept any
	}{
		{&session.Error{Kept: "/state/file.orig"}, "", "/state/file.orig"},
		{&session.Error{Kept: "/st\xffte/file.orig"}, "", "file:///st%FFte/file.orig"},
		{&session.Error{}, "", nil},
		{&os.PathError{Op: "write", Err: syscall.ENOSPC}, "NOSPACE", nil},
		{&os.PathError{Op: "write", Err: syscall.EIO}, "EIO", nil},
		{context.DeadlineExceeded, "TIMEOUT", nil},
		{context.Canceled, "CANCELED", nil},
	}
	for _, c := range cases {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			answer(ipc.NewConnWriter(server), ipc.Request{ID: 1}, nil, c.err)
		}()
		var got struct{ Result map[string]any }
		require.NoError(t, json.NewDecoder(client).Decode(&got))
		assert.Equal(t, false, got.Result["ok"])
		assert.Equal(t, c.kept, got.Result["kept"])
		if c.code != "" {
			assert.Equal(t, c.code, got.Result["code"], c.err.Error())
		}
	}
}

func TestARebuiltFileIsReloadedOverTheSocket(t *testing.T) {
	b := startBackend(t)
	disk := events(t, b, "disk")
	opened := openFixture(t, b, pdftest.Text(5))
	id, path := opened["docId"], opened["path"].(string)
	call(t, b, "position.set", map[string]any{"docId": id, "page": pageID(opened, 2), "y": 120.0, "zoom": 1.5})
	assert.Equal(t, "SAME", call(t, b, "doc.reload", map[string]any{"docId": id, "baseRev": 1})["code"])
	assert.Equal(t, "INVALID", call(t, b, "doc.reload", map[string]any{"docId": id})["code"])

	require.NoError(t, os.WriteFile(path, pdftest.Text(4), 0o600))
	assert.Equal(t, map[string]any{"docId": id}, next(t, disk))
	reloaded := ok(t, b, "doc.reload", map[string]any{"docId": id, "baseRev": 1})
	assert.Equal(t, id, reloaded["replaces"])
	assert.Equal(t, path, reloaded["path"])
	assert.Equal(t, "browse", reloaded["mode"])
	assert.Len(t, reloaded["pages"], 4)
	assert.Equal(t, map[string]any{"page": pageID(reloaded, 2), "y": 120.0, "zoom": 1.5}, reloaded["position"])
	ok(t, b, "doc.close", map[string]any{"docId": id})

	// The watch stays with the folder that is moved away.
	dir := filepath.Dir(path)
	require.NoError(t, os.Rename(dir, dir+".old"))
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(path, pdftest.Text(1), 0o600))
	ok(t, b, "ui.focused", map[string]any{})
	assert.Equal(t, map[string]any{"docId": reloaded["docId"]}, next(t, disk))
}
