package backend

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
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

// A full disk, a failing one and a save that leaves the original elsewhere can't be caused from outside.
func TestWhatFailsOnDiskReachesTheWindowWithItsCode(t *testing.T) {
	cases := []struct {
		err        error
		code, kept any
	}{
		{&session.Error{Kept: "/state/file.orig"}, "", "/state/file.orig"},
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
