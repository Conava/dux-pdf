package e2e

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

type document struct {
	id    string
	rev   float64
	pages []string
}

func opened(result map[string]any) *document {
	d := &document{id: result["docId"].(string), rev: result["rev"].(float64)}
	d.setPages(result["pages"])
	return d
}

func (d *document) setPages(list any) {
	d.pages = nil
	for _, page := range list.([]any) {
		d.pages = append(d.pages, page.([]any)[0].(string))
	}
}

func (a *app) open(path string) *document {
	a.t.Helper()
	return opened(a.must("doc.open", map[string]any{"path": path}))
}

func (a *app) change(d *document, method string, params map[string]any) map[string]any {
	a.t.Helper()
	params["docId"], params["baseRev"] = d.id, d.rev
	result := a.must(method, params)
	d.rev = result["rev"].(float64)
	return result
}

func (a *app) edit(d *document, op map[string]any) map[string]any {
	a.t.Helper()
	return a.change(d, "doc.edit", map[string]any{"op": op})
}

// No request returns the page list, so it comes from the "doc" event.
func (a *app) pagesOf(d *document, events <-chan map[string]any) {
	a.t.Helper()
	for {
		event := await.Next(a.t, events, fmt.Sprintf("the pages of revision %v", d.rev))
		if event["docId"] == d.id && event["rev"] == d.rev && event["pages"] != nil {
			d.setPages(event["pages"])
			return
		}
	}
}

type content struct {
	Sizes  [][2]float64
	Annots [][]map[string]any
	Text   string
	Meta   any
	Looks  []string
}

func (a *app) content(d *document, path string) content {
	a.t.Helper()
	var c content
	for _, page := range d.pages {
		info := a.must("page.info", map[string]any{"docId": d.id, "page": page})
		annots, places := []map[string]any{}, map[any]int{}
		for i, item := range info["annots"].([]any) {
			annot := item.(map[string]any)
			places[annot["id"]] = i
			// What a reply answers, without the id, which each opening gives anew.
			if parent, ok := annot["parent"]; ok {
				annot["parent"] = places[parent]
			}
			delete(annot, "id")
			delete(annot, "page")
			annots = append(annots, rounded(annot).(map[string]any))
		}
		c.Annots = append(c.Annots, annots)
	}
	c.Text = a.must("text.copy", map[string]any{"docId": d.id, "all": true})["text"].(string)
	c.Meta = a.must("doc.properties", map[string]any{"docId": d.id})["meta"]
	for _, size := range a.must("doc.open", map[string]any{"path": path})["pages"].([]any) {
		page := size.([]any)
		c.Sizes = append(c.Sizes, [2]float64{math.Round(page[1].(float64)), math.Round(page[2].(float64))})
	}
	c.Looks = popplerLooks(a.t, path)
	return c
}

func rounded(value any) any {
	switch v := value.(type) {
	case float64:
		return math.Round(v*10) / 10
	case []any:
		for i := range v {
			v[i] = rounded(v[i])
		}
	case map[string]any:
		for k := range v {
			v[k] = rounded(v[k])
		}
	}
	return value
}

func popplerLooks(t *testing.T, path string) []string {
	t.Helper()
	dir := t.TempDir()
	out, err := exec.Command(pdftest.Program(t, "pdftoppm"), "-r", "40", path, filepath.Join(dir, "p")).CombinedOutput()
	require.NoError(t, err, "%s", out)
	files, err := filepath.Glob(filepath.Join(dir, "p-*"))
	require.NoError(t, err)
	var looks []string
	for _, file := range files {
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		sum := sha256.Sum256(data)
		looks = append(looks, string(sum[:8]))
	}
	require.NotEmpty(t, looks)
	return looks
}

