package session

import (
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
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// awaitForms waits for the forms of inserted files as well.
func awaitForms(t *testing.T, s *Session) {
	t.Helper()
	for _, page := range s.Snapshot().State.Pages {
		_, err := s.formOf(t.Context(), page.Source)
		require.NoError(t, err)
	}
	awaitTold(t)
}

// formNames lists the fields of the saved form in the order of the file.
func formNames(t *testing.T, s *Session) (names []string) {
	t.Helper()
	form, err := s.formOf(t.Context(), s.base)
	require.NoError(t, err)
	if form == nil {
		return nil
	}
	for i := range form.Fields {
		if len(form.Fields[i].Places) > 0 {
			names = append(names, form.Fields[i].Name)
		}
	}
	slices.Sort(names)
	return names
}

func reopenedForm(t *testing.T, s *Session) *Session {
	t.Helper()
	path := filepath.Join(t.TempDir(), "again.pdf")
	require.NoError(t, os.WriteFile(path, contents(t, save(t, s, SaveOptions{}).Path), 0o600))
	assert.NotContains(t, poppler(t, "pdfinfo", path), "Error")
	assertTree(t, path)
	again, _, err := s.store.Open(t.Context(), path, "")
	require.NoError(t, err)
	require.NoError(t, again.SetMode(Edit))
	awaitForms(t, again)
	return again
}

// assertTree follows the form from its list of fields, as strict programs do: every field and place knows the one
// above it, and every place on a page is reached.
func assertTree(t *testing.T, path string) {
	t.Helper()
	ctx, catalog := parsed(t, contents(t, path), "")
	form, err := ctx.DereferenceDict(catalog["AcroForm"])
	require.NoError(t, err)
	reached := map[int]bool{}
	var walk func(list, parent types.Object)
	walk = func(list, parent types.Object) {
		entries, err := ctx.DereferenceArray(list)
		require.NoError(t, err)
		for _, entry := range entries {
			number := entry.(types.IndirectRef).ObjectNumber.Value()
			require.False(t, reached[number], "object %d is listed twice", number)
			reached[number] = true
			d, err := ctx.DereferenceDict(entry)
			require.NoError(t, err)
			assert.Equal(t, parent, d["Parent"], "object %d", number)
			walk(d["Kids"], entry)
		}
	}
	walk(form["Fields"], nil)
	order, err := ctx.DereferenceArray(form["CO"])
	require.NoError(t, err)
	for _, entry := range order {
		d, err := ctx.DereferenceDict(entry)
		require.NoError(t, err)
		assert.NotNil(t, d["AA"], "a field that is calculated")
		assert.NotNil(t, d["T"])
	}
	require.NoError(t, ctx.EnsurePageCount())
	require.Positive(t, ctx.PageCount)
	for page := range ctx.PageCount {
		_, list := annotList(t, ctx, page+1)
		for _, entry := range list {
			found, err := ctx.Dereference(entry)
			require.NoError(t, err)
			d, _ := found.(types.Dict)
			// A signature is only valid in its own file.
			if kind := d.Subtype(); kind != nil && *kind == "Widget" && d["FT"] != types.Name("Sig") {
				assert.True(t, reached[entry.(types.IndirectRef).ObjectNumber.Value()], "%v on page %d", entry, page+1)
			}
		}
	}
}

var questionNames = []string{"bare", "code", "color", "fixed", "name", "sizes", "story", "ticked", "town", "way"}

func renamed(names []string) (all []string) {
	for _, name := range names {
		all = append(all, name+" (2)")
	}
	return all
}

func TestAFormThatIsInsertedTwiceIsFilledInTwice(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	require.Nil(t, formNames(t, s))
	last := s.Snapshot().State.Pages[0].ID
	edit(t, s, insertion(t, pdftest.Questionnaire(0), last, "1-3"))
	edit(t, s, insertion(t, pdftest.Questionnaire(0), last, "1,3"))
	awaitForms(t, s)
	assert.Equal(t, doc.NormalForm, s.Document()["form"])
	// The second insertion comes first.
	answerAll2 := func(page int, name string) {
		for _, a := range answers[1:] {
			fillIn(t, s, page, a.field, a.values...)
		}
		fillIn(t, s, page, "name", name)
	}
	answerAll2(1, "Ada")
	fillIn(t, s, 3, "name", "Eve")
	fillIn(t, s, 3, "way", "car")
	assert.Equal(t, []string{"Ada"}, fieldOf(t, s, 2, "name").Values)
	shown := []shot{shownPage(t, st, s, 1), shownPage(t, st, s, 3)}

	again := reopenedForm(t, s)
	assert.Equal(t, slices.Sorted(slices.Values(slices.Concat(questionNames, renamed(questionNames)))), formNames(t, again))
	value := func(s *Session, page int, name string) []string { return fieldOf(t, s, page, name).Values }
	for _, a := range answers[1:] {
		assert.Equal(t, a.values, value(again, 1, a.field), a.field)
	}
	assert.Equal(t, [][]string{{"Ada"}, {"Ada"}, {"Eve"}, {"Eve"}, {"Eve"}}, [][]string{
		value(again, 1, "name"), value(again, 2, "name"), value(again, 3, "name (2)"), value(again, 4, "name (2)"), value(again, 5, "name (2)"),
	})
	assert.Equal(t, []string{"car"}, value(again, 3, "way (2)"))
	assert.Less(t, differentColors(shown[0].pixels, shownPage(t, st, again, 1).pixels), 30)
	assert.Less(t, differentColors(shown[1].pixels, shownPage(t, st, again, 3).pixels), 30)
	assert.Equal(t, "Your name", fieldOf(t, again, 3, "name (2)").Label)
	assert.True(t, fieldOf(t, again, 3, "fixed (2)").ReadOnly)
	options, err := again.FieldOptions(t.Context(), fieldOf(t, again, 3, "color (2)").ID)
	require.NoError(t, err)
	assert.Equal(t, []doc.Option{{Export: "r", Label: "Red"}, {Export: "g", Label: "Green"}}, options)

	edit(t, again, insertion(t, pdftest.Questionnaire(0), "null", "1"))
	third := reopenedForm(t, again)
	assert.Contains(t, formNames(t, third), "name (3)")
	edit(t, again, `{"type":"pages.delete","pages":["P0"]}`)

	// The saved fields are like any others.
	fillIn(t, again, 4, "name (2)", "Kim")
	fillIn(t, again, 1, "sizes", "L")
	last2 := reopenedForm(t, again)
	assert.Equal(t, []string{"Kim"}, value(last2, 3, "name (2)"))
	assert.Equal(t, []string{"L"}, value(last2, 1, "sizes"))
	p := inViewer(t, last2.Snapshot().Path, 1)
	assert.True(t, p.isRed("ticked", 0))
	assert.True(t, p.isRed("way", 1))
	assert.Greater(t, p.ink("name"), 40)
}

func TestACopyOfAPageIsAnotherPlaceOfItsFields(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Questionnaire(0), "")
	awaitForms(t, s)
	answerAll(t, s)
	first := s.Snapshot().State.Pages[0]
	edit(t, s, copyOp(t, first.ID, first))
	fillIn(t, s, 1, "name", "Eve")
	fillIn(t, s, 1, "town", "Hof")
	fillIn(t, s, 1, "ticked", "")
	again := reopenedForm(t, s)
	assert.Equal(t, questionNames, formNames(t, again), "no new fields")
	for page := range 2 {
		assert.Equal(t, []string{"Eve"}, fieldOf(t, again, page, "name").Values)
		assert.Equal(t, []string{"Hof"}, fieldOf(t, again, page, "town").Values)
		assert.Equal(t, []string{"train"}, fieldOf(t, again, page, "way").Values)
		assert.Empty(t, fieldOf(t, again, page, "ticked").Values)
	}
	assert.Less(t, differentColors(shownPage(t, st, again, 0).pixels, shownPage(t, st, again, 1).pixels), 30)
	fillIn(t, again, 0, "ticked", "Yes")
	fillIn(t, again, 1, "way", "car")
	last := reopenedForm(t, again)
	for page := range 2 {
		p := shownPage(t, st, last, page)
		assert.True(t, p.isRed("ticked", 0))
		assert.True(t, p.isRed("way", 0))
	}

	// The field stays with the page that is left.
	edit(t, last, `{"type":"pages.delete","pages":["P0"]}`)
	fillIn(t, last, 0, "town", "Ulm")
	last = reopenedForm(t, last)
	assert.Equal(t, []string{"Ulm"}, fieldOf(t, last, 0, "town").Values)
	assert.Equal(t, questionNames, formNames(t, last))
}

