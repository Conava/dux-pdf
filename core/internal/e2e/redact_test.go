package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// secrets are what the marks below cover in Personal.
var secrets = []string{"Oduya", "0151 496 0372"}

// area is a mark over a rectangle of a page, in points from its top left corner.
func area(page string, left, top, right, bottom float64) map[string]any {
	return map[string]any{"type": "annot.add", "annots": []any{map[string]any{"page": page, "kind": "redact",
		"quads": []any{[]float64{left, top, right, top, left, bottom, right, bottom}}}}}
}

// markPersonal marks the name on both pages, the telephone number, the drawing and a part of the pattern.
func (a *app) markPersonal(d *document) {
	a.t.Helper()
	at := func(x, y float64) map[string]any { return map[string]any{"page": d.pages[0], "x": x, "y": y} }
	a.change(d, "text.markup", map[string]any{"kind": "redact", "from": at(61, 138), "to": at(300, 138), "unit": "line"})
	a.edit(d, area(d.pages[0], 55, 108, 320, 126))
	a.edit(d, area(d.pages[0], 55, 255, 300, 330))
	a.edit(d, area(d.pages[1], 55, 108, 320, 126))
	a.edit(d, area(d.pages[1], 55, 255, 250, 330))
}

func (a *app) marks(d *document) (count int) {
	a.t.Helper()
	for _, page := range d.pages {
		info := a.must("page.info", map[string]any{"docId": d.id, "page": page})
		for _, item := range info["annots"].([]any) {
			if item.(map[string]any)["kind"] == "redact" {
				count++
			}
		}
	}
	return count
}

// apply checks and applies the marks, and tells which pages became pictures.
func (a *app) apply(d *document) []any {
	a.t.Helper()
	checked := a.must("redact.check", map[string]any{"docId": d.id})
	require.Equal(a.t, d.rev, checked["rev"])
	pictures := []any{}
	for _, item := range checked["pages"].([]any) {
		if page := item.(map[string]any); page["picture"] == true {
			pictures = append(pictures, page["page"])
		}
	}
	a.edit(d, map[string]any{"type": "redact.apply", "picture": pictures})
	return pictures
}

func poppler(t *testing.T, program string, args ...string) string {
	t.Helper()
	out, err := exec.Command(pdftest.Program(t, program), args...).Output()
	require.NoError(t, err)
	return string(out)
}

// assertGone looks into the saved file with a second reader and into everything it holds.
func assertGone(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	said := poppler(t, "pdftotext", path, "-")
	for _, secret := range secrets {
		assert.NotContains(t, said, secret)
		assert.Empty(t, pdftest.Mentions(t, data, "", secret), secret)
	}
	assert.Contains(t, said, "The heating works again since Saturday.")
	assert.Contains(t, said, "The radiators are warm.")
}

func TestWhatWasRedactedIsNotInTheSavedFileAndTheOriginalStaysAsItWas(t *testing.T) {
	a := startApp(t)
	original := write(t, filepath.Join(a.root, "report.pdf"), pdftest.Personal(""))
	before, err := os.ReadFile(original)
	require.NoError(t, err)
	d := a.open(original)
	a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	a.markPersonal(d)
	require.Equal(t, 5, a.marks(d))

	assert.Equal(t, []any{d.pages[1]}, a.apply(d))
	assert.Zero(t, a.marks(d))
	assert.Equal(t, "NEEDSNAME", a.call("doc.save", map[string]any{"docId": d.id})["code"])
	suggested := filepath.Join(a.root, "report (redacted).pdf")
	saved := a.must("doc.save", map[string]any{"docId": d.id, "path": suggested})

	assert.Equal(t, true, saved["redacted"])
	assert.Equal(t, d.id, saved["replaces"])
	assert.Equal(t, false, saved["needsName"])
	assert.Equal(t, false, saved["canUndo"])
	assert.Equal(t, "NODOC", a.call("doc.save", map[string]any{"docId": d.id})["code"])
	assertGone(t, suggested)
	// one picture, the page that nothing can be taken out of
	list := strings.Split(strings.TrimSpace(poppler(t, "pdfimages", "-list", suggested)), "\n")
	require.Len(t, list, 3)
	assert.Equal(t, "2", strings.Fields(list[2])[0])
	after, err := os.ReadFile(original)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func TestMarksAreSavedAsMarksAndOnlyThat(t *testing.T) {
	a := startApp(t)
	path := write(t, filepath.Join(a.root, "report.pdf"), pdftest.Personal(""))
	d := a.open(path)
	a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	a.markPersonal(d)

	a.must("doc.save", map[string]any{"docId": d.id})
	a.must("doc.close", map[string]any{"docId": d.id})

	d = a.open(path)
	assert.Equal(t, 5, a.marks(d))
	assert.Contains(t, poppler(t, "pdftotext", path, "-"), "0151 496 0372")
}

func TestAnAppliedRedactionComesBackAfterACrashAndStillAsksForAName(t *testing.T) {
	a := startApp(t)
	path := write(t, filepath.Join(a.root, "report.pdf"), pdftest.Personal(""))
	d := a.open(path)
	a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	a.markPersonal(d)
	a.apply(d)
	// five marks and applying them
	a.kept(path, "", onDisk{changes: 6})
	a.kill()

	b := startWindow(t, a.root)
	require.Len(t, b.listed(), 1)
	back := b.must("recovery.open", map[string]any{"id": "r1"})
	assert.Equal(t, true, back["needsName"])
	d = opened(back)
	assert.Zero(t, b.marks(d))
	assert.Equal(t, "NEEDSNAME", b.call("doc.save", map[string]any{"docId": d.id})["code"])
	to := filepath.Join(a.root, "report (redacted).pdf")
	b.must("doc.save", map[string]any{"docId": d.id, "path": to})
	assertGone(t, to)
}

func TestRedactingASignedFileAsksFirst(t *testing.T) {
	a := startApp(t)
	signed, err := os.ReadFile("../pdfwrite/testdata/signed.pdf")
	require.NoError(t, err)
	d := a.open(write(t, filepath.Join(a.root, "signed.pdf"), signed))
	a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	a.edit(d, area(d.pages[0], 10, 10, 60, 60))

	apply := map[string]any{"docId": d.id, "baseRev": d.rev, "op": map[string]any{"type": "redact.apply", "picture": []any{}}}
	assert.Equal(t, "SIGNED", a.call("doc.edit", apply)["code"])
	apply["confirmSigned"] = true
	a.must("doc.edit", apply)
}
