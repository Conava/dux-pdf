package session

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func openSecretForm(t *testing.T, st *Store) *Session {
	t.Helper()
	s := openEditing(t, st, pdftest.SecretForm(), "")
	awaitForm(t, s)
	return s
}

// hasNoValue looks for the values of SecretForm in every form.
func hasNoValue(t *testing.T, data []byte, password string) {
	t.Helper()
	hasNone(t, data, password)
	assert.Empty(t, pdftest.Mentions(t, data, password, pdftest.SecretAmount))
}

func valuesOf(t *testing.T, s *Session, page int) map[string][]string {
	t.Helper()
	values := map[string][]string{}
	for _, f := range fieldsOf(t, s, page) {
		values[f.Name] = f.Values
	}
	return values
}

const copiedPage = "copied"

// pressPlace is that of the button "press".
var pressPlace = [4]float64{60, 420, 260, 440}

// The second page of SecretForm once the first one is redacted.
var emptiedValues = map[string][]string{
	"name": {}, "story": {}, "choice": {}, "several": {}, "way": {}, "signed": {},
	"other": {"10"}, "total": {"73529,25"}, "double": {"73000"},
	"again": {"10"}, "group.second": {"Shared value"},
}

func assertEmptied(t *testing.T, s *Session, page int, numbered ...string) {
	t.Helper()
	found := valuesOf(t, s, page)
	for name, values := range emptiedValues {
		if name == "signed" && slices.Contains(numbered, copiedPage) {
			continue // a signature stays in its own file
		}
		if slices.Contains(numbered, name) {
			name += " (2)"
		}
		require.Contains(t, found, name)
		assert.ElementsMatch(t, values, found[name], name)
	}
	// Both choices of the second one go.
	for name, left := range map[string][]string{"choice": {"Another", "Third"}, "several": {"Two"}} {
		var labels []string
		options, err := s.FieldOptions(t.Context(), fieldOf(t, s, page, name).ID)
		require.NoError(t, err)
		for _, option := range options {
			labels = append(labels, option.Label)
		}
		assert.Equal(t, left, labels, name)
	}
}

func TestAFieldInAnAreaLosesItsValueEverywhere(t *testing.T) {
	st := saveStore(t)
	s := openSecretForm(t, st)
	filled := shownPage(t, st, s, 1)
	mark(t, s, 0, pdftest.SecretFields)
	found := apply(t, s)
	assert.Equal(t, 7, found.Fields)
	assert.Equal(t, 2, found.Results)
	assert.Empty(t, fieldsOf(t, s, 0))
	assertEmptied(t, s, 1)
	assert.Equal(t, map[string][]string{"name": {}, "again": {"10"}, "group.first": {}}, valuesOf(t, s, 2))
	emptied := shownPage(t, st, s, 1)
	_, blue, _ := emptied.colors(pressPlace)
	assert.Greater(t, blue, 300, "a button has no value to lose")
	assert.Greater(t, differentColors(filled.pixels, emptied.pixels), 300)

	path := saveRedacted(t, s).Snapshot().Path
	hasNoValue(t, contents(t, path), "")
	assertTree(t, path)
	assert.NotContains(t, poppler(t, "pdfinfo", path), "Error")
	again := openCopy(t, st, path)
	awaitForm(t, again)
	assertEmptied(t, again, 1)
	assert.Less(t, differentColors(emptied.pixels, shownPage(t, st, again, 1).pixels), 30)
	assert.Contains(t, valuesOf(t, again, 1), "press")

	ctx, catalog := parsed(t, contents(t, path), "")
	form, err := ctx.DereferenceDict(catalog["AcroForm"])
	require.NoError(t, err)
	order, err := ctx.DereferenceArray(form["CO"])
	require.NoError(t, err)
	assert.Len(t, order, 2, "the total and the one that nobody touched")
	one := func(name string) types.Dict {
		found := fieldDicts(ctx, name)
		require.Len(t, found, 1, name)
		return found[0]
	}
	for _, name := range []string{"name", "story", "choice", "several", "way", "signed"} {
		for _, key := range []string{"DV", "RV", "I", "TI", "AA"} {
			assert.Nil(t, one(name)[key], "%s of %s", key, name)
		}
	}
	assert.Nil(t, one("signed")["V"])
	assert.Equal(t, types.StringLiteral("Your name"), one("name")["TU"])
	assert.Empty(t, fieldDicts(ctx, "amount"))
	assert.NotNil(t, one("total")["AA"].(types.Dict)["C"], "it still names the other amount")
	assert.Nil(t, one("double")["AA"].(types.Dict)["C"], "it names nothing any more")
	assert.NotNil(t, one("double")["AA"].(types.Dict)["F"])
}