func TestAnInsertedInvoiceStillCalculates(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Invoice(""), "")
	edit(t, s, insertion(t, pdftest.Invoice(unknownScript), s.Snapshot().State.Pages[0].ID, "1"))
	awaitForms(t, s)
	fillIn(t, s, 0, "price.1", "5")
	fillIn(t, s, 0, "count.1", "1")
	fillIn(t, s, 1, "price.1", "1.000,5")
	fillIn(t, s, 1, "count.1", "2")
	assert.Equal(t, []string{"5"}, fieldOf(t, s, 0, "net").Values)
	assert.Equal(t, []string{"2001"}, fieldOf(t, s, 1, "net").Values)
	again := reopenedForm(t, s)
	fillIn(t, again, 1, "count (2).1", "4")
	assert.Equal(t, []string{"5"}, fieldOf(t, again, 0, "net").Values)
	assert.Equal(t, []string{"4002"}, fieldOf(t, again, 1, "net (2)").Values)
	assert.True(t, fieldOf(t, again, 1, "net (2)").ReadOnly)
	assert.False(t, fieldOf(t, again, 1, "extra").ReadOnly, "nothing works it out any more")
	ctx, catalog := parsed(t, contents(t, again.Snapshot().Path), "")
	form, err := ctx.DereferenceDict(catalog["AcroForm"])
	require.NoError(t, err)
	assert.Len(t, form["CO"], 2*7, "Adobe's reader only calculates what is in this list")
	for number, entry := range ctx.Table {
		if entry.Object != nil {
			assert.NotContains(t, entry.Object.PDFString(), "event.value", "object %d", number)
		}
	}
}

