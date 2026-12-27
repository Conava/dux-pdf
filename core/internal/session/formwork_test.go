package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

const twoDecimals = `/AA<</F<</S/JavaScript/JS(AFNumber_Format\(2, 0, 0, 0, "", true\);)>>>>`

// manyPlaces is a page with one field that shows at so many places.
func manyPlaces(name string, places int, entries string) []byte {
	var kids strings.Builder
	for i := range places {
		fmt.Fprintf(&kids, "%d 0 R ", 5+i)
	}
	objects := []string{
		"<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[4 0 R]/DA(/Helv 10 Tf 0 g)>>>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Annots[" + kids.String() + "]>>",
		"<</FT/Tx/T(" + name + ")" + entries + "/Kids[" + kids.String() + "]>>",
	}
	for range places {
		objects = append(objects, "<</Type/Annot/Subtype/Widget/Parent 4 0 R/Rect[10 10 500 30]>>")
	}
	return written(objects...)
}

func manyValues(pages, places int, value string) *doc.Form {
	form := &doc.Form{Kind: doc.NormalForm, Fields: []doc.FormField{{Name: "a", Type: doc.TextField, Values: []string{value}}}}
	f := &form.Fields[0]
	for page := range pages {
		form.Pages = append(form.Pages, nil)
		for i := range places {
			form.Pages[page] = append(form.Pages[page], doc.Spot{Place: len(f.Places)})
			f.Places = append(f.Places, doc.Place{Page: page, Index: i})
		}
	}
	return form
}

func TestDrawingTheValuesOfAFormEnds(t *testing.T) {
	const pages, places = 20, 1000
	count := func(form *doc.Form, size int, ends func(calls int) bool) (calls int, unseen [][]doc.Override) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		unseen = unseenPlaces(ctx, form, func(doc.Annot) (int, error) {
			if calls++; ends(calls) {
				cancel()
			}
			return size, nil
		})
		return calls, unseen
	}
	never := func(int) bool { return false }

	calls, unseen := count(manyValues(pages, places, "x"), 10, never)
	assert.Equal(t, pages*places, calls)
	assert.Len(t, unseen[pages-1], places)

	calls, _ = count(manyValues(pages, places, "x"), 10, func(calls int) bool { return calls == 3 })
	assert.Equal(t, 3, calls, "the document is closed")

	calls, unseen = count(manyValues(2, places, "x"), maxUnseen/4, never)
	assert.Equal(t, 2*4, calls, "the page has enough")
	assert.Len(t, unseen[0], 3)

	calls, _ = count(manyValues(pages, places, "x"), maxUnseen/4, never)
	assert.LessOrEqual(t, calls, maxUnseenForm/(maxUnseen/4)+1, "the form has enough")

	calls, _ = count(manyValues(1, places, strings.Repeat(" ", 10_000)), 0, never)
	assert.LessOrEqual(t, calls, maxUnseen/letterCost/10_000, "laying out spaces is work too")
}

func TestAHugeNumberIsShownAsText(t *testing.T) {
	digits := strings.Repeat("7", 5000)
	s := openForm(t, saveStore(t), manyPlaces("a", 20, "/V("+digits+")"+twoDecimals))
	awaitForm(t, s)
	page := s.Snapshot().State.Pages[0]
	require.NotEmpty(t, page.Changed)
	for _, o := range page.Changed {
		require.Empty(t, o.Annot.Field.Shown)
	}
	assert.Equal(t, []string{digits}, fieldsOf(t, s, 0)[0].Values)
}