func TestAfterARedactionAFormIsStillFilledIn(t *testing.T) {
	st := saveStore(t)
	s := openSecretForm(t, st)
	mark(t, s, 0, pdftest.SecretFields)
	apply(t, s)
	fillIn(t, s, 1, "name", "Ada")
	fillIn(t, s, 1, "way", "1")
	require.Error(t, tryFill(t, s, 1, "choice", "x"), "that one is gone")
	fillIn(t, s, 1, "choice", "a")
	fillIn(t, s, 1, "other", "12")
	check := func(s *Session) {
		t.Helper()
		found := valuesOf(t, s, 1)
		assert.Equal(t, []string{"Ada"}, found["name"])
		assert.Equal(t, []string{"1"}, found["way"])
		assert.Equal(t, []string{"a"}, found["choice"])
		assert.Equal(t, []string{"12"}, found["total"], "without the amount that is gone")
		assert.Equal(t, []string{"73000"}, found["double"])
		assert.Equal(t, []string{"Ada"}, fieldOf(t, s, 2, "name").Values)
	}
	check(s)
	path := saveRedacted(t, s).Snapshot().Path
	hasNoValue(t, contents(t, path), "")
	again := openCopy(t, st, path)
	awaitForm(t, again)
	check(again)
}

// A value that was typed and never saved is nowhere in the file, but it is on the screen and in what is saved.
func TestATypedValueGoesLikeOneOfTheFile(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openEditing(t, st, pdftest.Questionnaire(0), "")
	awaitForm(t, s)
	empty := shownPage(t, st, s, 2)
	fillIn(t, s, 0, "name", pdftest.SecretWord)
	fillIn(t, s, 0, "town", pdftest.SecretWord)
	fillIn(t, s, 0, "color", "g")
	filled := shownPage(t, st, s, 2)
	place := pdftest.Questions()["name"]
	mark(t, s, 0, [4]float64{place[0], place[1], place[2], place[3]})
	assert.Equal(t, 1, apply(t, s).Fields)
	gone := func(s *Session) {
		t.Helper()
		assert.NotContains(t, valuesOf(t, s, 0), "name")
		assert.Equal(t, []string{pdftest.SecretWord}, fieldOf(t, s, 0, "town").Values, "nobody marked this one")
		assert.Empty(t, fieldOf(t, s, 1, "name").Values)
		assert.Empty(t, fieldOf(t, s, 2, "name").Values)
		assert.Equal(t, empty.ink("name"), shownPage(t, s.store, s, 2).ink("name"))
	}
	gone(s)
	_, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	assert.Equal(t, filled.pixels, shownPage(t, st, s, 2).pixels)
	assert.Equal(t, []string{pdftest.SecretWord}, fieldOf(t, s, 0, "name").Values)
	_, err = s.Redo(s.Snapshot().Rev)
	require.NoError(t, err)
	gone(s)

	mark(t, s, 0, pdftest.Questions()["town"])
	assert.Equal(t, 1, apply(t, s).Fields)
	s, _ = cameBack(t, st, root)
	awaitForm(t, s)
	assert.NotContains(t, valuesOf(t, s, 0), "town")
	assert.Empty(t, fieldOf(t, s, 2, "name").Values)
	assert.Equal(t, []string{"g"}, fieldOf(t, s, 0, "color").Values)
	next := saveRedacted(t, s)
	hasNone(t, contents(t, next.Snapshot().Path), "")
	awaitForm(t, next)
	assert.Equal(t, []string{"g"}, fieldOf(t, next, 0, "color").Values)
	assert.Empty(t, filesIn(t, root), "the copy for a crash has what was typed")
}

