package backend

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

type changedPlace struct {
	page string
	rect []float64 // rounded, nil for the whole page
}

func placesOf(t *testing.T, answer map[string]any) []changedPlace {
	t.Helper()
	list, ok := answer["places"].([]any)
	require.True(t, ok, "an answer lists places even when there are none: %v", answer)
	places := []changedPlace{}
	for _, item := range list {
		item := item.(map[string]any)
		place := changedPlace{page: item["page"].(string)}
		if rect, known := item["rect"].([]any); known {
			for _, number := range rect {
				place.rect = append(place.rect, float64(int(number.(float64)+0.5)))
			}
		}
		places = append(places, place)
	}
	return places
}

// annot is the first one on page 1 whose entry has that value.
func (e *editor) annot(entry, value string) any {
	e.t.Helper()
	for _, annot := range e.annots(0) {
		if annot.(map[string]any)[entry] == value {
			return annot.(map[string]any)["id"]
		}
	}
	require.Fail(e.t, "no such annotation", value)
	return nil
}

func (e *editor) fill(field, value string) {
	e.t.Helper()
	e.follow() // the form was read
	for _, item := range e.call("page.info", map[string]any{"page": e.page(0)})["fields"].([]any) {
		if item := item.(map[string]any); item["name"] == field {
			e.edit(map[string]any{"type": "form.fill", "id": item["id"], "values": []any{value}})
			return
		}
	}
	require.Fail(e.t, "no such field", field)
}

func highlightAt(page string, x, y, w, h float64) map[string]any {
	return map[string]any{"page": page, "kind": "highlight", "color": "#ffee00", "quads": []any{[]any{x, y, x + w, y, x, y + h, x + w, y + h}}}
}

