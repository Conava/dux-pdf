package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// copyOp is what the window sends for pages it copied or cut: their ids and how they looked then.
func copyOp(t *testing.T, after string, pages ...*doc.Page) string {
	t.Helper()
	list := make([]map[string]any, len(pages))
	for i, page := range pages {
		list[i] = map[string]any{"id": page.ID, "rev": page.Rev}
	}
	var at any
	if after != "" {
		at = after
	}
	op, err := json.Marshal(map[string]any{"type": "pages.insert", "after": at, "from": map[string]any{"kind": "pages", "pages": list}})
	require.NoError(t, err)
	return string(op)
}

func savedAnnots(t *testing.T, st *Store, path string, pages int) (all [][]engine.RawAnnot, names []string) {
	t.Helper()
	src := openedSource(t, contents(t, path), "")
	defer st.Engine.Forget(src)
	for i := range pages {
		annots := annotsOf(t, st, src, i)
		all = append(all, annots)
		for _, a := range annots {
			if a.Name != "" {
				names = append(names, a.Name)
			}
		}
	}
	return all, names
}

func unique(t *testing.T, names []string) {
	t.Helper()
	seen := map[string]bool{}
	for _, name := range names {
		assert.False(t, seen[name], "%q is used twice", name)
		seen[name] = true
	}
}

func TestACopiedPageIsAPageOfItsOwn(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Annotations(), "")
	edit(t, s, addHighlight)
	edit(t, s, rotateFirst)
	original := s.Snapshot().State.Pages[0]
	edit(t, s, copyOp(t, original.ID, original))

	state := s.Snapshot().State
	require.Len(t, state.Pages, 3)
	copied := state.Pages[1]
	assert.NotEqual(t, original.ID, copied.ID)
	assert.Equal(t, []any{original.Source, original.Index, original.Rotation}, []any{copied.Source, copied.Index, copied.Rotation})
	require.Len(t, copied.Added, 1)
	assert.NotEqual(t, original.Added[0].ID, copied.Added[0].ID)
	assert.NotEqual(t, original.Added[0].NM, copied.Added[0].NM)
	assert.Equal(t, original.Added[0].Text, copied.Added[0].Text)

	// Changing one leaves the other alone.
	edit(t, s, `{"type":"annot.delete","ids":["`+copied.Added[0].ID+`"]}`)
	assert.Len(t, s.Snapshot().State.Pages[0].Added, 1)
	_, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)

	path := save(t, s, SaveOptions{}).Path
	all, names := savedAnnots(t, st, path, 3)
	require.Len(t, all[1], len(all[0]))
	unique(t, names)
	for i := range all[0] {
		assert.Equal(t, all[0][i].Text, all[1][i].Text, "annotation %d", i)
	}
	written := openedSource(t, contents(t, path), "")
	defer st.Engine.Forget(written)
	assert.Equal(t, pictureOf(t, st, written, 0, 0), pictureOf(t, st, written, 1, 0))
	assert.Regexp(t, `Pages: +3`, poppler(t, "pdfinfo", path))
	assert.NotContains(t, poppler(t, "pdfinfo", path), "Error")

	// What was saved opens again and takes a further copy.
	again, _, err := st.Open(t.Context(), copyOf(t, path), "")
	require.NoError(t, err)
	require.NoError(t, again.SetMode(Edit))
	second := again.Snapshot().State.Pages[1]
	edit(t, again, copyOp(t, second.ID, second))
	_, names = savedAnnots(t, st, save(t, again, SaveOptions{}).Path, 4)
	unique(t, names)
}

func TestAPageIsPastedAsItWasWhenItWasCopied(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Mixed(), "")
	copied := s.Snapshot().State.Pages[0]
	edit(t, s, rotateFirst)
	edit(t, s, copyOp(t, "", copied, copied))

	pages := s.Snapshot().State.Pages
	assert.Equal(t, []int{0, 0, 1}, []int{pages[0].Rotation, pages[1].Rotation, pages[2].Rotation})
	assert.NotEqual(t, pages[0].ID, pages[1].ID)
	assert.NotEqual(t, copied.ID, pages[0].ID)

	err := tryEdit(t.Context(), s, `{"type":"pages.insert","after":null,"from":{"kind":"pages","pages":[{"id":"`+copied.ID+`","rev":999}]}}`, false)
	assert.Equal(t, doc.CodeNotFound, code(err), "a look the document never had")
}

