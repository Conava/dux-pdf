package session

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// answers fills in every field of the questionnaire.
var answers = []struct {
	field  string
	values []string
}{
	{"name", []string{"Ada (Lovelace) \\ Äöü 愛"}},
	{"story", []string{"one\ntwo"}},
	{"code", []string{"ABC123"}},
	{"ticked", []string{"Yes"}},
	{"bare", []string{"Yes"}},
	{"way", []string{"train"}},
	{"color", []string{"g"}},
	{"town", []string{"Berlin"}},
	{"sizes", []string{"S", "XL"}},
}

func answerAll(t *testing.T, s *Session) {
	t.Helper()
	for _, a := range answers {
		fillIn(t, s, 0, a.field, a.values...)
	}
}

func assertAnswered(t *testing.T, s *Session, page int) {
	t.Helper()
	for _, a := range answers {
		assert.Equal(t, a.values, fieldOf(t, s, page, a.field).Values, a.field)
	}
}

// saveForm saves and opens the file again.
func saveForm(t *testing.T, s *Session, password string) *Session {
	t.Helper()
	path := save(t, s, SaveOptions{}).Path
	copied := filepath.Join(t.TempDir(), "saved.pdf")
	require.NoError(t, os.WriteFile(copied, contents(t, path), 0o600))
	again, _, err := s.store.Open(t.Context(), copied, password)
	require.NoError(t, err)
	awaitForm(t, again)
	return again
}

// inViewer counts the dark points of a place of the questionnaire in Poppler's picture.
func inViewer(t *testing.T, path string, page int) shot {
	t.Helper()
	out := filepath.Join(t.TempDir(), "page")
	assert.Empty(t, poppler(t, "pdftoppm", "-r", "72", "-png", "-singlefile", "-f", fmt.Sprint(page+1), "-l", fmt.Sprint(page+1), path, out))
	picture, err := png.Decode(bytes.NewReader(contents(t, out+".png")))
	require.NoError(t, err)
	p := shot{width: picture.Bounds().Dx(), height: picture.Bounds().Dy()}
	for y := range p.height {
		for x := range p.width {
			r, g, b, _ := picture.At(x, y).RGBA()
			p.pixels = append(p.pixels, byte(b>>8), byte(g>>8), byte(r>>8), 0)
		}
	}
	return p
}

func TestAFilledFormIsTheSameAfterSaving(t *testing.T) {
	st := saveStore(t)
	s := openForm(t, st, pdftest.Questionnaire(0))
	empty := inViewer(t, s.Snapshot().Path, 0)
	answerAll(t, s)
	shown := shownPage(t, st, s, 0)
	again := saveForm(t, s, "")
	path := again.Snapshot().Path
	assertAnswered(t, again, 0)
	assert.Equal(t, answers[0].values, fieldOf(t, again, 2, "name").Values)
	assert.Less(t, differentColors(shown.pixels, shownPage(t, st, again, 0).pixels), 30)

	info := poppler(t, "pdfinfo", path)
	assert.NotContains(t, info, "Error")
	assert.Contains(t, info, "AcroForm")
	p := inViewer(t, path, 0)
	for _, name := range []string{"name", "story", "code", "bare", "color", "town"} {
		assert.Greater(t, p.ink(name), empty.ink(name)+8, name)
	}
	assert.Greater(t, p.ink("sizes"), 30, "Poppler lists the options of an empty one too")
	assert.True(t, p.isRed("ticked", 0))
	assert.True(t, p.isRed("way", 1))
	assert.False(t, p.isRed("way", 0))
	assert.Greater(t, inViewer(t, path, 2).ink("name"), empty.ink("name")+20)

	// Everything can be changed again, also back to nothing.
	fillIn(t, again, 2, "name", "Eve")
	fillIn(t, again, 0, "way", "car")
	for _, field := range []string{"ticked", "bare", "town", "color"} {
		fillIn(t, again, 0, field, "")
	}
	fillIn(t, again, 0, "sizes")
	fillIn(t, again, 0, "story", "")
	last := saveForm(t, again, "")
	assert.Equal(t, []string{"Eve"}, fieldOf(t, last, 0, "name").Values)
	assert.Equal(t, []string{"car"}, fieldOf(t, last, 0, "way").Values)
	for _, field := range []string{"ticked", "bare", "town", "color", "sizes", "story"} {
		assert.Empty(t, fieldOf(t, last, 0, field).Values, field)
	}
	p = inViewer(t, last.Snapshot().Path, 0)
	assert.True(t, p.isRed("way", 0))
	assert.False(t, p.isRed("ticked", 0))
	assert.Equal(t, empty.ink("town"), p.ink("town"))
}

