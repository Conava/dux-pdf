package backend

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
	"github.com/Conava/dux-pdf/core/internal/windows"
)

// anotherWindow stands for a second window of the app: it says what it was asked.
func anotherWindow(t *testing.T, b *Backend) <-chan string {
	t.Helper()
	usual := windows.Patience
	windows.Patience = func(string) time.Duration { return time.Hour }
	t.Cleanup(func() { windows.Patience = usual })
	listener, err := net.Listen("unix", filepath.Join(filepath.Dir(b.SocketPath()), "dpdf-999999.sock"))
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })
	asked := make(chan string, 8)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("{}\n"))
			var request ipc.Request
			line, err := bufio.NewReader(conn).ReadBytes('\n')
			if err == nil && json.Unmarshal(line, &request) == nil {
				asked <- request.Method
				_, _ = conn.Write([]byte(`{"id":1,"result":{"ok":true}}` + "\n"))
			}
			conn.Close()
		}
	}()
	return asked
}

func saveRedacted(t *testing.T, b *Backend, path string) {
	t.Helper()
	opened := ok(t, b, "doc.open", map[string]any{"path": path})
	id := opened["docId"]
	ok(t, b, "doc.setMode", map[string]any{"docId": id, "mode": "edit"})
	area := map[string]any{"page": pageID(opened, 0), "kind": "redact", "quads": [][]float64{{40, 50, 560, 50, 40, 370, 560, 370}}}
	ok(t, b, "doc.edit", map[string]any{"docId": id, "baseRev": 1, "op": map[string]any{"type": "annot.add", "annots": []any{area}}})
	ok(t, b, "doc.edit", map[string]any{"docId": id, "baseRev": 2, "op": map[string]any{"type": "redact.apply", "picture": []any{}}})
	ok(t, b, "doc.save", map[string]any{"docId": id, "path": path})
}

// The same file can be a recent one under another name, so no preview at all survives.
func TestSavingARedactedFileDropsItsPreviewUnderAnyName(t *testing.T) {
	b := startPreviews(t)
	other := anotherWindow(t, b)
	path := writeFixture(t, "report.pdf", pdftest.PlainSecrets(""))
	link := filepath.Join(t.TempDir(), "link.pdf")
	require.NoError(t, os.Symlink(path, link))
	made := events(t, b, "previews")
	wants(t, b, 1, first(link))
	picture := await.Next(t, made, "the preview")["file"].(string)

	saveRedacted(t, b, path)

	assert.NoFileExists(t, picture, "the preview of what the file was")
	assert.Equal(t, map[string]any{"forgotten": true}, await.Next(t, made, "what the window is told"))
	assert.Equal(t, "preview.forget", await.Next(t, other, "what the other window is told"))
}

func TestAWindowToldToForgetDropsItsPreviews(t *testing.T) {
	b := startPreviews(t)
	path := writeFixture(t, "report.pdf", pdftest.Text(1))
	made := events(t, b, "previews")
	wants(t, b, 1, first(path))
	picture := await.Next(t, made, "the preview")["file"].(string)

	ok(t, b, "preview.forget", nil)

	assert.NoFileExists(t, picture)
	assert.Equal(t, map[string]any{"forgotten": true}, await.Next(t, made, "what the window is told"))
	assert.Empty(t, previewFiles(t, b))
}