func picture(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 300, 200))
	for y := range 200 {
		for x := range 300 {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	var out bytes.Buffer
	require.NoError(t, png.Encode(&out, img))
	return out.Bytes()
}

func write(t *testing.T, path string, data []byte) string {
	t.Helper()
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

func (a *app) findAnnot(d *document, text string) (string, map[string]any) {
	a.t.Helper()
	for _, page := range d.pages {
		info := a.must("page.info", map[string]any{"docId": d.id, "page": page})
		for _, item := range info["annots"].([]any) {
			if annot := item.(map[string]any); annot["text"] == text {
				return annot["id"].(string), annot
			}
		}
	}
	a.t.Fatalf("no annotation with the comment %q", text)
	return "", nil
}

func TestUndoingEverythingAfterSaveAsBringsTheFirstDocumentBack(t *testing.T) {
	a := startApp(t)
	docs := a.subscribe("doc")
	dir := t.TempDir()
	original := write(t, filepath.Join(dir, "review.pdf"), pdftest.Annotations())
	extra := write(t, filepath.Join(dir, "extra.pdf"), pdftest.Text(3))
	image := write(t, filepath.Join(dir, "figure.png"), picture(t))
	firstPath, secondPath := filepath.Join(dir, "first.pdf"), filepath.Join(dir, "second.pdf")

	d := a.open(original)
	at := func(x float64) map[string]any { return map[string]any{"page": d.pages[0], "x": x, "y": 138.0} }
	a.change(d, "text.markup", map[string]any{
		"kind": "highlight", "color": "#33cc66", "from": at(62), "to": at(200), "unit": "word",
	})
	a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	a.edit(d, map[string]any{"type": "annot.add", "annots": []any{map[string]any{
		"page": d.pages[0], "kind": "note", "rect": []float64{450, 100, 20, 20}, "color": "#ffcc00", "text": "Own note",
	}}})
	a.edit(d, map[string]any{"type": "pages.insert", "after": d.pages[1], "from": map[string]any{"kind": "file", "path": extra}})
	a.pagesOf(d, docs)
	require.Len(t, d.pages, 5)
	a.edit(d, map[string]any{"type": "pages.delete", "pages": []string{d.pages[2]}})
	a.pagesOf(d, docs)
	require.Len(t, d.pages, 4)
	a.edit(d, map[string]any{"type": "pages.move", "pages": []string{d.pages[3]}, "before": d.pages[1]})
	a.pagesOf(d, docs)
	a.must("doc.save", map[string]any{"docId": d.id, "path": firstPath})
	a.must("doc.close", map[string]any{"docId": d.id})
	originalBytes, err := os.ReadFile(original)
	require.NoError(t, err)
	assert.Equal(t, pdftest.Annotations(), originalBytes, "saving under a new name changed the original")

	d = a.open(firstPath)
	require.Len(t, d.pages, 4)
	_, note := a.findAnnot(d, "Own note")
	assert.Equal(t, false, note["foreign"])
	first := a.content(d, firstPath)
	assert.Contains(t, first.Text, "Chapter 3")
	assert.NotContains(t, first.Text, "Chapter 1", "the deleted page is back")
	assert.NotContains(t, pdftotext(t, firstPath), "Chapter 1")
	firstBytes, err := os.ReadFile(firstPath)
	require.NoError(t, err)

	a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	foreign, annot := a.findAnnot(d, "Check this line")
	require.Equal(t, true, annot["foreign"])
	a.edit(d, map[string]any{"type": "annot.update", "id": foreign, "text": "Checked against the figure"})
	a.edit(d, map[string]any{"type": "pages.insert", "after": d.pages[0], "from": map[string]any{"kind": "file", "path": image}})
	a.pagesOf(d, docs)
	require.Len(t, d.pages, 5)
	a.must("doc.save", map[string]any{"docId": d.id, "path": secondPath})

	changed := a.content(d, secondPath)
	require.NotEqual(t, first, changed, "the comparison sees no difference between the two files")
	require.Len(t, changed.Looks, 5)

	steps := 0
	for ; steps < 20; steps++ {
		result := a.call("doc.undo", map[string]any{"docId": d.id, "baseRev": d.rev})
		if result["ok"] != true {
			assert.Equal(t, "INVALID", result["code"])
			break
		}
		d.rev = result["rev"].(float64)
	}
	assert.Equal(t, 2, steps)
	a.must("doc.save", map[string]any{"docId": d.id})
	a.must("doc.close", map[string]any{"docId": d.id})

	d = a.open(secondPath)
	back := a.content(d, secondPath)
	wanted, err := json.MarshalIndent(first, "", " ")
	require.NoError(t, err)
	got, err := json.MarshalIndent(back, "", " ")
	require.NoError(t, err)
	assert.Equal(t, string(wanted), string(got))
	left, err := os.ReadFile(firstPath)
	require.NoError(t, err)
	assert.Equal(t, firstBytes, left, "saving the second file changed the first")
	a.quit()
}

func pdftotext(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command(pdftest.Program(t, "pdftotext"), path, "-").Output()
	require.NoError(t, err)
	return string(out)
}