// fieldDicts finds the objects with this partial name.
func fieldDicts(ctx *model.Context, name string) (found []types.Dict) {
	for _, entry := range ctx.Table {
		if d, ok := entry.Object.(types.Dict); ok {
			if at := d.StringLiteralEntry("T"); at != nil && at.Value() == name {
				found = append(found, d)
			}
		}
	}
	return found
}

func TestOtherProgramsFindTheValuesWhereTheyBelong(t *testing.T) {
	st := saveStore(t)
	data := pdftest.Questionnaire(0)
	s := openForm(t, st, data)
	answerAll(t, s)
	ctx, _ := parsed(t, contents(t, save(t, s, SaveOptions{}).Path), "")
	one := func(name string) types.Dict {
		found := fieldDicts(ctx, name)
		require.Len(t, found, 1, name)
		return found[0]
	}
	assert.Nil(t, one("name")["AP"], "the value is at the field, not at its places")
	assert.NotNil(t, one("name")["V"])
	assert.Equal(t, types.Name("train"), one("way")["V"])
	assert.Equal(t, types.Name("Yes"), one("ticked")["V"])
	assert.Equal(t, types.Name("Yes"), one("ticked")["AS"])
	assert.Equal(t, types.StringLiteral("g"), one("color")["V"], "not the label")
	assert.Equal(t, types.Array{types.StringLiteral("S"), types.StringLiteral("XL")}, one("sizes")["V"])
	assert.Equal(t, types.Array{types.Integer(0), types.Integer(3)}, one("sizes")["I"])
	assert.Equal(t, types.StringLiteral(`one\ntwo`), one("story")["V"])
}

// changedForm replaces a part of the file by one that isn't longer.
func changedForm(t *testing.T, data []byte, old, new string) []byte {
	t.Helper()
	require.GreaterOrEqual(t, len(old), len(new))
	require.Equal(t, 1, strings.Count(string(data), old), old)
	return []byte(strings.Replace(string(data), old, new+strings.Repeat(" ", len(old)-len(new)), 1))
}

func TestWhatElseAFieldSaysStaysOrGoes(t *testing.T) {
	st := saveStore(t)
	data := changedForm(t, pdftest.Questionnaire(0), "/T(story)/DA(/F1 12 Tf 0 g)/FT/Tx/Ff 4096",
		"/T(story)/FT/Tx/Ff 4096/RV(<p>)/M(D:1)")
	data = withXFA(data)
	s := openForm(t, st, data)
	edit := func(field, value string) *model.Context {
		fillIn(t, s, 0, field, value)
		ctx, catalog := parsed(t, contents(t, save(t, s, SaveOptions{}).Path), "")
		form, err := ctx.DereferenceDict(catalog["AcroForm"])
		require.NoError(t, err)
		assert.Nil(t, form["XFA"], "it has the old values")
		return ctx
	}
	story := fieldDicts(edit("town", "Ulm"), "story")[0]
	assert.NotNil(t, story["RV"], "another field")
	story = fieldDicts(edit("story", "new"), "story")[0]
	assert.Nil(t, story["RV"], "the old text with formatting")
	assert.Equal(t, types.StringLiteral("D:1"), story["M"])

	// Values that only got a look are no reason to touch the other format.
	require.NoError(t, s.SetMode(Edit))
	bare := changedForm(t, pdftest.BareForm(), "/NeedAppearances true", "/XFA[(a)(b)]")
	s = openEditing(t, st, bare, "")
	awaitForm(t, s)
	require.NoError(t, tryEdit(t.Context(), s, addHighlight, false))
	path := save(t, s, SaveOptions{}).Path
	ctx, catalog := parsed(t, contents(t, path), "")
	form, err := ctx.DereferenceDict(catalog["AcroForm"])
	require.NoError(t, err)
	assert.NotNil(t, form["XFA"])
	assert.Greater(t, inked(t, path, 0, 60, 842-730, 200, 30), 100, "but it has the look now")
}

func TestASignedFormStaysValid(t *testing.T) {
	st := saveStore(t)
	data := contents(t, "../pdfwrite/testdata/signed-form.pdf")
	s := openForm(t, st, data)
	path := s.Snapshot().Path
	require.Contains(t, signature(t, path), valid)
	answerAll(t, s)
	again := saveForm(t, s, "")
	assertAnswered(t, again, 0)
	assert.True(t, bytes.HasPrefix(contents(t, path), data))
	assert.Contains(t, signature(t, path), valid)
	assert.True(t, isSigned(t, again))
}

// The signature forbids changes, and nobody made any.
func TestAValueWithoutALookIsNotAddedToASignedFile(t *testing.T) {
	st := saveStore(t)
	data := changedForm(t, pdftest.Questionnaire(1), "/T(fixed)/DA(/F1 12 Tf 0 g)/FT/Tx/Ff 1", "/T(fixed)/FT/Tx/Ff 1/V(value)")
	s := openForm(t, st, data)
	assert.Greater(t, shownPage(t, st, s, 0).ink("fixed"), 20, "it is on screen")
	copied := save(t, s, SaveOptions{Path: filepath.Join(t.TempDir(), "copy.pdf")}).Path
	assert.Equal(t, data, contents(t, copied))
}