func TestPagesThatComeBackHaveNoRedactedValues(t *testing.T) {
	st := saveStore(t)
	open := func(t *testing.T) (*Session, func(at int) *doc.Page) {
		s := openSecretForm(t, st)
		return s, func(at int) *doc.Page {
			page := s.Snapshot().State.Pages[at]
			edit(t, s, `{"type":"pages.delete","pages":["`+page.ID+`"]}`)
			return page
		}
	}
	t.Run("cut before", func(t *testing.T) {
		s, cut := open(t)
		filled := shownPage(t, st, s, 2)
		cut(1)
		page := cut(1)
		mark(t, s, 0, pdftest.SecretFields)
		apply(t, s)
		edit(t, s, copyOp(t, "", page))
		assert.Equal(t, map[string][]string{"name": {}, "again": {"10"}, "group.first": {}}, valuesOf(t, s, 0))
		assert.NotEqual(t, filled.pixels, shownPage(t, st, s, 0).pixels)
		hasNoValue(t, contents(t, saveRedacted(t, s).Snapshot().Path), "")
	})
	t.Run("filled in after it", func(t *testing.T) {
		s, cut := open(t)
		mark(t, s, 0, pdftest.SecretFields)
		apply(t, s)
		older := cut(2)
		fillIn(t, s, 1, "name", "Ada")
		page := cut(1)
		edit(t, s, copyOp(t, "", page, older))
		assert.Equal(t, []string{"Ada"}, fieldOf(t, s, 0, "name").Values)
		assert.Equal(t, []string{"Ada"}, fieldOf(t, s, 1, "name").Values)
		hasNoValue(t, contents(t, saveRedacted(t, s).Snapshot().Path), "")
	})
	t.Run("filled in and redacted again", func(t *testing.T) {
		s, cut := open(t)
		mark(t, s, 0, pdftest.SecretFields)
		apply(t, s)
		fillIn(t, s, 1, "name", "Quavondrel again")
		page := cut(2)
		mark(t, s, 1, [4]float64{60, 750, 260, 770})
		apply(t, s)
		edit(t, s, copyOp(t, "", page))
		assert.Empty(t, fieldOf(t, s, 0, "name").Values)
		hasNoValue(t, contents(t, saveRedacted(t, s).Snapshot().Path), "")
	})
}

// The page with the area can go before the document is saved. What it took from the other pages stays gone.
func TestValuesStayGoneWithoutTheRedactedPage(t *testing.T) {
	st := saveStore(t)
	s := openSecretForm(t, st)
	mark(t, s, 0, pdftest.SecretFields)
	apply(t, s)
	edit(t, s, `{"type":"pages.delete","pages":["`+s.Snapshot().State.Pages[0].ID+`"]}`)
	assertEmptied(t, s, 0)
	printed, err := s.printed(t.Context(), s.Snapshot().State, engine.Sheet{Pages: []int{0, 1}})
	require.NoError(t, err)
	hasNoValue(t, printed, "")
	next := saveRedacted(t, s)
	hasNoValue(t, contents(t, next.Snapshot().Path), "")
	awaitForm(t, next)
	assertEmptied(t, next, 0)
}

func TestFieldsOfOtherPagesOfTheirFileLoseTheirValueToo(t *testing.T) {
	for name, password := range map[string]string{"open": "", "protected": "open"} {
		t.Run("inserted into a document that is "+name, func(t *testing.T) {
			st := saveStore(t)
			data := pdftest.Questionnaire(0)
			if password != "" {
				data = encrypted(t, data, ciphers["AES-256"], password, model.PermissionsAll)
			}
			s := openEditing(t, st, data, password)
			awaitForm(t, s)
			fillIn(t, s, 0, "name", "Ada")
			edit(t, s, insertAfter(t, s, 2, pdftest.SecretForm()))
			awaitForms(t, s)
			mark(t, s, 3, pdftest.SecretFields)
			apply(t, s)
			assertEmptied(t, s, 4)
			next := saveRedacted(t, s)
			hasNoValue(t, contents(t, next.Snapshot().Path), password)
			awaitForms(t, next)
			assert.Equal(t, []string{"Ada"}, fieldOf(t, next, 1, "name").Values)
			assertEmptied(t, next, 4, copiedPage, "name", "story", "way")
			assert.True(t, fieldOf(t, next, 4, "total").Calculated)
			assert.False(t, fieldOf(t, next, 4, "double").Calculated)
		})
	}
	t.Run("copied", func(t *testing.T) {
		st := saveStore(t)
		s := openSecretForm(t, st)
		edit(t, s, copyOp(t, "", s.Snapshot().State.Pages[1]))
		mark(t, s, 1, pdftest.SecretFields)
		apply(t, s)
		assertEmptied(t, s, 0)
		assertEmptied(t, s, 2)
		next := saveRedacted(t, s)
		hasNoValue(t, contents(t, next.Snapshot().Path), "")
		awaitForm(t, next)
		assertEmptied(t, next, 0)
		assertEmptied(t, next, 2, copiedPage)
	})
}

// It would be back with the next change otherwise.
func TestACalculatedFieldThatIsRedactedStaysEmpty(t *testing.T) {
	st := saveStore(t)
	s := openSecretForm(t, st)
	mark(t, s, 1, [4]float64{60, 450, 260, 470})
	assert.Equal(t, 1, apply(t, s).Fields)
	assert.NotContains(t, valuesOf(t, s, 1), "again")
	fillIn(t, s, 1, "other", "20")
	assert.Empty(t, fieldOf(t, s, 2, "again").Values)
	assert.Equal(t, []string{"73539,25"}, fieldOf(t, s, 1, "total").Values)
	next := saveRedacted(t, s)
	awaitForm(t, next)
	fillIn(t, next, 1, "other", "30")
	assert.Empty(t, fieldOf(t, next, 2, "again").Values)
	assert.False(t, fieldOf(t, next, 2, "again").Calculated)
}

