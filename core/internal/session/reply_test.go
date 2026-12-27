package session

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func listed(t *testing.T, s *Session, page int) []Annot {
	t.Helper()
	info, err := s.PageInfo(t.Context(), s.Snapshot().State.Pages[page].ID)
	require.NoError(t, err)
	return info.Annots
}

// threads names each listed annotation by its text, followed by the text of what it answers.
func threads(annots []Annot) []string {
	texts := map[string]string{}
	for _, a := range annots {
		texts[a.ID] = a.Text
	}
	list := make([]string, len(annots))
	for i, a := range annots {
		list[i] = a.Text
		if a.Parent != "" {
			list[i] += " -> " + texts[a.Parent]
		}
	}
	return list
}

func textsOf(annots []Annot) map[string]string {
	ids := map[string]string{}
	for _, a := range annots {
		ids[a.Text] = a.ID
	}
	return ids
}

func answer(t *testing.T, s *Session, parent, text string) string {
	t.Helper()
	result, err := s.Edit(t.Context(), Mutation{BaseRev: s.Snapshot().Rev, Only: parent}, replyOp(t, s, parent, text))
	require.NoError(t, err)
	require.Len(t, result.Created, 1)
	return result.Created[0]
}

func replyOp(t *testing.T, s *Session, parent, text string) []byte {
	t.Helper()
	page := ""
	for _, p := range s.Snapshot().State.Pages {
		if slices.ContainsFunc(listed(t, s, slices.Index(s.Snapshot().State.Pages, p)), func(a Annot) bool { return a.ID == parent }) {
			page = p.ID
		}
	}
	require.NotEmpty(t, page, "no annotation %s", parent)
	return fmt.Appendf(nil, `{"type":"annot.add","annots":[{"page":%q,"kind":"note","parent":%q,"text":%q}]}`, page, parent, text)
}

func TestTheThreadsOfAnotherAppAreListedWithTheirStatus(t *testing.T) {
	st := saveStore(t)
	s := openData(t, st, pdftest.Threads())
	annots := listed(t, s, 0)
	assert.Equal(t, []string{
		"Is this right?", "I agree -> Is this right?", "Accepted set by Eve -> Is this right?", "Thanks -> I agree", "",
		"Loop, one", "Loop, two", "Answers a popup", "Answers nothing",
	}, threads(annots))
	state := annots[2]
	assert.Equal(t, [2]string{"Accepted", "Review"}, [2]string{state.State, state.StateModel})
	assert.Equal(t, doc.Can{Comment: true, Delete: true}, annots[1].Can)
	assert.Empty(t, annots[0].Parent)

	counts, err := s.CountAnnots(t.Context())
	require.NoError(t, err)
	page := s.Snapshot().State.Pages[0].ID
	assert.Equal(t, map[doc.Kind]int{doc.Highlight: 1, doc.Note: 4, doc.Other: 1}, counts[page])
}

// The replies of the fixture have a red drawing at this place, which no app shows.
func TestRepliesAreNotDrawnOnThePage(t *testing.T) {
	st := saveStore(t)
	s := openData(t, st, pdftest.Threads())
	require.NoError(t, s.SetMode(Edit))
	red := func() int {
		picture, count := firstPage(t, st, s), 0
		for i := 0; i < len(picture); i += 4 {
			if picture[i+2] > 200 && picture[i+1] < 60 && picture[i] < 60 {
				count++
			}
		}
		return count
	}
	assert.Positive(t, red(), "the single notes there are drawn")
	// the first of the loop takes the second along
	edit(t, s, `{"type":"annot.delete","ids":["P0a6","P0a8","P0a9"]}`)
	assert.Zero(t, red())
}