func TestACopiedInvoiceIsStillOne(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Invoice(""), "")
	awaitForms(t, s)
	page := s.Snapshot().State.Pages[0]
	edit(t, s, copyOp(t, page.ID, page))
	fillIn(t, s, 1, "price.1", "5")
	fillIn(t, s, 0, "count.1", "2")
	again := reopenedForm(t, s)
	assert.Equal(t, []string{"10"}, fieldOf(t, again, 1, "net").Values)
	fillIn(t, again, 1, "count.1", "3")
	assert.Equal(t, []string{"15"}, fieldOf(t, again, 0, "net").Values)
	assert.Equal(t, []string{"15"}, fieldOf(t, reopenedForm(t, again), 1, "largest").Values)
}

// Some programs don't list their fields, or give two of them one name.
func TestOddFormsAreMergedToo(t *testing.T) {
	widget := func(y int, entries string) string {
		return fmt.Sprintf("<</Type/Annot/Subtype/Widget/F 4/DA(/F1 12 Tf 0 g)/Rect[20 %d 120 %d]%s>>", y, y+20, entries)
	}
	odd := written(
		"<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[5 0 R 6 0 R 7 0 R]>>>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Annots[4 0 R 5 0 R 6 0 R 8 0 R]>>",
		widget(10, "/FT/Tx/T(unlisted)"), widget(40, "/FT/Tx/T(twice)"), widget(70, "/FT/Btn/T(twice)"),
		"<</T(twice)/Kids[8 0 R]>>", widget(100, "/FT/Tx/T(below)/Parent 7 0 R"),
	)
	st := saveStore(t)
	fillAll := func(s *Session, page int, value string) {
		for _, f := range fieldsOf(t, s, page) {
			if f.Type == doc.TextField {
				_, err := s.Edit(t.Context(), Mutation{BaseRev: s.Snapshot().Rev}, fillOp(t, f.ID, value+f.Name))
				require.NoError(t, err)
			}
		}
	}
	values := func(s *Session, page int) (all []string) {
		for _, f := range fieldsOf(t, s, page) {
			all = append(all, f.Values...)
		}
		return all
	}
	s := openEditing(t, st, odd, "")
	awaitForms(t, s)
	page := s.Snapshot().State.Pages[0]
	edit(t, s, insertion(t, odd, "null", "1"))
	edit(t, s, copyOp(t, page.ID, page))
	awaitForms(t, s)
	fillAll(s, 0, "new ")
	fillAll(s, 1, "old ")
	path := save(t, s, SaveOptions{}).Path
	assertTree(t, path)
	again, _, err := st.Open(t.Context(), copyOf(t, path), "")
	require.NoError(t, err)
	awaitForms(t, again)
	assert.Equal(t, []string{"new unlisted", "new twice", "new twice.below"}, values(again, 0))
	for _, page := range []int{1, 2} {
		assert.Equal(t, []string{"old unlisted", "old twice", "old twice.below"}, values(again, page))
	}
	assert.Contains(t, formNames(t, again), "unlisted (2)")
}