func TestAProtectedFormKeepsItsProtection(t *testing.T) {
	const secret = "Topsecret"
	type protection struct {
		cipher
		allowed model.PermissionFlags
	}
	cases := map[string]protection{
		"annotations allowed": {ciphers["AES-256"], mayAnnotate}, "changes allowed": {ciphers["AES-256"], mayChange},
		"old, annotations allowed": {ciphers["RC4"], mayAnnotate}, "old, changes allowed": {ciphers["RC4"], mayChange},
	}
	for name, c := range ciphers {
		cases[name] = protection{c, mayFill}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			data := encrypted(t, pdftest.Questionnaire(0), c.cipher, "", model.PermissionsNone|c.allowed)
			s := openForm(t, st, data)
			before, err := describe(t, st, openedSource(t, data, ""))
			require.NoError(t, err)
			answerAll(t, s)
			fillIn(t, s, 0, "town", secret)
			again := saveForm(t, s, "")
			assert.Equal(t, []string{secret}, fieldOf(t, again, 0, "town").Values)
			file := contents(t, again.Snapshot().Path)
			after, err := describe(t, st, openedSource(t, file, ""))
			require.NoError(t, err)
			assert.Equal(t, before.Permissions, after.Permissions)
			assert.True(t, after.Encrypted)
			assertNowhere(t, file, secret)
			assert.Contains(t, poppler(t, "pdfinfo", again.Snapshot().Path), "copy:no")
		})
	}
	for name, allowed := range map[string]model.PermissionFlags{
		"with a password": model.PermissionsAll, "with a password and restrictions": model.PermissionsNone | mayFill,
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			path := filepath.Join(t.TempDir(), "test.pdf")
			require.NoError(t, os.WriteFile(path, encrypted(t, pdftest.Questionnaire(0), ciphers["AES-256"], "open", allowed), 0o600))
			s, _, err := st.Open(t.Context(), path, "open")
			require.NoError(t, err)
			awaitForm(t, s)
			fillIn(t, s, 0, "town", secret)
			again := saveForm(t, s, "open")
			assert.Equal(t, []string{secret}, fieldOf(t, again, 0, "town").Values)
			assertNowhere(t, contents(t, again.Snapshot().Path), secret)
		})
	}
}

func assertNowhere(t *testing.T, file []byte, secret string) {
	t.Helper()
	var wide []byte
	for _, unit := range utf16.Encode([]rune(secret)) {
		wide = append(wide, byte(unit>>8), byte(unit))
	}
	for _, form := range []string{secret, string(wide), fmt.Sprintf("%x", secret), fmt.Sprintf("%X", secret), fmt.Sprintf("%x", wide), fmt.Sprintf("%X", wide)} {
		assert.NotContains(t, string(file), form)
	}
}

func TestUnlockingKeepsTheValues(t *testing.T) {
	for _, password := range []string{"", "open"} {
		t.Run("password "+password, func(t *testing.T) {
			st := saveStore(t)
			path := filepath.Join(t.TempDir(), "test.pdf")
			require.NoError(t, os.WriteFile(path, encrypted(t, pdftest.Questionnaire(0), ciphers["AES-256"], password, model.PermissionsNone|mayFill), 0o600))
			s, _, err := st.Open(t.Context(), path, password)
			require.NoError(t, err)
			awaitForm(t, s)
			answerAll(t, s)
			unlocked, _, err := st.Unlock(t.Context(), s.ID, UnlockOptions{Copy: true})
			require.NoError(t, err)
			awaitForm(t, unlocked)
			assertAnswered(t, unlocked, 0)
			assert.True(t, unlocked.Document()["canEdit"].(bool))
		})
	}
}

func TestPagesAreMovedAndDeletedAfterFillingIn(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Questionnaire(0), "")
	awaitForm(t, s)
	answerAll(t, s)
	edit(t, s, `{"type":"pages.move","pages":["P0"],"before":null}`)
	edit(t, s, `{"type":"pages.delete","pages":["P0"]}`)
	edit(t, s, addHighlight)
	again := saveForm(t, s, "")
	require.Len(t, again.Snapshot().State.Pages, 2)
	assertAnswered(t, again, 1)
	assert.Equal(t, answers[0].values, fieldOf(t, again, 0, "name").Values)

	require.NoError(t, again.SetMode(Edit))
	edit(t, again, `{"type":"pages.delete","pages":["P1"]}`)
	fillIn(t, again, 0, "name", "Eve")
	last := saveForm(t, again, "")
	assert.Equal(t, []string{"Eve"}, fieldOf(t, last, 0, "name").Values)
	ctx, _ := parsed(t, contents(t, last.Snapshot().Path), "")
	assert.Empty(t, fieldDicts(ctx, "town"), "it went with its page")
}