func TestRepliesSavedAndOpenedAgainAreTheSameThread(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Threads(), "")
	edit(t, s, addHighlight)
	added := listed(t, s, 0)[len(listed(t, s, 0))-1].ID
	mine := answer(t, s, added, "First of mine")
	answer(t, s, mine, "Second of mine")
	answer(t, s, textsOf(listed(t, s, 0))["Is this right?"], "Yes, Grüße")
	expected := threads(listed(t, s, 0))
	assert.Contains(t, expected, "Second of mine -> First of mine")

	path := save(t, s, SaveOptions{}).Path
	again := openCopy(t, st, path)
	assert.Equal(t, expected, threads(listed(t, again, 0)))
	assert.NotContains(t, poppler(t, "pdfinfo", path), "Error")

	ctx, _ := parsed(t, contents(t, path), "")
	_, list := annotList(t, ctx, 1)
	byText, numbers := map[string]types.Dict{}, map[string]int{}
	for _, entry := range list {
		d, err := ctx.DereferenceDict(entry)
		require.NoError(t, err)
		value, err := ctx.DereferenceStringOrHexLiteral(d["Contents"], model.V10, nil)
		require.NoError(t, err)
		byText[value] = d
		if ref, ok := entry.(types.IndirectRef); ok {
			numbers[value] = ref.ObjectNumber.Value()
		}
	}
	for text, parent := range map[string]string{
		"First of mine": "why?", "Second of mine": "First of mine", "Yes, Grüße": "Is this right?",
	} {
		reply := byText[text]
		require.NotNil(t, reply, text)
		assert.Equal(t, types.Name("Text"), reply["Subtype"], text)
		assert.Equal(t, types.Integer(30), reply["F"], text)
		assert.Equal(t, types.Name("R"), reply["RT"], text)
		assert.Equal(t, byText[parent]["Rect"], reply["Rect"], text)
		for _, key := range []string{"NM", "T", "CreationDate", "M"} {
			assert.Contains(t, reply, key, text)
		}
		ref, ok := reply["IRT"].(types.IndirectRef)
		require.True(t, ok, text)
		assert.Equal(t, numbers[parent], ref.ObjectNumber.Value(), text)
	}
}

func TestACommentInTheListItselfCanBeAnswered(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.DirectComment(), "")
	answer(t, s, listed(t, s, 0)[0].ID, "Answered")
	path := save(t, s, SaveOptions{}).Path
	assert.Equal(t, []string{"In the list", "Answered -> In the list"}, threads(listed(t, openCopy(t, st, path), 0)))
}

func TestDeletingACommentTakesItsThreadInOneStep(t *testing.T) {
	for name, comment := range map[string]string{"of the file": "Is this right?", "added": "why?"} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, pdftest.Threads(), "")
			edit(t, s, addHighlight)
			first := answer(t, s, textsOf(listed(t, s, 0))[comment], "mine")
			answer(t, s, first, "and more")
			before := listed(t, s, 0)

			edit(t, s, `{"type":"annot.delete","ids":["`+textsOf(before)[comment]+`"]}`)
			for _, text := range threads(listed(t, s, 0)) {
				assert.NotContains(t, text, comment)
				assert.NotContains(t, []string{"mine", "and more -> mine"}, text)
			}
			path := save(t, s, SaveOptions{}).Path
			assert.Equal(t, threads(listed(t, s, 0)), threads(listed(t, openCopy(t, st, path), 0)))
			_, err := s.Undo(s.Snapshot().Rev)
			require.NoError(t, err)
			assert.Equal(t, before, listed(t, s, 0))
		})
	}
}

func TestACopiedPageHasAThreadOfItsOwn(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Threads(), "")
	answer(t, s, textsOf(listed(t, s, 0))["Is this right?"], "to the file's")
	edit(t, s, addHighlight)
	answer(t, s, textsOf(listed(t, s, 0))["why?"], "to the added one")
	// an edited reply of the file is kept with what it answers
	edit(t, s, `{"type":"annot.update","id":"`+textsOf(listed(t, s, 0))["I agree"]+`","text":"I agree now"}`)
	expected := threads(listed(t, s, 0))
	source := s.Snapshot().State.Pages[0]
	_, err := s.Edit(t.Context(), Mutation{BaseRev: s.Snapshot().Rev}, []byte(copyOp(t, source.ID, source)))
	require.NoError(t, err)

	copied := s.Snapshot().State.Pages[1].ID
	for _, a := range listed(t, s, 1) {
		assert.True(t, a.Parent == "" || strings.HasPrefix(a.Parent, copied) ||
			slices.ContainsFunc(listed(t, s, 1), func(b Annot) bool { return b.ID == a.Parent }), "%q belongs to the other page", a.Text)
	}
	assert.Equal(t, expected, threads(listed(t, s, 1)))

	// deleting on the copy leaves the original
	edit(t, s, `{"type":"annot.delete","ids":["`+textsOf(listed(t, s, 1))["why?"]+`"]}`)
	assert.Equal(t, expected, threads(listed(t, s, 0)))
	_, err = s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)

	path := save(t, s, SaveOptions{}).Path
	again := openCopy(t, st, path)
	assert.ElementsMatch(t, expected, threads(listed(t, again, 0)))
	assert.ElementsMatch(t, expected, threads(listed(t, again, 1)))
}

func TestRepliesNotYetSavedComeBackAfterACrash(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openEditing(t, st, pdftest.Threads(), "")
	answer(t, s, textsOf(listed(t, s, 0))["Is this right?"], "kept")
	answer(t, s, textsOf(listed(t, s, 0))["kept"], "kept too")
	page := s.Snapshot().State.Pages[0].ID
	require.NoError(t, s.Draft(s.Snapshot().Rev, []jsontext.Value{replyOp(t, s, textsOf(listed(t, s, 0))["kept too"], "still typing")}))
	expected := threads(listed(t, s, 0))

	s, lost := cameBack(t, st, root)
	assert.False(t, lost)
	assert.Equal(t, page, s.Snapshot().State.Pages[0].ID)
	assert.Equal(t, append(expected, "still typing -> kept too"), threads(listed(t, s, 0)))
}

