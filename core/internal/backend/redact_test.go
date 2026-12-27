package backend

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

func readsSecret(text string) bool {
	return strings.Contains(text, pdftest.SecretWord) || strings.Contains(text, pdftest.SecretWord[:6])
}

func TestRedactingOverTheSocketLeavesNothingInTheFoldersOfTheApp(t *testing.T) {
	for name, over := range map[string]bool{"under a new name": false, "over the opened file": true} {
		t.Run(name, func(t *testing.T) {
			b := startPreviews(t)
			folders := []string{b.tileFolder, os.Getenv("XDG_STATE_HOME"), os.Getenv("XDG_DATA_HOME"), os.Getenv("XDG_CONFIG_HOME"), os.Getenv("XDG_RUNTIME_DIR")}
			path := writeFixture(t, "report.pdf", pdftest.PlainSecrets(""))
			made, progress := events(t, b, "previews"), events(t, b, "redact")
			wants(t, b, 1, first(path))
			picture := await.Next(t, made, "the preview")["file"].(string)
			opened := ok(t, b, "doc.open", map[string]any{"path": path})
			id := opened["docId"]
			assert.Equal(t, false, opened["needsName"])
			ok(t, b, "doc.setMode", map[string]any{"docId": id, "mode": "edit"})

			at := func(x, y float64) map[string]any { return map[string]any{"page": pageID(opened, 0), "x": x, "y": y} }
			text := map[string]any{"docId": id, "from": at(0, 0), "to": at(600, 400), "unit": "char"}
			copied := ok(t, b, "text.copy", text)["text"].(string)
			require.True(t, readsSecret(copied))
			mark := map[string]any{"docId": id, "baseRev": 1, "kind": "redact", "from": at(40, 60), "to": at(560, 360), "unit": "char"}
			marked := ok(t, b, "text.markup", mark)
			info := ok(t, b, "page.info", map[string]any{"docId": id, "page": pageID(opened, 0)})["annots"].([]any)
			mine := info[len(info)-1].(map[string]any)
			assert.Equal(t, marked["created"], []any{mine["id"]})
			assert.Equal(t, "redact", mine["kind"])
			area := map[string]any{"page": pageID(opened, 0), "kind": "redact", "quads": [][]float64{{40, 50, 560, 50, 40, 370, 560, 370}}}
			ok(t, b, "doc.edit", map[string]any{"docId": id, "baseRev": 2, "op": map[string]any{"type": "annot.add", "annots": []any{area}}})

			checked := ok(t, b, "redact.check", map[string]any{"docId": id})
			assert.Equal(t, 3.0, checked["rev"])
			assert.Equal(t, []any{map[string]any{"page": pageID(opened, 0), "picture": false}}, checked["pages"])
			assert.Equal(t, map[string]any{"properties": true, "contents": false, "attachments": 0.0, "layers": false, "layerNames": false, "scripts": false, "found": []any{}, "pages": []any{}}, checked["stays"])
			steps := func() {
				t.Helper()
				for _, step := range []string{"remove", "write", "check"} {
					assert.Equal(t, map[string]any{"docId": id, "step": step, "done": 0.0, "pages": 1.0}, await.Next(t, progress, "the progress"))
				}
			}
			steps()
			ok(t, b, "redact.stop", map[string]any{"docId": id})

			docs := events(t, b, "doc")
			ok(t, b, "doc.edit", map[string]any{"docId": id, "baseRev": 3, "op": map[string]any{"type": "redact.apply", "picture": []any{}}})
			assert.Equal(t, true, await.Next(t, docs, "the change")["needsName"])
			assert.False(t, readsSecret(ok(t, b, "text.copy", text)["text"].(string)))
			assert.Equal(t, "NEEDSNAME", call(t, b, "doc.save", map[string]any{"docId": id})["code"])

			to := path
			if !over {
				to = filepath.Join(t.TempDir(), "report (redacted).pdf")
			}
			saved := ok(t, b, "doc.save", map[string]any{"docId": id, "path": to})
			steps() // the answer to the check was called off, so the save makes the file itself
			assert.Equal(t, true, saved["redacted"])
			assert.Equal(t, id, saved["replaces"])
			assert.Equal(t, to, saved["path"])
			assert.Equal(t, "edit", saved["mode"])
			assert.Equal(t, false, saved["canUndo"])
			assert.Len(t, saved["pages"], 2)
			assert.Equal(t, "NODOC", call(t, b, "doc.undo", map[string]any{"docId": id, "baseRev": 4})["code"])
			data, err := os.ReadFile(to)
			require.NoError(t, err)
			assert.Empty(t, pdftest.Mentions(t, data, "", pdftest.SecretWord))
			if over {
				assert.NoFileExists(t, picture, "the preview of what the file was")
			}
			wants(t, b, 2, first(to))
			assert.NotEqual(t, picture, await.Next(t, made, "the new preview")["file"])

			ok(t, b, "doc.close", map[string]any{"docId": saved["docId"]})
			b.Close()
			for _, folder := range folders {
				for file, content := range contentsBelow(t, folder) {
					assert.False(t, readsSecret(content), file)
				}
			}
		})
	}
}