func TestFieldsGoWithTheirInsertedPages(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(2), "")
	edit(t, s, insertion(t, pdftest.Questionnaire(0), "null", "1-3"))
	awaitForms(t, s)
	answerAll(t, s)
	edit(t, s, `{"type":"pages.delete","pages":["P0","P1","P2"]}`)
	edit(t, s, rotateFirst)
	again := reopenedForm(t, s)
	assert.Nil(t, formNames(t, again))
	ctx, catalog := parsed(t, contents(t, again.Snapshot().Path), "")
	assert.Nil(t, catalog["AcroForm"])
	assert.Empty(t, fieldDicts(ctx, "town"))

	// Only a part of the fields comes along with one page.
	edit(t, again, insertion(t, pdftest.Questionnaire(0), "null", "2"))
	last := reopenedForm(t, again)
	assert.Equal(t, []string{"name"}, formNames(t, last))
}

func TestInsertedFieldsKeepTheirFont(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Questionnaire(0), "")
	// The same name for another font.
	other := []byte(strings.Replace(string(pdftest.Questionnaire(0)), "/DR<</Font<</F1 3 0 R>>>>", "/DR<</Font<</F1 4 0 R>>>>", 1))
	edit(t, s, insertion(t, other, "null", "1"))
	edit(t, s, insertion(t, pdftest.Questionnaire(0), "null", "1"))
	path := save(t, s, SaveOptions{}).Path
	ctx, catalog := parsed(t, contents(t, path), "")
	form, err := ctx.DereferenceDict(catalog["AcroForm"])
	require.NoError(t, err)
	resources, err := ctx.DereferenceDict(form["DR"])
	require.NoError(t, err)
	fonts, err := ctx.DereferenceDict(resources["Font"])
	require.NoError(t, err)
	names := map[string]string{}
	for name, font := range fonts {
		d, err := ctx.DereferenceDict(font)
		require.NoError(t, err)
		names[name] = *d.NameEntry("BaseFont")
	}
	assert.Equal(t, map[string]string{"F1": "Helvetica", "F12": "Helvetica-Bold"}, names, "and none twice")
	styles := map[string]int{}
	for _, entry := range ctx.Table {
		if d, ok := entry.Object.(types.Dict); ok && d.StringLiteralEntry("DA") != nil && d["Rect"] != nil {
			styles[d.StringLiteralEntry("DA").Value()]++
		}
	}
	assert.Equal(t, 9, styles["/F12 12 Tf 0 g"])
}

func TestInsertedValuesWithoutALookAreShown(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	bare := changedForm(t, pdftest.BareForm(), "/NeedAppearances true", "")
	edit(t, s, insertion(t, bare, "null", "1"))
	awaitForm(t, s, s.Snapshot().State.Pages[0].Source)
	_, _, dark := shownPage(t, st, s, 0).colors(pdftest.FormLooks()[0].Rect)
	assert.Greater(t, dark, 100)
	again := reopenedForm(t, s)
	_, _, dark = shownPage(t, st, again, 0).colors(pdftest.FormLooks()[0].Rect)
	assert.Greater(t, dark, 100)
	assert.Equal(t, []string{"Ada Lovelace"}, fieldOf(t, again, 0, "name").Values)
}