// Nobody read which of so many options showed the value.
func TestAListWithTooManyOptionsLosesThemAll(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, encrypted(t, pdftest.OddSecretForm("name", 5000), ciphers["AES-256"], "open", model.PermissionsAll), "open")
	awaitForm(t, s)
	assert.True(t, fieldOf(t, s, 1, "several").ReadOnly)
	mark(t, s, 0, pdftest.SecretFields)
	apply(t, s)
	next := saveRedacted(t, s)
	hasNoValue(t, contents(t, next.Snapshot().Path), "open")
	assert.Empty(t, pdftest.Mentions(t, contents(t, next.Snapshot().Path), "open", "More"))
	awaitForm(t, next)
	assert.Equal(t, 2, fieldOf(t, next, 1, "choice").Options)
}

// A total of totals tells about each of the numbers too.
func TestResultsOfResultsAreCounted(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Invoice(""), "")
	awaitForm(t, s)
	fillIn(t, s, 0, "price.1", "3")
	fillIn(t, s, 0, "count.1", "2")
	mark(t, s, 0, [4]float64{60, 676, 150, 694})
	found := apply(t, s)
	assert.Equal(t, 1, found.Fields)
	assert.Equal(t, 5, found.Results)
	assert.Equal(t, []string{"6"}, fieldOf(t, s, 0, "net").Values)
}

func TestAValueInThePropertiesIsTold(t *testing.T) {
	st := saveStore(t)
	s := openSecretForm(t, st)
	edit(t, s, `{"type":"meta.set","title":"Letter to `+pdftest.SecretWord+`"}`)
	mark(t, s, 0, pdftest.SecretFields)
	// A field on another page has the same value as one of those that go.
	assert.Equal(t, []string{"properties", "fields"}, apply(t, s).Stays.Found)
}

// Old objects are found wherever the file has them, also where no program looks for a value.
func TestAnOldFieldOrLookThatIsStillInTheFileStopsTheSaving(t *testing.T) {
	t.Cleanup(func() { beforeProof = func(data []byte) []byte { return data } })
	st := saveStore(t)
	original, _ := parsed(t, pdftest.SecretForm(), "")
	old := map[string]types.Object{"nothing": types.Dict{"FT": types.Name("Tx"), "T": types.StringLiteral("name")}}
	old["the field"] = fieldDicts(original, "name")[0]
	value, _, err := original.DereferenceStreamDict(fieldDicts(original, "story")[0]["V"])
	require.NoError(t, err)
	old["its long value"] = *value
	for name, object := range old {
		t.Run(name, func(t *testing.T) {
			beforeProof = func(data []byte) []byte { return data }
			s := openSecretForm(t, st)
			mark(t, s, 0, pdftest.SecretFields)
			putBack := func(data []byte) []byte {
				ctx, _ := parsed(t, data, "")
				ref, err := ctx.IndRefForNewObject(object)
				require.NoError(t, err)
				if name == "its long value" {
					fieldDicts(ctx, "other")[0]["RV"] = *ref
				} else {
					root, err := ctx.Catalog()
					require.NoError(t, err)
					form, err := ctx.DereferenceDict(root["AcroForm"])
					require.NoError(t, err)
					form["Fields"] = append(form["Fields"].(types.Array), *ref)
				}
				var out bytes.Buffer
				require.NoError(t, api.WriteContext(t.Context(), ctx, &out))
				return rewritten(t, out.Bytes(), "", "")
			}
			if name == "nothing" {
				beforeProof = putBack
				apply(t, s)
				s.StopRedactionCheck()
				_, err := s.Save(t.Context(), SaveOptions{Path: s.Snapshot().Path})
				require.NoError(t, err)
				return
			}
			applyWithLeftover(t, s, putBack)
			_, err := s.Save(t.Context(), SaveOptions{Path: s.Snapshot().Path})
			require.Equal(t, CodeRedact, code(err))
		})
	}
}