func contentsBelow(t *testing.T, folder string) map[string]string {
	t.Helper()
	files := map[string]string{}
	_ = filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			files[path] = string(data)
		}
		return nil
	})
	return files
}

func TestAPreviewDrawnWhileItsFileIsRedactedIsNotKept(t *testing.T) {
	b := startPreviews(t)
	path := writeFixture(t, "report.pdf", pdftest.Text(1))
	maker := previewsOf(t, b).maker
	made := events(t, b, "previews")
	open, times := maker.Open, 0
	maker.Open = func(name string) (*os.File, os.FileInfo, error) {
		file, info, err := open(name)
		if times++; times == 1 {
			// It has the old file in its hands now.
			require.NoError(t, os.Remove(path))
			require.NoError(t, os.WriteFile(path, pdftest.Text(2), 0o600))
			maker.Forget(path)
		}
		return file, info, err
	}
	wants(t, b, 1, first(path))
	event := await.Next(t, made, "the preview")
	assert.Nil(t, event["error"])
	assert.Equal(t, 2, times)
	assert.Len(t, previewFiles(t, b), 1)
}

func TestTheAnswersNameThePagesThatStillShowARedactedPicture(t *testing.T) {
	marked := func(t *testing.T, b *Backend, file []byte) (id any, pages func(...int) []any) {
		opened := ok(t, b, "doc.open", map[string]any{"path": writeFixture(t, "report.pdf", file)})
		id = opened["docId"]
		ok(t, b, "doc.setMode", map[string]any{"docId": id, "mode": "edit"})
		a := pdftest.PictureArea
		const height = 350
		area := map[string]any{"page": pageID(opened, 0), "kind": "redact", "quads": [][]float64{{a[0], height - a[3], a[2], height - a[3], a[0], height - a[1], a[2], height - a[1]}}}
		ok(t, b, "doc.edit", map[string]any{"docId": id, "baseRev": 1, "op": map[string]any{"type": "annot.add", "annots": []any{area}}})
		return id, func(list ...int) []any {
			ids := make([]any, len(list))
			for i, page := range list {
				ids[i] = pageID(opened, page)
			}
			return ids
		}
	}
	b := startBackend(t)
	startPrinter(t, &printer{})
	none := "" // a page without the picture

	id, pages := marked(t, b, pdftest.SamePicture(none, pdftest.ShowPicture, none, pdftest.ShowTwin, pdftest.CutPicture))
	assert.Equal(t, pages(1, 3), ok(t, b, "redact.check", map[string]any{"docId": id})["alsoOn"])
	id, pages = marked(t, b, pdftest.SamePicture(none, none))
	assert.Equal(t, pages(), ok(t, b, "redact.check", map[string]any{"docId": id})["alsoOn"])

	id, pages = marked(t, b, pdftest.SamePicture(none, none, pdftest.CutPicture, pdftest.CutTwin,
		pdftest.ClearPicture, pdftest.LayerPicture, pdftest.CornerPicture))
	refused := func(answer map[string]any) {
		t.Helper()
		assert.Equal(t, "REDACT", answer["code"])
		assert.Equal(t, "partlyShown", answer["reason"])
		assert.Equal(t, pages(2, 3, 4, 5, 6), answer["pages"])
		assert.Equal(t, pages(2)[0], answer["page"])
	}
	refused(call(t, b, "redact.check", map[string]any{"docId": id}))
	ok(t, b, "doc.edit", map[string]any{"docId": id, "baseRev": 2, "op": map[string]any{"type": "redact.apply", "picture": pages(0)}})
	refused(call(t, b, "doc.save", map[string]any{"docId": id, "path": filepath.Join(t.TempDir(), "redacted.pdf")}))
	refused(call(t, b, "doc.print", map[string]any{"docId": id, "page": pages(0)[0]}))
}