func TestAFormFromLaTeXIsSaved(t *testing.T) {
	st := saveStore(t)
	s := openForm(t, st, pdftest.LaTeXForm())
	buttons := slices.DeleteFunc(fieldsOf(t, s, 0), func(f Field) bool { return f.Name != "way" })
	_, err := s.Edit(t.Context(), Mutation{BaseRev: s.Snapshot().Rev}, fillOp(t, buttons[1].ID, buttons[1].On))
	require.NoError(t, err)
	fillIn(t, s, 0, "name", "Ada")
	fillIn(t, s, 0, "tick", fieldOf(t, s, 0, "tick").On)
	again := saveForm(t, s, "")
	assert.Equal(t, []string{buttons[1].On}, fieldOf(t, again, 0, "way").Values)
	assert.Equal(t, []string{"Ada"}, fieldOf(t, again, 0, "name").Values)
	assert.NotEmpty(t, fieldOf(t, again, 0, "tick").Values)
	assert.Equal(t, []string{"0"}, fieldOf(t, again, 0, "total").Values)
	p := shownPage(t, st, again, 0)
	_, _, first := p.colors([4]float64{152, 662, 298, 672})
	_, _, second := p.colors([4]float64{152, 642, 298, 652})
	assert.Zero(t, first)
	assert.Greater(t, second, 10)
}

func TestAnInvoiceIsSavedWithItsTotals(t *testing.T) {
	st := saveStore(t)
	s := openForm(t, st, pdftest.Invoice(""))
	fillIn(t, s, 0, "price.1", "1.250,5")
	fillIn(t, s, 0, "count.1", "2")
	again := saveForm(t, s, "")
	ctx, _ := parsed(t, contents(t, again.Snapshot().Path), "")
	assert.Equal(t, types.StringLiteral("2501"), fieldDicts(ctx, "net")[0]["V"], "a plain number, whatever is shown")
	assert.Equal(t, []string{"1250,5"}, fieldOf(t, again, 0, "price.1").Values)
	fillIn(t, again, 0, "count.1", "4")
	assert.Equal(t, []string{"5002"}, fieldOf(t, again, 0, "net").Values)
}

func TestAPrintHasTheFilledValues(t *testing.T) {
	st := saveStore(t)
	s := openForm(t, st, pdftest.Questionnaire(0))
	answerAll(t, s)
	var printed bytes.Buffer
	file := openedSource(t, contents(t, save(t, s, SaveOptions{}).Path), "")
	require.NoError(t, st.Engine.Print(t.Context(), file, engine.Sheet{Pages: []int{0}}, &printed))
	path := filepath.Join(t.TempDir(), "printed.pdf")
	require.NoError(t, os.WriteFile(path, printed.Bytes(), 0o600))
	p := inViewer(t, path, 0)
	shown := shownPage(t, st, s, 0)
	for _, name := range []string{"name", "story", "code", "bare", "color", "town", "sizes"} {
		assert.InDelta(t, shown.ink(name), p.ink(name), float64(shown.ink(name))/2, name)
	}
	assert.True(t, p.isRed("ticked", 0))
	assert.True(t, p.isRed("way", 1))
	assert.NotRegexp(t, regexp.MustCompile(`/Subtype\s*/Widget`), printed.String())
}

func TestLooksThatFieldsShareAreSplit(t *testing.T) {
	st := saveStore(t)
	const look = "/Type/XObject/Subtype/Form/BBox[0 0 50 20]"
	widget := func(name string, y int) string {
		return fmt.Sprintf("<</Type/Annot/Subtype/Widget/F 4/FT/Tx/T(%s)/V(x)/DA(/F1 12 Tf 0 g)/Rect[20 %d 70 %d]/AP 6 0 R>>", name, y, y+20)
	}
	s := openForm(t, st, written(
		"<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[4 0 R 5 0 R]>>>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Annots[4 0 R 5 0 R]>>",
		widget("a", 100), widget("b", 50), "<</N 7 0 R>>", stream(look, "1 0 0 rg 0 0 50 20 re f"),
	))
	fillIn(t, s, 0, "a", "Ada")
	again := saveForm(t, s, "")
	p := shownPage(t, st, again, 0)
	red, _, dark := p.colors([4]float64{20, 100, 70, 120})
	assert.Zero(t, red)
	assert.Positive(t, dark)
	red, _, _ = p.colors([4]float64{20, 50, 70, 70})
	assert.Greater(t, red, 900)
}
