package backend

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func TestFillingInOverTheSocket(t *testing.T) {
	b := startBackend(t)
	docs := events(t, b, "doc")
	opened := openFixture(t, b, pdftest.Questionnaire(0))
	id, page := opened["docId"], opened["pages"].([]any)[0].([]any)[0]
	assert.Equal(t, true, opened["canFill"])
	assert.Equal(t, "", opened["form"])
	assert.Equal(t, false, opened["calculates"])
	found := next(t, docs)
	assert.Equal(t, []any{id, "fields", false, 1.0}, []any{found["docId"], found["form"], found["calculates"], found["rev"]})

	fields := func() map[string]map[string]any {
		info := call(t, b, "page.info", map[string]any{"docId": id, "page": page})
		require.Equal(t, true, info["ok"], info)
		byName := map[string]map[string]any{}
		for _, field := range info["fields"].([]any) {
			field := field.(map[string]any)
			byName[field["name"].(string)] = field
		}
		return byName
	}
	color := fields()["color"]
	assert.Equal(t, map[string]any{
		"id": color["id"], "name": "color", "label": "color", "type": "dropdown", "rect": []any{60.0, 322.0, 200.0, 20.0}, "turns": 0.0,
		"values": []any{}, "on": "", "readOnly": false, "cut": false, "required": false, "calculated": false, "multiline": false,
		"comb": 0.0, "maxLength": 0.0, "align": 0.0, "size": 12.0, "color": "#000000", "fill": "", "editable": false, "multi": false,
		"keepsOne": false, "options": 2.0, "border": 0.0, "press": "",
	}, color)
	assert.Equal(t, 1.0, fields()["code"]["border"], "a border takes room beside the text")
	answer := call(t, b, "form.options", map[string]any{"docId": id, "id": color["id"]})
	assert.Equal(t, []any{map[string]any{"export": "r", "label": "Red"}, map[string]any{"export": "g", "label": "Green"}}, answer["options"])
	assert.Equal(t, []any{}, call(t, b, "form.options", map[string]any{"docId": id, "id": fields()["name"]["id"]})["options"])
	assert.Equal(t, "NOTFOUND", call(t, b, "form.options", map[string]any{"docId": id, "id": "p1a1"})["code"])

	fill := func(rev int, name string, values ...any) map[string]any {
		return call(t, b, "doc.edit", map[string]any{"docId": id, "baseRev": rev, "op": map[string]any{
			"type": "form.fill", "id": fields()[name]["id"], "values": append([]any{}, values...),
		}})
	}
	assert.Equal(t, map[string]any{"ok": true, "rev": 2.0, "created": []any{}, "removed": 0.0}, fill(1, "color", "g"))
	changed := next(t, docs)
	assert.Equal(t, []any{"browse", true, true, 2.0}, []any{changed["mode"], changed["dirty"], changed["canUndo"], changed["rev"]})
	assert.Equal(t, []any{page}, changed["annotPages"])
	assert.Len(t, changed["pages"], 3)
	assert.Equal(t, []any{"g"}, fields()["color"]["values"])
	assert.Equal(t, "INVALID", fill(2, "color", "blue")["code"])
	assert.Equal(t, "STALE", fill(1, "color", "r")["code"])
	require.Equal(t, true, call(t, b, "doc.undo", map[string]any{"docId": id, "baseRev": 2})["ok"])
	assert.Equal(t, []any{}, fields()["color"]["values"])
}

func TestAFormThatOnlyAdobesReaderShows(t *testing.T) {
	b := startBackend(t)
	docs := events(t, b, "doc")
	opened := openFixture(t, b, pdftest.AdobeForm())
	event := next(t, docs)
	assert.Equal(t, []any{"xfaOnly", false}, []any{event["form"], event["calculates"]})
	page := opened["pages"].([]any)[0].([]any)[0]
	assert.Equal(t, []any{}, call(t, b, "page.info", map[string]any{"docId": opened["docId"], "page": page})["fields"])
}

func TestAnInsertedFormIsTold(t *testing.T) {
	b := startBackend(t)
	docs := events(t, b, "doc")
	opened := openFixture(t, b, pdftest.Text(1))
	id := opened["docId"]
	require.Equal(t, true, call(t, b, "doc.setMode", map[string]any{"docId": id, "mode": "edit"})["ok"])
	assert.Equal(t, "", next(t, docs)["form"])
	inserted := call(t, b, "doc.edit", map[string]any{"docId": id, "baseRev": 1, "op": map[string]any{
		"type": "pages.insert", "after": nil, "from": map[string]any{"kind": "file", "path": writeFixture(t, "form.pdf", pdftest.Invoice("mine()"))},
	}})
	require.Equal(t, true, inserted["ok"], inserted)
	assert.Equal(t, 2.0, next(t, docs)["rev"])
	event := next(t, docs)
	assert.Equal(t, []any{"fields", true, 2.0}, []any{event["form"], event["calculates"], event["rev"]})
	page := inserted["created"].([]any)[0]
	assert.Len(t, call(t, b, "page.info", map[string]any{"docId": id, "page": page})["fields"], 14)
}
