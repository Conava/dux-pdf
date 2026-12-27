package e2e

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// threads returns "text -> text of what it answers" for every reply on the first page.
func (a *app) threads(d *document) []string {
	a.t.Helper()
	info := a.must("page.info", map[string]any{"docId": d.id, "page": d.pages[0]})
	texts := map[any]any{}
	for _, item := range info["annots"].([]any) {
		annot := item.(map[string]any)
		texts[annot["id"]] = annot["text"]
	}
	list := []string{}
	for _, item := range info["annots"].([]any) {
		if annot := item.(map[string]any); annot["parent"] != nil {
			list = append(list, annot["text"].(string)+" -> "+texts[annot["parent"]].(string))
		}
	}
	return list
}

func reply(d *document, parent, text string) map[string]any {
	return map[string]any{"type": "annot.add", "annots": []any{map[string]any{"page": d.pages[0], "kind": "note", "parent": parent, "text": text}}}
}

func TestAThreadOfAnotherAppIsAnsweredSavedDraftedAndDeleted(t *testing.T) {
	a := startApp(t)
	path := write(t, filepath.Join(a.root, "review.pdf"), pdftest.Review())
	d := a.open(path)
	root, note := "The log says 02:10. Which one is right?", "Ask the supplier for the service record before we send this."
	foreign := a.threads(d)
	require.Len(t, foreign, 5)

	// answered while reading
	id, _ := a.findAnnot(d, root)
	a.change(d, "doc.edit", map[string]any{"op": reply(d, id, "Attached."), "only": id})
	a.must("doc.save", map[string]any{"docId": d.id})
	a.must("doc.close", map[string]any{"docId": d.id})
	d = a.open(path)
	answered := a.threads(d)
	assert.ElementsMatch(t, append(foreign, "Attached. -> "+root), answered)

	// typed, not sent, and the app killed
	id, _ = a.findAnnot(d, root)
	a.must("doc.draft", map[string]any{"docId": d.id, "baseRev": d.rev, "ops": []any{reply(d, id, "Half an answer")}})
	a.kept(path, "", onDisk{draft: true})
	a.kill()

	b := startWindow(t, a.root)
	require.Len(t, b.listed(), 1)
	back := b.must("recovery.open", map[string]any{"id": "r1"})
	assert.Equal(t, false, back["draftLost"])
	d = opened(back)
	whole := append(answered, "Half an answer -> "+root)
	assert.ElementsMatch(t, whole, b.threads(d))

	// the comment takes its thread along, in one step
	b.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	id, _ = b.findAnnot(d, root)
	b.edit(d, map[string]any{"type": "annot.delete", "ids": []string{id}})
	assert.Equal(t, []string{"Requested. They answer in January. -> " + note}, b.threads(d))
	b.change(d, "doc.undo", map[string]any{})
	assert.ElementsMatch(t, whole, b.threads(d))
}
