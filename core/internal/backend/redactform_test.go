package backend

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

func TestRedactingAFormOverTheSocketLeavesNoValueInTheFoldersOfTheApp(t *testing.T) {
	b := startBackend(t)
	folders := []string{b.tileFolder, os.Getenv("XDG_STATE_HOME"), os.Getenv("XDG_DATA_HOME"), os.Getenv("XDG_CONFIG_HOME"), os.Getenv("XDG_RUNTIME_DIR")}
	docs := events(t, b, "doc")
	opened := openFixture(t, b, pdftest.SecretForm())
	id := opened["docId"]
	require.Equal(t, "fields", next(t, docs)["form"])
	ok(t, b, "doc.setMode", map[string]any{"docId": id, "mode": "edit"})
	fields := func(id any, page string) map[string]map[string]any {
		byName := map[string]map[string]any{}
		for _, field := range ok(t, b, "page.info", map[string]any{"docId": id, "page": page})["fields"].([]any) {
			byName[field.(map[string]any)["name"].(string)] = field.(map[string]any)
		}
		return byName
	}
	second := pageID(opened, 1)
	fill := func(name, value string) map[string]any {
		return map[string]any{"type": "form.fill", "id": fields(id, second)[name]["id"], "values": []any{value}}
	}
	edit := func(rev int, op map[string]any) {
		ok(t, b, "doc.edit", map[string]any{"docId": id, "baseRev": rev, "op": op})
	}
	edit(1, fill("name", pdftest.SecretWord+" typed"))
	ok(t, b, "doc.draft", map[string]any{"docId": id, "baseRev": 2, "ops": []any{fill("story", pdftest.SecretWord+" half typed")}})
	area := map[string]any{"page": pageID(opened, 0), "kind": "redact", "quads": [][]float64{{40, 42, 560, 42, 40, 442, 560, 442}}}
	edit(2, map[string]any{"type": "annot.add", "annots": []any{area}})

	checked := ok(t, b, "redact.check", map[string]any{"docId": id})
	assert.Equal(t, []any{7.0, 2.0}, []any{checked["fields"], checked["results"]})
	edit(3, map[string]any{"type": "redact.apply", "picture": []any{}})
	event := await.Next(t, docs, "the change")
	for event["rev"] != 4.0 {
		event = await.Next(t, docs, "the change")
	}
	assert.ElementsMatch(t, []any{pageID(opened, 0), second, pageID(opened, 2)}, event["annotPages"])
	assert.Empty(t, fields(id, pageID(opened, 0)))
	assert.Equal(t, []any{}, fields(id, second)["name"]["values"])
	choice := map[string]any{"docId": id, "id": fields(id, second)["choice"]["id"]}
	assert.Equal(t, []any{map[string]any{"export": "a", "label": "Another"}, map[string]any{"export": "b", "label": "Third"}}, ok(t, b, "form.options", choice)["options"])

	to := filepath.Join(t.TempDir(), "form (redacted).pdf")
	saved := ok(t, b, "doc.save", map[string]any{"docId": id, "path": to})
	data, err := os.ReadFile(to)
	require.NoError(t, err)
	assert.Empty(t, pdftest.Mentions(t, data, "", pdftest.SecretWord))
	ok(t, b, "doc.close", map[string]any{"docId": saved["docId"]})
	b.Close()
	for _, folder := range folders {
		for file, content := range contentsBelow(t, folder) {
			assert.False(t, readsSecret(content), file)
		}
	}
}
