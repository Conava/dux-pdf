package e2e

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

// fields returns what every field of a page has, under its name.
func (a *app) fields(d *document, page string) map[string]map[string]any {
	a.t.Helper()
	found := map[string]map[string]any{}
	for _, entry := range a.must("page.info", map[string]any{"docId": d.id, "page": page})["fields"].([]any) {
		field := entry.(map[string]any)
		found[field["name"].(string)] = field
	}
	return found
}

func (a *app) valuesAt(d *document, page, name string) any {
	a.t.Helper()
	return a.fields(d, page)[name]["values"]
}

func fill(field map[string]any, values ...string) map[string]any {
	return map[string]any{"type": "form.fill", "id": field["id"], "values": append([]string{}, values...)}
}

// openForm opens a file and waits until its form is read, which is when it has a kind.
func (a *app) openForm(path string) (*document, any) {
	a.t.Helper()
	events := a.subscribe("doc")
	result := a.must("doc.open", map[string]any{"path": path})
	d := opened(result)
	form := result["form"]
	for form == "" {
		if event := await.Next(a.t, events, "the form to be read"); event["docId"] == d.id {
			form = event["form"]
		}
	}
	return d, form
}

func TestAFilledFormComesBackAfterAKillAndIsInTheFile(t *testing.T) {
	a := startApp(t)
	path := write(t, filepath.Join(a.root, "questions.pdf"), pdftest.Questionnaire(0))
	d, _ := a.openForm(path)
	first := a.fields(d, d.pages[0])
	a.edit(d, fill(first["name"], "Ada"))
	a.edit(d, fill(first["town"], "Bonn"))
	a.edit(d, fill(first["sizes"], "S", "M"))
	assert.Equal(t, []any{"Ada"}, a.valuesAt(d, d.pages[2], "name"), "a second place changes too")
	// typed into a field that is still open
	a.must("doc.draft", map[string]any{"docId": d.id, "baseRev": d.rev, "ops": []any{fill(first["story"], "half a sentence")}})
	a.kept(path, "", onDisk{changes: 3, draft: true})
	a.kill()

	b := startWindow(t, a.root)
	d = opened(b.recover(""))
	back := b.fields(d, d.pages[0])
	assert.Equal(t, []any{"Ada"}, back["name"]["values"])
	assert.Equal(t, []any{"half a sentence"}, back["story"]["values"])
	b.must("doc.save", map[string]any{"docId": d.id})
	b.must("doc.close", map[string]any{"docId": d.id})

	d, _ = b.openForm(path)
	saved := b.fields(d, d.pages[0])
	for name, want := range map[string][]any{"name": {"Ada"}, "story": {"half a sentence"}, "town": {"Bonn"}, "sizes": {"S", "M"}} {
		assert.Equal(t, want, saved[name]["values"], name)
	}
	b.quit()
}

func TestARestrictedFormCanBeFilledInAndNothingElse(t *testing.T) {
	a := startApp(t)
	d, _ := a.openForm(write(t, filepath.Join(a.root, "restricted.pdf"), pdftest.FillingOnly()))
	a.edit(d, fill(a.fields(d, d.pages[0])["name"], "Only"))
	assert.Equal(t, []any{"Only"}, a.valuesAt(d, d.pages[0], "name"))
	answer := a.call("doc.edit", map[string]any{"docId": d.id, "baseRev": d.rev, "op": map[string]any{
		"type": "pages.rotate", "pages": []string{d.pages[0]}, "by": 90,
	}})
	assert.Equal(t, []any{false, "NOPERM"}, []any{answer["ok"], answer["code"]})
	a.change(d, "doc.undo", map[string]any{})
	assert.Equal(t, []any{}, a.valuesAt(d, d.pages[0], "name"))
	a.quit()
}

func TestAFormOfAdobesOwnFormatHasNoFields(t *testing.T) {
	a := startApp(t)
	d, form := a.openForm(write(t, filepath.Join(a.root, "adobe.pdf"), pdftest.AdobeForm()))
	require.Equal(t, "xfaOnly", form)
	assert.Equal(t, []any{}, a.must("page.info", map[string]any{"docId": d.id, "page": d.pages[0]})["fields"])
	a.quit()
}

func TestFillingAndMovingThePageAreUndoneOneByOne(t *testing.T) {
	a := startApp(t)
	d, _ := a.openForm(write(t, filepath.Join(a.root, "questions.pdf"), pdftest.Questionnaire(0)))
	page, events := d.pages[0], a.subscribe("doc")
	a.edit(d, fill(a.fields(d, page)["name"], "Ada"))
	a.pagesOf(d, events)
	a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	a.edit(d, map[string]any{"type": "pages.move", "pages": []string{page}, "before": nil})
	a.pagesOf(d, events)
	require.Equal(t, page, d.pages[2], "moved to the end")
	assert.Equal(t, []any{"Ada"}, a.valuesAt(d, page, "name"))

	a.change(d, "doc.undo", map[string]any{})
	a.pagesOf(d, events)
	require.Equal(t, page, d.pages[0])
	assert.Equal(t, []any{"Ada"}, a.valuesAt(d, page, "name"))
	a.change(d, "doc.undo", map[string]any{})
	for _, id := range d.pages {
		assert.Equal(t, []any{}, a.valuesAt(d, id, "name"))
	}
	a.quit()
}