// A copied page keeps the place of a signature without its field, so no form leads there.
func TestASignatureThatIsLeftOnACopyStopsTheSaving(t *testing.T) {
	t.Cleanup(func() { beforeProof = func(data []byte) []byte { return data } })
	st := saveStore(t)
	s := openSecretForm(t, st)
	edit(t, s, copyOp(t, s.Snapshot().State.Pages[2].ID, s.Snapshot().State.Pages[1]))
	mark(t, s, 0, pdftest.SecretFields)
	applyWithLeftover(t, s, func(data []byte) []byte {
		ctx, _ := parsed(t, data, "")
		_, list := annotList(t, ctx, 4)
		found := 0
		for _, entry := range list {
			d, err := ctx.DereferenceDict(entry)
			require.NoError(t, err)
			if d["Parent"] == nil && d["T"] == nil {
				d["V"] = types.Dict{"Name": types.StringLiteral("Somebody")}
				found++
			}
		}
		require.Equal(t, 1, found)
		var out bytes.Buffer
		require.NoError(t, api.WriteContext(t.Context(), ctx, &out))
		return rewritten(t, out.Bytes(), "", "")
	})
	_, err := s.Save(t.Context(), SaveOptions{Path: s.Snapshot().Path})
	require.Equal(t, CodeRedact, code(err))
}

// The file still says what the value was before.
func TestTheOptionOfTheFileGoesWithTheOneThatWasChosenHere(t *testing.T) {
	st := saveStore(t)
	s := openSecretForm(t, st)
	fillIn(t, s, 1, "choice", "a")
	mark(t, s, 0, pdftest.SecretFields)
	apply(t, s)
	assert.Equal(t, 1, fieldOf(t, s, 1, "choice").Options)
	hasNone(t, contents(t, saveRedacted(t, s).Snapshot().Path), "")
}

func insertAfter(t *testing.T, s *Session, page int, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "other.pdf")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return `{"type":"pages.insert","after":"` + s.Snapshot().State.Pages[page].ID + `","from":{"kind":"file","path":"` + path + `"}}`
}

func TestAValueThatIsLeftStopsTheSaving(t *testing.T) {
	t.Cleanup(func() { beforeProof = func(data []byte) []byte { return data } })
	st := saveStore(t)
	for name, change := range map[string][2]string{
		"in the field":         {"/T(name)", "/DV(Quavondrel)/T(name)"},
		"in formatted text":    {"/T(story)", "/RV(Quavondrel)/T(story)"},
		"in its options":       {"(Another)", "(Quavondrel)"},
		"in a script of it":    {"/T(name)", "/AA<</K<</S/JavaScript/JS(Quavondrel)>>>>/T(name)"},
		"worked out once more": {"/T(name)", `/AA<</C<</S/JavaScript/JS(AFSimple_Calculate\("SUM", "other"\);)>>>>/T(name)`},
	} {
		t.Run(name, func(t *testing.T) {
			beforeProof = func(data []byte) []byte { return data }
			s := openSecretForm(t, st)
			mark(t, s, 0, pdftest.SecretFields)
			applyWithLeftover(t, s, func(data []byte) []byte { return rewritten(t, data, change[0], change[1]) })
			_, err := s.Save(t.Context(), SaveOptions{Path: s.Snapshot().Path})
			require.Equal(t, CodeRedact, code(err))
			assert.NotContains(t, err.Error(), pdftest.SecretWord)
			assert.Equal(t, pdftest.SecretForm(), contents(t, s.Snapshot().Path))
		})
	}
}

// rewritten puts something into the file and has PDFium write it again, so that nothing but the change is odd.
func rewritten(t *testing.T, data []byte, old, new string) []byte {
	t.Helper()
	require.True(t, old == "" || strings.Count(string(data), old) == 1, old)
	st := saveStore(t)
	s := openData(t, st, []byte(strings.Replace(string(data), old, new, 1)))
	whole, err := s.putTogether(t.Context(), s.Source(s.base))
	require.NoError(t, err)
	out := make([]byte, whole.Size())
	_, err = whole.ReadAt(out, 0)
	require.NoError(t, err)
	return out
}

// A form with too much in it can't be read, so nobody knows where else a field in an area shows its value.
func TestAFieldOfAFormThatCantBeReadIsNotRedacted(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.OddSecretForm(strings.Repeat("n", 5000), 0), "")
	_, err := s.formOf(t.Context(), s.base)
	require.Error(t, err)
	awaitTold(t)
	mark(t, s, 0, [4]float64{60, 90, 260, 120})
	assert.Zero(t, apply(t, s).Fields, "the text below the fields")
	mark(t, s, 0, pdftest.SecretFields)
	_, err = s.CheckRedaction(t.Context())
	assert.Equal(t, CodeRedact, code(err))
	assert.False(t, slices.ContainsFunc(s.Snapshot().State.Pages, func(p *doc.Page) bool { return len(p.Deleted) > 0 }))
}