func TestACutPageKeepsItsPlaceInLinksAndContents(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Links(), "")
	cut := s.Snapshot().State.Pages[2]
	edit(t, s, `{"type":"pages.delete","pages":["`+cut.ID+`"]}`)
	rest := s.Snapshot().State.Pages
	edit(t, s, copyOp(t, rest[len(rest)-1].ID, cut))
	state := s.Snapshot().State
	require.Len(t, state.Pages, 5)
	assert.Equal(t, cut.ID, state.Pages[4].ID, "it is the same page")

	path := save(t, s, SaveOptions{}).Path
	again, _, err := st.Open(t.Context(), copyOf(t, path), "")
	require.NoError(t, err)
	outline, err := again.Outline(t.Context())
	require.NoError(t, err)
	pages := again.Snapshot().State.Pages
	require.Len(t, outline, 4)
	assert.Equal(t, pages[4].ID, *outline[2].Page, "Section 3")
	info, err := again.PageInfo(t.Context(), pages[0].ID)
	require.NoError(t, err)
	require.NotEmpty(t, info.Links)
	assert.Equal(t, pages[4].ID, info.Links[0].Page, "the link to section 3")
}

func TestACopyKeepsItsLinks(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Links(), "")
	first := s.Snapshot().State.Pages[0]
	pages := s.Snapshot().State.Pages
	edit(t, s, copyOp(t, pages[len(pages)-1].ID, first))

	again, _, err := st.Open(t.Context(), copyOf(t, save(t, s, SaveOptions{}).Path), "")
	require.NoError(t, err)
	now := again.Snapshot().State.Pages
	for _, at := range []int{0, 5} {
		info, err := again.PageInfo(t.Context(), now[at].ID)
		require.NoError(t, err)
		require.NotEmpty(t, info.Links, "page %d", at+1)
		assert.Equal(t, now[2].ID, info.Links[0].Page, "page %d", at+1)
	}
}

func TestACopiedPageOfAnInsertedFileIsSaved(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(2), "")
	other := filepath.Join(t.TempDir(), "other.pdf")
	require.NoError(t, os.WriteFile(other, pdftest.Annotations(), 0o600))
	edit(t, s, `{"type":"pages.insert","after":"P1","from":{"kind":"file","path":"`+other+`","range":"1"}}`)
	inserted := s.Snapshot().State.Pages[2]
	edit(t, s, copyOp(t, inserted.ID, inserted))
	// The page is the only one left of its file.
	edit(t, s, `{"type":"pages.delete","pages":["`+inserted.ID+`"]}`)

	path := save(t, s, SaveOptions{}).Path
	all, names := savedAnnots(t, st, path, 3)
	assert.NotEmpty(t, all[2])
	unique(t, names)
	assert.True(t, strings.Contains(string(poppler(t, "pdftotext", path, "-")), "Reviewed page"))
}

func TestCopiesComeBackAfterACrash(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openEditing(t, st, pdftest.Annotations(), "")
	other := filepath.Join(t.TempDir(), "other.pdf")
	require.NoError(t, os.WriteFile(other, pdftest.Image(), 0o600))
	edit(t, s, `{"type":"pages.insert","after":"P1","from":{"kind":"file","path":"`+other+`"}}`)
	first := s.Snapshot().State.Pages[0]
	inserted := s.Snapshot().State.Pages[2]
	edit(t, s, addHighlight)
	edit(t, s, copyOp(t, inserted.ID, s.Snapshot().State.Pages[0], inserted))
	edit(t, s, `{"type":"pages.delete","pages":["`+first.ID+`"]}`)
	edit(t, s, copyOp(t, "", first))
	_, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	before, history := s.Snapshot(), s.history

	back, _ := cameBack(t, st, root)
	assert.Equal(t, before, back.Snapshot())
	assert.Equal(t, history, back.history)
	_, err = back.Redo(back.Snapshot().Rev)
	require.NoError(t, err)
	assert.Equal(t, first.ID, back.Snapshot().State.Pages[0].ID)
	save(t, back, SaveOptions{})
}