func TestClosingEndsTheDrawingOfFields(t *testing.T) {
	st := saveStore(t)
	s := openForm(t, st, manyPlaces("a", 50, ""))
	state := s.Snapshot().State
	op, err := doc.Decode(fillOp(t, fieldsOf(t, s, 0)[0].ID, "x"), s.env(t.Context(), state))
	require.NoError(t, err)
	_, err = s.drawChanged(t.Context(), state, op)
	require.NoError(t, err)
	// Its page is still known, so only the drawing itself can end.
	s.cancel()
	_, err = s.drawChanged(t.Context(), state, op)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestTheValueOfAFieldIsWorkedOutOnceForThePage(t *testing.T) {
	s := openForm(t, saveStore(t), manyPlaces("a", 20, "/V(1234.5)"+strings.Replace(twoDecimals, "2, 0", "2, 3", 1)))
	fields := fieldsOf(t, s, 0)
	require.Len(t, fields, 20)
	for _, f := range fields {
		require.Equal(t, []string{"1234,5"}, f.Values)
		assert.Same(t, unsafe.StringData(fields[0].Values[0]), unsafe.StringData(f.Values[0]))
	}
}

func TestOnlyFieldsWithTooMuchTextAreCut(t *testing.T) {
	const places = maxFieldsOut/9000 + 10
	s := openForm(t, saveStore(t), manyPlaces("a", places, "/V("+strings.Repeat("x", 9000)+")"))
	fields := fieldsOf(t, s, 0)
	require.Len(t, fields, places)
	assert.Len(t, fields[0].Values, 1)
	assert.False(t, fields[0].Cut)
	assert.Empty(t, fields[places-1].Values)
	assert.True(t, fields[places-1].Cut && fields[places-1].ReadOnly)
	size := 0
	for _, f := range fields {
		size += len(strings.Join(f.Values, ""))
	}
	assert.LessOrEqual(t, size, maxFieldsOut)

	empty := openForm(t, saveStore(t), manyPlaces("a", maxFieldsOut/4000+10, "/TU("+strings.Repeat("x", 4000)+")"))
	for _, f := range fieldsOf(t, empty, 0) {
		require.False(t, f.Cut, "there is nothing to cut")
	}
}

func TestAllFieldsOfALongFormAreCopied(t *testing.T) {
	const count = 2500
	s := openEditing(t, saveStore(t), pdftest.ManyFields(count), "")
	awaitForms(t, s)
	first := s.Snapshot().State.Pages[0]
	edit(t, s, copyOp(t, first.ID, first))
	again := reopenedForm(t, s)
	assert.Len(t, formNames(t, again), count)
	fields := fieldsOf(t, again, 1)
	require.Len(t, fields, count)
	fillIn(t, again, 1, "f2499", "new")
	assert.Equal(t, []string{"new"}, fieldOf(t, again, 0, "f2499").Values)
}

// inserted is the file after the page of another one was added to it.
func inserted(t *testing.T, own, other []byte) *Session {
	t.Helper()
	s := openEditing(t, saveStore(t), own, "")
	edit(t, s, insertion(t, other, s.Snapshot().State.Pages[0].ID, "1"))
	awaitForms(t, s)
	return s
}

// One text that all fields have would be in the new file once for each.
func TestWhatFieldsShareDoesNotFloodTheFile(t *testing.T) {
	const fields, long = 50, 1 << 20
	for _, key := range []string{"DV", "DS"} {
		t.Run(key, func(t *testing.T) {
			var kids strings.Builder
			for i := range fields {
				fmt.Fprintf(&kids, "%d 0 R ", 5+i)
			}
			objects := []string{
				"<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[4 0 R]>>>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
				"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Annots[" + kids.String() + "]>>",
				"<</FT/Tx/T(all)/V(x)/" + key + "(" + strings.Repeat("x", long) + ")/Kids[" + kids.String() + "]>>",
			}
			for i := range fields {
				objects = append(objects, fmt.Sprintf("<</Type/Annot/Subtype/Widget/T(f%d)/Parent 4 0 R/Rect[10 10 500 30]>>", i))
			}
			s := inserted(t, pdftest.Form(), written(objects...))
			data := contents(t, save(t, s, SaveOptions{}).Path)
			assert.Contains(t, string(data), "f49")
			assert.Less(t, len(data), 5*long)
		})
	}
}

func TestANameWithManyPartsIsMerged(t *testing.T) {
	name := strings.Repeat("a.", 300) + "end"
	again := reopenedForm(t, inserted(t, pdftest.Form(), manyPlaces(name, 1, "/V(x)")))
	assert.Contains(t, formNames(t, again), strings.ReplaceAll(name, ".", "_")+" (2)")
}

func TestAValueThatCantBeDrawnIsLeftOut(t *testing.T) {
	unseen := unseenPlaces(t.Context(), manyValues(1, 3, "x"), func(a doc.Annot) (int, error) {
		if strings.HasSuffix(a.ID, "a1") {
			return 0, errors.New("no font")
		}
		return 1, nil
	})
	assert.Len(t, unseen[0], 2)
}

func TestAnInsertedFieldGetsTheFirstFreeNumber(t *testing.T) {
	var kids strings.Builder
	var fields []string
	for i, name := range []string{"a", "a (2)", "a (3)", "a (05)", "a (x)", "b (4)"} {
		fmt.Fprintf(&kids, "%d 0 R ", 4+i)
		fields = append(fields, "<</Type/Annot/Subtype/Widget/FT/Tx/Rect[10 10 50 30]/T("+strings.NewReplacer("(", `\(`, ")", `\)`).Replace(name)+")>>")
	}
	own := written(append([]string{
		"<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[" + kids.String() + "]>>>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Annots[" + kids.String() + "]>>",
	}, fields...)...)
	again := reopenedForm(t, inserted(t, own, manyPlaces("a", 2, "")))
	names := formNames(t, again)
	assert.Contains(t, names, "a (4)")
	assert.Len(t, names, 7)
}