func TestUndoAndRedoSayWhereTheirChangeIs(t *testing.T) {
	whole := func(pages ...string) []changedPlace {
		places := []changedPlace{}
		for _, page := range pages {
			places = append(places, changedPlace{page: page})
		}
		return places
	}
	at := func(page string, rect ...float64) changedPlace { return changedPlace{page, rect} }
	tests := []struct {
		name string
		file []byte
		// change makes one step on pages p
		change     func(e *editor, p []string)
		undo, redo func(p []string, created []any) []changedPlace
	}{
		{
			"annotations on two pages", pdftest.Text(4),
			func(e *editor, p []string) {
				e.edit(map[string]any{"type": "annot.add", "annots": []any{highlightAt(p[1], 60, 700, 90, 12), highlightAt(p[2], 60, 50, 30, 12)}})
			},
			func(p []string, _ []any) []changedPlace {
				return []changedPlace{at(p[1], 60, 700, 90, 12), at(p[2], 60, 50, 30, 12)}
			}, nil,
		},
		{
			"an annotation on a turned page", pdftest.Mixed(),
			func(e *editor, p []string) {
				e.edit(map[string]any{"type": "annot.add", "annots": []any{highlightAt(p[8], 40, 300, 90, 12)}})
			},
			func(p []string, _ []any) []changedPlace { return []changedPlace{at(p[8], 40, 300, 90, 12)} }, nil,
		},
		{
			"a deleted annotation of the file", pdftest.Annotations(),
			func(e *editor, p []string) {
				e.edit(map[string]any{"type": "annot.delete", "ids": []any{e.annot("kind", "note")}})
			},
			func(p []string, _ []any) []changedPlace { return []changedPlace{at(p[0], 400, 132, 20, 20)} }, nil,
		},
		{
			"a moved annotation, first where it is now", pdftest.Annotations(),
			func(e *editor, p []string) {
				e.edit(map[string]any{"type": "annot.update", "id": e.annot("kind", "note"), "move": []any{0, 200}})
			},
			func(p []string, _ []any) []changedPlace {
				return []changedPlace{at(p[0], 400, 132, 20, 20), at(p[0], 400, 332, 20, 20)}
			},
			func(p []string, _ []any) []changedPlace {
				return []changedPlace{at(p[0], 400, 332, 20, 20), at(p[0], 400, 132, 20, 20)}
			},
		},
		{
			"a comment", pdftest.Annotations(),
			func(e *editor, p []string) {
				e.edit(map[string]any{"type": "annot.update", "id": e.annot("kind", "note"), "text": "Changed"})
			},
			func(p []string, _ []any) []changedPlace { return []changedPlace{at(p[0], 400, 132, 20, 20)} }, nil,
		},
		{
			"an answer to an answer in the file, which shows with the comment", pdftest.Threads(),
			func(e *editor, _ []string) {
				e.edit(map[string]any{"type": "annot.delete", "ids": []any{e.annot("text", "Thanks")}})
			},
			func(p []string, _ []any) []changedPlace { return []changedPlace{at(p[0], 58, 128, 242, 18)} }, nil,
		},
		{
			"a reply to a comment that was moved", pdftest.Text(1),
			func(e *editor, p []string) {
				note := e.edit(map[string]any{"type": "annot.add", "annots": []any{map[string]any{
					"page": p[0], "kind": "note", "color": "#ffd54a", "rect": []any{60, 60, 20, 20}, "text": "Comment",
				}}})[0]
				reply := e.edit(map[string]any{"type": "annot.add", "annots": []any{map[string]any{
					"page": p[0], "kind": "note", "parent": note, "text": "Reply",
				}}})[0]
				e.edit(map[string]any{"type": "annot.update", "id": note, "move": []any{0, 700}})
				e.edit(map[string]any{"type": "annot.update", "id": reply, "text": "Changed"})
			},
			func(p []string, _ []any) []changedPlace { return []changedPlace{at(p[0], 60, 760, 20, 20)} }, nil,
		},
		{
			"a field with places on three pages", pdftest.Questionnaire(0),
			func(e *editor, _ []string) { e.fill("name", "Ada") },
			func(p []string, _ []any) []changedPlace {
				return []changedPlace{at(p[0], 60, 82, 200, 20), at(p[1], 60, 82, 200, 20), at(p[2], 60, 82, 200, 20)}
			}, nil,
		},
		{
			"a checkbox that looks as the file has it", pdftest.Questionnaire(0),
			func(e *editor, _ []string) { e.fill("ticked", "Yes") },
			func(p []string, _ []any) []changedPlace { return []changedPlace{at(p[0], 60, 242, 20, 20)} }, nil,
		},
		{
			"a redacted area", pdftest.Text(2),
			func(e *editor, p []string) {
				e.edit(map[string]any{"type": "annot.add", "annots": []any{map[string]any{
					"page": p[1], "kind": "redact", "quads": []any{[]any{60, 100, 260, 100, 60, 130, 260, 130}},
				}}})
				e.edit(map[string]any{"type": "redact.apply", "picture": []any{}})
			},
			func(p []string, _ []any) []changedPlace { return []changedPlace{at(p[1], 60, 100, 200, 30)} }, nil,
		},
		{
			"turned pages", pdftest.Text(4),
			func(e *editor, p []string) {
				e.edit(map[string]any{"type": "pages.rotate", "pages": []any{p[1], p[3]}, "by": 90})
			},
			func(p []string, _ []any) []changedPlace { return whole(p[1], p[3]) }, nil,
		},
		{
			"a moved page", pdftest.Text(4),
			func(e *editor, p []string) {
				e.edit(map[string]any{"type": "pages.move", "pages": []any{p[3]}, "before": p[0]})
			},
			func(p []string, _ []any) []changedPlace { return whole(p[3]) }, nil,
		},
		{
			"deleted pages, which leave the pages around them", pdftest.Text(5),
			func(e *editor, p []string) {
				e.edit(map[string]any{"type": "pages.delete", "pages": []any{p[1], p[2], p[4]}})
			},
			func(p []string, _ []any) []changedPlace { return whole(p[1], p[2], p[4]) },
			func(p []string, _ []any) []changedPlace { return whole(p[3], p[0], p[3]) },
		},
		{
			"an inserted page, which leaves the pages around it", pdftest.Text(3),
			func(e *editor, p []string) { e.insert(p[0], map[string]any{"kind": "blank"}) },
			func(p []string, _ []any) []changedPlace { return whole(p[1], p[0]) },
			func(_ []string, created []any) []changedPlace { return whole(created[0].(string)) },
		},
		{
			"a page inserted at the start", pdftest.Text(2),
			func(e *editor, p []string) { e.insert(nil, map[string]any{"kind": "blank"}) },
			func(p []string, _ []any) []changedPlace { return whole(p[0]) },
			func(_ []string, created []any) []changedPlace { return whole(created[0].(string)) },
		},
		{
			"properties, which are nowhere", pdftest.Text(2),
			func(e *editor, p []string) { e.edit(map[string]any{"type": "meta.set", "title": "Changed"}) },
			func([]string, []any) []changedPlace { return whole() }, nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := edited(t, startBackend(t), tt.file)
			pages := make([]string, len(e.pages))
			for i := range pages {
				pages[i] = e.page(i)
			}
			tt.change(e, pages)
			var created []any
			for i := range e.pages {
				if id := e.page(i); !slices.Contains(pages, id) {
					created = append(created, id)
				}
			}
			if tt.redo == nil {
				tt.redo = tt.undo
			}
			for range 2 {
				assert.Equal(t, tt.undo(pages, created), placesOf(t, e.change("doc.undo", nil)), "undo")
				assert.Equal(t, tt.redo(pages, created), placesOf(t, e.change("doc.redo", nil)), "redo")
			}
		})
	}
}

func TestEachOfSeveralStepsHasItsOwnPlace(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Text(3))
	pages := []string{e.page(0), e.page(1), e.page(2)}
	for _, page := range pages {
		e.edit(map[string]any{"type": "annot.add", "annots": []any{highlightAt(page, 60, 100, 90, 12)}})
	}
	var undone, redone []string
	for range pages {
		undone = append(undone, placesOf(t, e.change("doc.undo", nil))[0].page)
	}
	for range pages {
		redone = append(redone, placesOf(t, e.change("doc.redo", nil))[0].page)
	}
	assert.Equal(t, []string{pages[2], pages[1], pages[0]}, undone)
	assert.Equal(t, pages, redone)
}