// Every page of the document is from another file, and the opened one had a form.
func TestAFormThatLostItsPagesTakesOthers(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Questionnaire(0), "")
	edit(t, s, insertion(t, pdftest.Questionnaire(0), "null", "1"))
	edit(t, s, `{"type":"pages.delete","pages":["P1","P2","P3"]}`)
	awaitForms(t, s)
	answerAll(t, s)
	again := reopenedForm(t, s)
	assertAnswered(t, again, 0)
	assert.Equal(t, questionNames, formNames(t, again))
}

func TestFilledCopiesPrint(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	edit(t, s, insertion(t, pdftest.Questionnaire(0), "null", "1"))
	awaitForms(t, s)
	fillIn(t, s, 0, "ticked", "Yes")
	path := filepath.Join(t.TempDir(), "printed.pdf")
	out, err := os.Create(path)
	require.NoError(t, err)
	defer out.Close()
	file := openedSource(t, contents(t, save(t, s, SaveOptions{}).Path), "")
	require.NoError(t, st.Engine.Print(t.Context(), file, engine.Sheet{Pages: []int{0}}, out))
	assert.True(t, inViewer(t, path, 0).isRed("ticked", 0))
}

// The font of a field can have a file, and that has to be encrypted like all else in the document.
func TestAFormIsInsertedIntoAProtectedDocument(t *testing.T) {
	const file, secret = "0 0 m the font", "Topsecret"
	form := written(
		"<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[4 0 R]/DR<</Font<</My#20Font 5 0 R>>>>/DA(/My#20Font 9 Tf 0 0 1 rg)/Q 2>>>>",
		"<</Type/Pages/Count 1/Kids[3 0 R]/MediaBox[0 0 200 200]>>", "<</Type/Page/Parent 2 0 R/Annots[4 0 R]>>",
		"<</Type/Annot/Subtype/Widget/F 4/FT/Tx/T(a)/Rect[20 100 120 120]>>",
		"<</Type/Font/Subtype/TrueType/BaseFont/Mine/FontDescriptor 6 0 R/Self 5 0 R>>",
		"<</Type/FontDescriptor/FontName/Mine/FontFile2 7 0 R/Style(described)>>", stream("/Length1 14", file),
	)
	for name, data := range map[string][]byte{
		"a plain form": form, "a protected form": encrypted(t, form, ciphers["AES-128"], "", model.PermissionsAll),
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			path := filepath.Join(t.TempDir(), "test.pdf")
			require.NoError(t, os.WriteFile(path, encrypted(t, pdftest.Text(1), ciphers["AES-256"], "open", model.PermissionsAll), 0o600))
			s, _, err := st.Open(t.Context(), path, "open")
			require.NoError(t, err)
			require.NoError(t, s.SetMode(Edit))
			edit(t, s, insertion(t, data, "null", "1"))
			awaitForms(t, s)
			fillIn(t, s, 0, "a", secret)
			again := saveForm(t, s, "open")
			field := fieldOf(t, again, 0, "a")
			assert.Equal(t, []string{secret}, field.Values)
			assert.Equal(t, []any{"#0000ff", 9.0, doc.AlignRight}, []any{field.Color, field.Size, field.Align})
			saved := contents(t, again.Snapshot().Path)
			assertNowhere(t, saved, secret)

			ctx, catalog := parsed(t, saved, "open")
			d := func(o types.Object, key string) types.Object {
				found, err := ctx.DereferenceDict(o)
				require.NoError(t, err)
				return found[key]
			}
			font := d(d(d(catalog["AcroForm"], "DR"), "Font"), "My Font")
			assert.Equal(t, font, d(font, "Self"))
			assert.Equal(t, types.StringLiteral("described"), d(d(font, "FontDescriptor"), "Style"))
			held, _, err := ctx.DereferenceStreamDict(d(d(font, "FontDescriptor"), "FontFile2"))
			require.NoError(t, err)
			require.NoError(t, held.DecodeWithLimit(1<<20))
			assert.Equal(t, file, string(held.Content))
			assert.NotContains(t, string(saved), file)
		})
	}
}
