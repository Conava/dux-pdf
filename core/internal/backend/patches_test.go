package backend

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func TestWhiteShapesWithoutACommentArePatchesAndOthersHaveTheirName(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Patches())
	shown := func() (shapes, patches []any) {
		for _, annot := range e.annots(0) {
			shapes = append(shapes, annot.(map[string]any)["shape"])
			patches = append(patches, annot.(map[string]any)["patch"] == true)
		}
		return shapes, patches
	}
	shapes, patches := shown()
	assert.Equal(t, []any{
		"Square", "Square", "Circle", "Square", "Square", "Circle", "Line", "Polygon", "PolyLine", "Stamp", nil,
	}, shapes)
	want := []any{true, true, true, false, false, false, false, false, false, false, false}
	assert.Equal(t, want, patches)

	// The second page has one annotation for each rule, the patches signed so.
	squares := 0
	for _, entry := range e.annots(1) {
		annot := entry.(map[string]any)
		author := annot["author"].(string)
		if annot["shape"] == "Square" {
			squares++
		}
		assert.Equal(t, strings.HasPrefix(author, "Patch"), annot["patch"] == true, author)
	}
	assert.Equal(t, 19, squares)

	first := e.annots(0)[0].(map[string]any)["id"]
	e.edit(map[string]any{"type": "annot.update", "id": first, "text": "A speck"})
	_, patches = shown()
	assert.Equal(t, append([]any{false}, want[1:]...), patches, "one with a comment is no patch")
}

func TestClearingLeavesPatches(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Patches())
	counts := func() any { return e.call("annots.count", nil)["counts"] }
	assert.Equal(t, map[string]any{
		e.page(0): map[string]any{"other": 7.0, "highlight": 1.0},
		e.page(1): map[string]any{"other": 17.0, "note": 1.0},
	}, counts())
	specks := [4]float64{60, 130, 230, 30}
	assert.Zero(t, e.draw(2, 0)[0].count(specks, dark))

	answer := e.change("doc.edit", map[string]any{"op": map[string]any{"type": "annot.clear"}})
	assert.EqualValues(t, 26, answer["removed"])
	assert.Equal(t, map[string]any{}, counts())
	assert.Zero(t, e.draw(2, 0)[0].count(specks, dark), "the specks stay covered")

	assert.Len(t, e.annots(1), 2)
	left := e.annots(0)
	require.Len(t, left, 3)
	e.edit(map[string]any{"type": "annot.delete", "ids": []any{left[0].(map[string]any)["id"]}})
	assert.Len(t, e.annots(0), 2)
	assert.NotZero(t, e.draw(2, 0)[0].count(specks, dark), "one patch can be deleted")
}