func TestBrowseModeAllowsOneReplyToTheNamedComment(t *testing.T) {
	st := saveStore(t)
	s := openData(t, st, pdftest.Threads())
	page := s.Snapshot().State.Pages[0].ID
	ids := textsOf(listed(t, s, 0))
	root, other := ids["Is this right?"], ids["Loop, one"]
	one := func(parent, text string) string {
		return fmt.Sprintf(`{"page":%q,"kind":"note","parent":%q,"text":%q}`, page, parent, text)
	}
	add := func(annots ...string) []byte {
		return []byte(`{"type":"annot.add","annots":[` + strings.Join(annots, ",") + `]}`)
	}
	note := fmt.Sprintf(`{"page":%q,"kind":"note","color":"#ffd54a","rect":[1,1,20,20],"text":"new"}`, page)
	before := s.Snapshot()
	for name, c := range map[string]struct {
		only string
		op   []byte
	}{
		"without naming it":  {"", add(one(root, "hi"))},
		"naming another one": {other, add(one(root, "hi"))},
		"two replies":        {root, add(one(root, "hi"), one(root, "ho"))},
		"a reply and more":   {root, add(one(root, "hi"), note)},
		"a comment":          {root, add(note)},
	} {
		_, err := s.Edit(t.Context(), Mutation{BaseRev: before.Rev, Only: c.only}, c.op)
		assert.Equal(t, CodeBrowse, code(err), name)
	}
	assert.Equal(t, before, s.Snapshot())

	mine := answer(t, s, root, "allowed")
	_, err := s.Edit(t.Context(), Mutation{BaseRev: s.Snapshot().Rev, Only: mine}, []byte(`{"type":"annot.update","id":"`+mine+`","text":"changed"}`))
	require.NoError(t, err)
	_, err = s.Edit(t.Context(), Mutation{BaseRev: s.Snapshot().Rev, Only: mine}, []byte(`{"type":"annot.delete","ids":["`+mine+`"]}`))
	require.NoError(t, err)
	_, err = s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
}

func TestARefusedReplyChangesNothing(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Threads(), "")
	edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"blank"}}`)
	pages := s.Snapshot().State.Pages
	root := textsOf(listed(t, s, 0))["Is this right?"]
	before := s.Snapshot()
	for name, c := range map[string]struct{ page, entries, code string }{
		"blank":               {pages[0].ID, `"kind":"note","parent":"` + root + `","text":"  \n"`, "INVALID"},
		"on another page":     {pages[1].ID, `"kind":"note","parent":"` + root + `","text":"hi"`, "INVALID"},
		"no comment":          {pages[0].ID, `"kind":"note","parent":"` + pages[0].ID + `a1","text":"hi"`, "NOTFOUND"},
		"not a note":          {pages[0].ID, `"kind":"ink","parent":"` + root + `","text":"hi"`, "INVALID"},
		"with a place":        {pages[0].ID, `"kind":"note","parent":"` + root + `","text":"hi","rect":[1,1,9,9]`, "INVALID"},
		"with a color":        {pages[0].ID, `"kind":"note","parent":"` + root + `","text":"hi","color":"#000000"`, "INVALID"},
		"to a missing parent": {pages[0].ID, `"kind":"note","parent":"a999999999999999999","text":"hi"`, "NOTFOUND"},
	} {
		err := tryEdit(context.Background(), s, fmt.Sprintf(`{"type":"annot.add","annots":[{"page":%q,%s}]}`, c.page, c.entries), false)
		assert.Equal(t, c.code, code(err), name)
	}
	assert.Equal(t, before, s.Snapshot())
}

func openCopy(t *testing.T, st *Store, path string) *Session {
	t.Helper()
	other := filepath.Join(t.TempDir(), "again.pdf")
	require.NoError(t, os.WriteFile(other, contents(t, path), 0o600))
	s, _, err := st.Open(t.Context(), other, "")
	require.NoError(t, err)
	return s
}

func annotList(t *testing.T, ctx *model.Context, page int) (types.Dict, types.Array) {
	t.Helper()
	require.NoError(t, ctx.EnsurePageCount())
	d, _, _, err := ctx.PageDict(t.Context(), page, false)
	require.NoError(t, err)
	list, err := ctx.DereferenceArray(d["Annots"])
	require.NoError(t, err)
	return d, list
}
