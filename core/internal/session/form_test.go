package session

import (
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

// openForm waits until everything about the form is known.
func openForm(t *testing.T, st *Store, data []byte) *Session {
	t.Helper()
	s := openData(t, st, data)
	awaitForm(t, s)
	return s
}

func awaitForm(t *testing.T, s *Session, source ...string) {
	t.Helper()
	form, err := s.formOf(t.Context(), append(source, s.base)[0])
	require.NoError(t, err)
	require.NotNil(t, form)
	awaitTold(t)
}

func awaitTold(t *testing.T) {
	t.Helper()
	stacks := make([]byte, 4<<20)
	await.Until(t, func() bool {
		return !strings.Contains(string(stacks[:runtime.Stack(stacks, true)]), "(*Session).readForm")
	}, "the form to be told")
}

func fieldsOf(t *testing.T, s *Session, page int) []Field {
	t.Helper()
	info, err := s.PageInfo(t.Context(), s.Snapshot().State.Pages[page].ID)
	require.NoError(t, err)
	return info.Fields
}

// fieldOf finds a field by its name, and a radio button by name=state.
func fieldOf(t *testing.T, s *Session, page int, name string) Field {
	t.Helper()
	name, on, _ := strings.Cut(name, "=")
	for _, f := range fieldsOf(t, s, page) {
		if f.Name == name && (on == "" || f.On == on) {
			return f
		}
	}
	require.Failf(t, "no such field", "%s on page %d", name, page+1)
	return Field{}
}

func fillOp(t *testing.T, id string, values ...string) []byte {
	t.Helper()
	op, err := json.Marshal(map[string]any{"type": "form.fill", "id": id, "values": append([]string{}, values...)})
	require.NoError(t, err)
	return op
}

func tryFill(t *testing.T, s *Session, page int, name string, values ...string) error {
	t.Helper()
	_, err := s.Edit(t.Context(), Mutation{BaseRev: s.Snapshot().Rev}, fillOp(t, fieldOf(t, s, page, name).ID, values...))
	return err
}

func fillIn(t *testing.T, s *Session, page int, name string, values ...string) {
	t.Helper()
	require.NoError(t, tryFill(t, s, page, name, values...))
}

type shot struct {
	pixels        []byte
	width, height int
}

// shownPage is the page as the window shows it, a pixel for each point.
func shownPage(t *testing.T, st *Store, s *Session, index int) shot {
	t.Helper()
	page, ok := st.TilePage(s.ID, s.Snapshot().State.Pages[index].ID)
	require.True(t, ok)
	p := shot{width: int(page.Width + 0.5), height: int(page.Height + 0.5)}
	p.pixels = make([]byte, p.width*p.height*4)
	hide := page.Hide
	if page.HideToo != nil {
		hide = slices.Concat(hide, page.HideToo())
	}
	require.NoError(t, st.Engine.With(t.Context(), page.Source, engine.Interactive, func(d engine.Doc) error {
		return d.Render(engine.RenderRequest{
			Page: page.Index, Rotation: page.Rotation, Hide: hide, States: page.States, Layer: page.Layer,
			W: p.width, H: p.height, Width: p.width, Height: p.height,
		}, p.pixels)
	}))
	return p
}

// colors counts the red, blue and dark points of a place in user space of an upright page.
func (p shot) colors(r [4]float64) (red, blue, dark int) {
	for y := p.height - int(r[3]); y < p.height-int(r[1]); y++ {
		for x := int(r[0]); x < int(r[2]); x++ {
			c := p.pixels[(y*p.width+x)*4:]
			switch b, g, r := c[0], c[1], c[2]; {
			case r > 200 && g < 60 && b < 60:
				red++
			case b > 200 && g < 60 && r < 60:
				blue++
			case r < 120 && g < 120 && b < 120:
				dark++
			}
		}
	}
	return red, blue, dark
}

func (p shot) ink(name string) int {
	_, _, dark := p.colors(pdftest.Questions()[name])
	return dark
}

func (p shot) isRed(name string, column int) bool {
	r := pdftest.Questions()[name]
	red, blue, _ := p.colors([4]float64{r[0] + float64(column)*40, r[1], r[2] + float64(column)*40, r[3]})
	return red > 300 && blue == 0
}

func TestEveryKindOfFieldIsFilledInWhileBrowsing(t *testing.T) {
	st := saveStore(t)
	s := openForm(t, st, pdftest.Questionnaire(0))
	untouched := shownPage(t, st, s, 0)
	written := func(name string, atLeast int) func(p shot) bool {
		return func(p shot) bool { return p.ink(name) >= untouched.ink(name)+atLeast }
	}
	for name, test := range map[string]struct {
		field          string
		values, stored []string
		shown          func(p shot) bool
	}{
		"text":                     {"name", []string{"Ada\tLovelace\n"}, []string{"Ada Lovelace "}, written("name", 100)},
		"text of another script":   {"name", []string{"Ада 愛"}, nil, written("name", 60)},
		"several lines":            {"story", []string{"one\r\ntwo"}, []string{"one\ntwo"}, written("story", 60)},
		"letters in boxes":         {"code", []string{"ABC123"}, nil, written("code", 100)},
		"a box with a look":        {"ticked", []string{"Yes"}, nil, func(p shot) bool { return p.isRed("ticked", 0) }},
		"a box without a look":     {"bare", []string{"Yes"}, nil, written("bare", 8)},
		"a radio button":           {"way=train", []string{"train"}, nil, func(p shot) bool { return p.isRed("way", 1) && !p.isRed("way", 0) }},
		"a drop-down":              {"color", []string{"g"}, nil, written("color", 30)},
		"a drop-down by its label": {"color", []string{"Green"}, []string{"g"}, written("color", 30)},
		"a drop-down with a text":  {"town", []string{"Berlin"}, nil, written("town", 30)},
		"a list":                   {"sizes", []string{"XL", "S"}, []string{"S", "XL"}, func(p shot) bool { return p.ink("sizes") > 0 }},
	} {
		t.Run(name, func(t *testing.T) {
			before := s.Snapshot()
			fillIn(t, s, 0, test.field, test.values...)
			if test.stored == nil {
				test.stored = test.values
			}
			assert.Equal(t, test.stored, fieldOf(t, s, 0, test.field).Values)
			p := shownPage(t, st, s, 0)
			assert.True(t, test.shown(p), "the page doesn't show it")
			for other := range pdftest.Questions() {
				if field, _, _ := strings.Cut(test.field, "="); other != field {
					assert.Equal(t, untouched.ink(other), p.ink(other), other)
				}
			}
			assert.True(t, s.Document()["dirty"].(bool))

			rev := s.Snapshot().Rev
			fillIn(t, s, 0, test.field, test.values...)
			assert.Equal(t, rev, s.Snapshot().Rev, "the same value again is no change")
			_, err := s.Undo(rev)
			require.NoError(t, err)
			assert.Equal(t, before.State, s.Snapshot().State)
			assert.Empty(t, fieldOf(t, s, 0, test.field).Values)
			assert.Equal(t, untouched.pixels, shownPage(t, st, s, 0).pixels)
		})
	}

	t.Run("and emptied again", func(t *testing.T) {
		for field, value := range map[string]string{
			"name": "Ada", "story": "x", "ticked": "Yes", "bare": "Yes", "color": "r", "town": "Ulm", "sizes": "M",
		} {
			fillIn(t, s, 0, field, value)
			if field == "sizes" {
				fillIn(t, s, 0, field)
			} else {
				fillIn(t, s, 0, field, "")
			}
			assert.Empty(t, fieldOf(t, s, 0, field).Values, field)
		}
		p := shownPage(t, st, s, 0)
		assert.False(t, p.isRed("ticked", 0))
		assert.Equal(t, untouched.ink("name"), p.ink("name"))
	})
}

func TestAFieldHasOneValueAtAllItsPlaces(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Questionnaire(0), "")
	awaitForm(t, s)
	second := s.Snapshot().State.Pages[1]
	edit(t, s, copyOp(t, second.ID, second))
	empty := shownPage(t, st, s, 2).ink("name")
	pages := s.Snapshot().State.Pages
	fillIn(t, s, 2, "name", "Ada")
	require.Len(t, pages, 4)
	for i, page := range s.Snapshot().State.Pages {
		assert.Equal(t, []string{"Ada"}, fieldOf(t, s, i, "name").Values)
		assert.Greater(t, shownPage(t, st, s, i).ink("name"), empty+20)
		assert.NotEqual(t, pages[i].Rev, page.Rev, "the picture is another one")
	}
	_, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	assert.Equal(t, pages, s.Snapshot().State.Pages, "one step for all")
}

// A page keeps its look while it is cut or in the clipboard, and its fields may have got other values since.
func TestAPageComesBackWithTheValuesOfTheDocument(t *testing.T) {
	st := saveStore(t)
	values := func(s *Session) (all [][]string) {
		for i := range s.Snapshot().State.Pages {
			all = append(all, fieldOf(t, s, i, "name").Values)
		}
		return all
	}
	all := func(value string, pages int) [][]string { return slices.Repeat([][]string{{value}}, pages) }
	open := func(t *testing.T) *Session {
		s := openEditing(t, st, pdftest.Questionnaire(0), "")
		awaitForm(t, s)
		return s
	}
	cut := func(s *Session, at int) *doc.Page {
		page := s.Snapshot().State.Pages[at]
		edit(t, s, `{"type":"pages.delete","pages":["`+page.ID+`"]}`)
		return page
	}

	t.Run("filled in meanwhile", func(t *testing.T) {
		s := open(t)
		empty := shownPage(t, st, s, 1).ink("name")
		page := cut(s, 1)
		fillIn(t, s, 0, "name", "Ada")
		edit(t, s, copyOp(t, "", page))
		assert.Equal(t, all("Ada", 3), values(s))
		assert.Greater(t, shownPage(t, st, s, 0).ink("name"), empty+20)
		fillIn(t, s, 0, "name", "Eve")
		edit(t, s, copyOp(t, "", page))
		assert.Equal(t, all("Eve", 4), values(s))
	})
	t.Run("emptied meanwhile", func(t *testing.T) {
		s := open(t)
		empty := shownPage(t, st, s, 1)
		fillIn(t, s, 0, "name", "Ada")
		page := s.Snapshot().State.Pages[1]
		fillIn(t, s, 2, "name", "")
		edit(t, s, copyOp(t, page.ID, page))
		assert.Empty(t, slices.Concat(values(s)...))
		assert.Equal(t, empty.pixels, shownPage(t, st, s, 2).pixels)
	})
	t.Run("the only page with a field keeps its value", func(t *testing.T) {
		s := open(t)
		fillIn(t, s, 0, "town", "Ulm")
		page := cut(s, 0)
		edit(t, s, copyOp(t, "", page))
		assert.Equal(t, []string{"Ulm"}, fieldOf(t, s, 0, "town").Values)
	})
	t.Run("two versions of it agree", func(t *testing.T) {
		s := open(t)
		fillIn(t, s, 0, "town", "Ulm")
		older := s.Snapshot().State.Pages[0]
		fillIn(t, s, 0, "town", "Hof")
		page := cut(s, 0)
		edit(t, s, copyOp(t, "", page, older))
		assert.Equal(t, []string{"Hof"}, fieldOf(t, s, 0, "town").Values)
		assert.Equal(t, []string{"Hof"}, fieldOf(t, s, 1, "town").Values)
		assert.Equal(t, shownPage(t, st, s, 0).ink("town"), shownPage(t, st, s, 1).ink("town"))
	})
}

// The bits of the file's permissions: 4 for changes, 6 for annotations, 9 for filling in and 11 for pages.
const (
	mayChange   = model.PermissionFlags(1 << 3)
	mayAnnotate = model.PermissionFlags(1 << 5)
	mayFill     = model.PermissionFlags(1 << 8)
	mayAssemble = model.PermissionFlags(1 << 10)
)

func TestWhatAProtectedFormAllows(t *testing.T) {
	for name, test := range map[string]struct {
		allowed   model.PermissionFlags
		fill, all bool
	}{
		"nothing":                 {0, false, false},
		"only pages":              {mayAssemble, false, false},
		"filling in":              {mayFill, true, false},
		"annotations":             {mayAnnotate, true, false},
		"changes":                 {mayChange, true, false},
		"everything there is":     {mayFill | mayAnnotate | mayChange | mayAssemble, true, true},
		"all but its own bit for": {mayAnnotate | mayChange | mayAssemble, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openForm(t, st, encrypted(t, pdftest.Questionnaire(0), ciphers["AES-256"], "", model.PermissionsNone|test.allowed))
			assert.Equal(t, test.fill, s.Document()["canFill"])
			assert.Equal(t, test.all, s.Document()["canEdit"])
			assert.Equal(t, !test.fill, fieldOf(t, s, 0, "town").ReadOnly)
			assert.Equal(t, test.all, s.SetMode(Edit) == nil)
			if !test.fill {
				assert.Equal(t, CodeNotAllowed, code(tryFill(t, s, 0, "town", "Ulm")))
				_, err := s.Undo(1)
				assert.Equal(t, CodeNotAllowed, code(err))
				return
			}
			fillIn(t, s, 0, "town", "Ulm")
			assert.True(t, s.Document()["canUndo"].(bool))
			_, err := s.Undo(2)
			require.NoError(t, err)
			assert.Empty(t, fieldOf(t, s, 0, "town").Values)
			assert.True(t, s.Document()["canRedo"].(bool))
			_, err = s.Redo(3)
			require.NoError(t, err)
			assert.Equal(t, []string{"Ulm"}, fieldOf(t, s, 0, "town").Values)

			require.NoError(t, s.Draft(4, []jsontext.Value{fillOp(t, fieldOf(t, s, 0, "town").ID, "Hof")}))
			refused := CodeNotAllowed
			if test.all {
				refused = ""
			}
			result := func(err error) string {
				if err == nil {
					return ""
				}
				return code(err)
			}
			assert.Equal(t, refused, result(s.Draft(4, []jsontext.Value{jsontext.Value(`{"type":"annot.clear"}`)})))
			assert.Equal(t, refused, result(tryEdit(t.Context(), s, addHighlight, false)))
			_, err = s.Mutate(t.Context(), Mutation{BaseRev: s.Snapshot().Rev, Fill: true}, operation(everyOperation["meta.set"]))
			assert.Equal(t, refused, result(err), "passed off as filling in")
		})
	}
}

func TestOnlyACertificationAgainstAnyChangeAsksBeforeFillingIn(t *testing.T) {
	for level := range 4 {
		t.Run(fmt.Sprint(level), func(t *testing.T) {
			st := saveStore(t)
			s := openForm(t, st, pdftest.Questionnaire(level))
			err := tryFill(t, s, 0, "town", "Ulm")
			if level != 1 {
				require.NoError(t, err)
				return
			}
			require.Equal(t, CodeSigned, code(err))
			_, err = s.Edit(t.Context(), Mutation{BaseRev: 1, ConfirmSigned: true}, fillOp(t, fieldOf(t, s, 0, "town").ID, "Ulm"))
			require.NoError(t, err)
			assert.NoError(t, tryFill(t, s, 0, "town", "Hof"), "asked once")
		})
	}
	t.Run("a form that Adobe keeps a copy of", func(t *testing.T) {
		st := saveStore(t)
		s := openForm(t, st, withXFA(pdftest.Questionnaire(3)))
		assert.Equal(t, CodeSigned, code(tryFill(t, s, 0, "town", "Ulm")))
	})
}

func withXFA(data []byte) []byte {
	const fonts = "/DR<</Font<</F1 3 0 R>>>>"
	return []byte(strings.Replace(string(data), fonts, "/XFA[(a)(b)]"+strings.Repeat(" ", len(fonts)-len("/XFA[(a)(b)]")), 1))
}

func TestFilledFieldsComeBackAfterACrash(t *testing.T) {
	for name, data := range map[string][]byte{
		"an open file":              pdftest.Questionnaire(0),
		"one that only allows that": encrypted(t, pdftest.Questionnaire(0), ciphers["AES-256"], "", model.PermissionsNone|mayFill),
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			st := keepingStore(t, root)
			s := openForm(t, st, data)
			fillIn(t, s, 0, "name", "Ada 愛")
			fillIn(t, s, 0, "sizes", "S", "XL")
			fillIn(t, s, 0, "way", "car")
			shown := shownPage(t, st, s, 0)
			require.NoError(t, s.Draft(s.Snapshot().Rev, []jsontext.Value{fillOp(t, fieldOf(t, s, 0, "town").ID, "Berlin")}))
			s, draftLost := cameBack(t, st, root)
			assert.False(t, draftLost)
			awaitForm(t, s)
			assert.Equal(t, []string{"Berlin"}, fieldOf(t, s, 0, "town").Values)
			_, err := s.Undo(s.Snapshot().Rev)
			require.NoError(t, err)
			assert.Equal(t, shown.pixels, shownPage(t, s.store, s, 0).pixels)
			assert.Equal(t, []string{"S", "XL"}, fieldOf(t, s, 0, "sizes").Values)
			assert.Equal(t, []string{"Ada 愛"}, fieldOf(t, s, 2, "name").Values)
			fillIn(t, s, 0, "way", "train")
			for s.Document()["canUndo"].(bool) {
				_, err := s.Undo(s.Snapshot().Rev)
				require.NoError(t, err)
			}
			assert.Empty(t, fieldOf(t, s, 0, "name").Values)
		})
	}
}

func TestAFormWithRestrictionsComesBackForReading(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openForm(t, st, encrypted(t, pdftest.Questionnaire(0), ciphers["AES-256"], "", model.PermissionsNone|mayFill))
	fillIn(t, s, 0, "name", "Ada")
	fillIn(t, s, 0, "town", "Ulm")
	_, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	s, _ = cameBack(t, st, root)
	assert.Equal(t, Browse, s.Document()["mode"])
	assert.True(t, s.Document()["canRedo"].(bool))
	_, err = s.Redo(s.Snapshot().Rev)
	require.NoError(t, err)
	awaitForm(t, s)
	assert.Equal(t, []string{"Ulm"}, fieldOf(t, s, 0, "town").Values)
}

func TestWhatCantBeFilledIn(t *testing.T) {
	st := saveStore(t)
	s := openForm(t, st, pdftest.Questionnaire(0))
	fillIn(t, s, 0, "way", "car")
	before := s.Snapshot()
	for name, test := range map[string]struct {
		field  string
		values []string
	}{
		"a field that is locked":         {"fixed", []string{"x"}},
		"more than the field takes":      {"code", []string{"1234567"}},
		"more than any field takes":      {"story", []string{strings.Repeat("x", 10_001)}},
		"several values for a text":      {"name", []string{"a", "b"}},
		"another state":                  {"ticked", []string{"No"}},
		"the state of off":               {"ticked", []string{"Off"}},
		"no option":                      {"color", []string{"blue"}},
		"no option of a list":            {"sizes", []string{"S", "XXL"}},
		"no button of a group":           {"way", []string{""}},
		"a character that no font draws": {"name", []string{"\U000F0000"}},
	} {
		err := tryFill(t, s, 0, test.field, test.values...)
		expected := CodeInvalid
		if name == "a character that no font draws" {
			expected = "UNENCODABLE"
		}
		assert.Equal(t, expected, code(err), name)
	}
	page := s.Snapshot().State.Pages[1].ID
	for name, op := range map[string]string{
		"a page without it":    fmt.Sprintf(`{"type":"form.fill","id":"%sa7","values":["x"]}`, page),
		"no page":              `{"type":"form.fill","id":"p0a0","values":["x"]}`,
		"no field":             `{"type":"form.fill","id":"x","values":["x"]}`,
		"no values":            fmt.Sprintf(`{"type":"form.fill","id":"%sa0"}`, page),
		"something it lacks":   fmt.Sprintf(`{"type":"form.fill","id":"%sa0","values":["x"],"look":{}}`, page),
		"a value of its own":   fmt.Sprintf(`{"type":"form.fill","id":"%sa0","values":[1]}`, page),
		"another one's number": fmt.Sprintf(`{"type":"form.fill","id":"%sa-1","values":["x"]}`, page),
	} {
		_, err := s.Edit(t.Context(), Mutation{BaseRev: before.Rev}, []byte(op))
		assert.Contains(t, []string{CodeInvalid, CodeNotFound}, code(err), name)
	}
	assert.Equal(t, before, s.Snapshot())
}

func TestValuesWithoutALookAreShown(t *testing.T) {
	st, sent := testStore(t)
	bare := strings.Replace(string(pdftest.BareForm()), "/NeedAppearances true", strings.Repeat(" ", 21), 1)
	s := openData(t, st, []byte(bare))
	look := pdftest.FormLooks()[0]
	id := s.Snapshot().State.Pages[0]
	ink := func() int { _, _, dark := shownPage(t, st, s, 0).colors(look.Rect); return dark }
	require.Zero(t, ink())
	s.FindForm()
	awaitForm(t, s)
	assert.Greater(t, ink(), 100)
	require.Len(t, sent.all(), 1)
	event := sent.all()[0]
	assert.Equal(t, doc.NormalForm, event["form"])
	assert.Equal(t, false, event["calculates"])
	assert.Equal(t, false, event["dirty"], "nobody changed anything")
	assert.Equal(t, 1, event["rev"])
	assert.NotEqual(t, id.Rev, event["pages"].([][5]any)[0][3], "or the old tiles stay")

	shown := s.Snapshot()
	fillIn(t, s, 0, "name", "Eve")
	_, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	assert.Equal(t, shown.State, s.Snapshot().State)
	assert.False(t, s.Document()["dirty"].(bool))
	for _, hidden := range pdftest.FormUnseen() {
		_, _, dark := shownPage(t, st, s, 0).colors(hidden.Rect)
		assert.Zero(t, dark, hidden.Name)
	}
}

func TestTheLookOfValuesReachesEveryState(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, []byte(strings.Replace(string(pdftest.BareForm()), "/NeedAppearances true", strings.Repeat(" ", 21), 1)), "")
	edit(t, s, addHighlight)
	save(t, s, SaveOptions{})
	edit(t, s, `{"type":"pages.delete","pages":["P1"]}`)
	awaitForm(t, s)
	assert.True(t, s.Document()["dirty"].(bool))
	ink := func() int { _, _, dark := shownPage(t, st, s, 0).colors(pdftest.FormLooks()[0].Rect); return dark }
	now := ink()
	assert.Greater(t, now, 100)
	_, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	assert.False(t, s.Document()["dirty"].(bool), "this is what was saved")
	revs := map[int]bool{s.Snapshot().State.Pages[0].Rev: true}
	_, err = s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	assert.Equal(t, now, ink())
	assert.False(t, revs[s.Snapshot().State.Pages[0].Rev], "without the highlight it looks different")
}

// A field can also have places that are hidden.
func TestAHiddenPlaceStaysHidden(t *testing.T) {
	st := saveStore(t)
	data := strings.Replace(string(pdftest.Form()), "/T(unseen 0)", "/T(name)    ", 1)
	s := openForm(t, st, []byte(data))
	fillIn(t, s, 0, "name", "Eve")
	hidden := pdftest.FormUnseen()[0]
	red, _, dark := shownPage(t, st, s, 0).colors(hidden.Rect)
	assert.Zero(t, red+dark)
	names := 0
	for _, f := range fieldsOf(t, s, 0) {
		if f.Name == "name" {
			names++
		}
	}
	assert.Equal(t, 1, names)

	shown := fieldOf(t, s, 0, "name").Rect
	undone, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	assert.Equal(t, []Place{{s.Snapshot().State.Pages[0].ID, &shown}}, undone.Places, "the view can't go to a hidden one")
}

// LaTeX has no look for a button that is off, not even an empty one, so all of it would go.
func TestARadioGroupFromLaTeX(t *testing.T) {
	st := saveStore(t)
	s := openForm(t, st, pdftest.LaTeXForm())
	first, second := [4]float64{150, 660, 300, 674}, [4]float64{150, 640, 300, 654}
	frame := func(r [4]float64) (red, dark int) { red, _, dark = shownPage(t, st, s, 0).colors(r); return red, dark }
	buttons := slices.DeleteFunc(fieldsOf(t, s, 0), func(f Field) bool { return f.Name != "way" })
	require.Len(t, buttons, 2)
	for i, chosen := range []int{0, 1, 0} {
		_, err := s.Edit(t.Context(), Mutation{BaseRev: s.Snapshot().Rev}, fillOp(t, buttons[chosen].ID, buttons[chosen].On))
		require.NoError(t, err)
		on, off := first, second
		if chosen == 1 {
			on, off = second, first
		}
		red, dark := frame(on)
		assert.Greater(t, red, 100, "%d: the frame of the chosen one", i)
		assert.Greater(t, dark, 10, "%d: its mark", i)
		red, dark = frame(off)
		assert.Greater(t, red, 100, "%d: the frame of the other", i)
		assert.Zero(t, dark, "%d: no mark", i)
	}
}

func TestFieldsAreDescribedForTheWindow(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Questionnaire(0), "")
	awaitForm(t, s)
	edit(t, s, rotateFirst)
	name := fieldOf(t, s, 0, "name")
	page := s.Snapshot().State.Pages[0]
	assert.Equal(t, Field{
		ID: page.ID + "a0", Name: "name", Label: "Your name", Type: doc.TextField, Values: []string{}, Color: "#000000",
		Rect: [4]float64{740, 60, 20, 200}, Turns: 1, Size: 12,
	}, name)
	var order []string
	for _, f := range fieldsOf(t, s, 0) {
		order = append(order, f.Name)
	}
	assert.Equal(t, []string{"name", "story", "code", "ticked", "bare", "way", "way", "color", "town", "sizes", "fixed"}, order)
	code := fieldOf(t, s, 0, "code")
	assert.Equal(t, []int{6, 6}, []int{code.Comb, code.MaxLength})
	assert.True(t, fieldOf(t, s, 0, "story").Multiline)
	assert.True(t, fieldOf(t, s, 0, "town").Editable)
	assert.True(t, fieldOf(t, s, 0, "sizes").Multi)
	assert.Equal(t, 4, fieldOf(t, s, 0, "sizes").Options)
	assert.True(t, fieldOf(t, s, 0, "way").KeepsOne)
	assert.True(t, fieldOf(t, s, 0, "fixed").ReadOnly)
	options, err := s.FieldOptions(t.Context(), fieldOf(t, s, 0, "color").ID)
	require.NoError(t, err)
	assert.Equal(t, []doc.Option{{Export: "r", Label: "Red"}, {Export: "g", Label: "Green"}}, options)
}

const unknownScript = `event.value = 1`

func TestAnInvoiceCalculatesItself(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openForm(t, st, pdftest.Invoice(unknownScript))
	assert.True(t, s.Document()["calculates"].(bool), "there is a script nobody runs")
	values := func(s *Session, names ...string) (list []string) {
		for _, name := range names {
			list = append(list, append(fieldOf(t, s, 0, name).Values, "")[0])
		}
		return list
	}
	totals := []string{"total.1", "total.2", "net", "average", "smallest", "largest"}
	fillIn(t, s, 0, "price.1", "1.250,5")
	fillIn(t, s, 0, "count.1", "2")
	first := s.Snapshot()
	assert.Equal(t, []string{"2501", "0", "2501", "833,666666666667", "0", "2501"}, values(s, totals...))
	fillIn(t, s, 0, "price.2", "100")
	fillIn(t, s, 0, "count.2", "-3")
	assert.Equal(t, []string{"2501", "-300", "2201", "733,666666666667", "-300", "2501"}, values(s, totals...))
	assert.Equal(t, CodeInvalid, code(tryFill(t, s, 0, "net", "1")), "the form does that")
	assert.True(t, fieldOf(t, s, 0, "net").ReadOnly)
	assert.False(t, fieldOf(t, s, 0, "extra").ReadOnly, "although the form locks it")
	fillIn(t, s, 0, "extra", "by hand")

	// The numbers are drawn as "2.201,00" and the like, all at the right.
	ink := func(s *Session, name string) int {
		r := fieldOf(t, s, 0, name).Rect
		_, _, dark := shownPage(t, s.store, s, 0).colors([4]float64{r[0] + 2, 842 - r[1] - r[3] + 2, r[0] + r[2] - 2, 842 - r[1] - 2})
		return dark
	}
	net := ink(s, "net")
	assert.Greater(t, net, ink(s, "smallest")/2)
	shown := shownPage(t, st, s, 0)

	s, _ = cameBack(t, st, root)
	awaitForm(t, s)
	assert.Equal(t, "2201", values(s, "net")[0])
	assert.Equal(t, shown.pixels, shownPage(t, s.store, s, 0).pixels)
	for range 3 {
		_, err := s.Undo(s.Snapshot().Rev)
		require.NoError(t, err)
	}
	assert.Equal(t, "2501", values(s, "net")[0], "a result is undone with what caused it")
	assert.Equal(t, len(first.State.Pages[0].Changed), len(s.Snapshot().State.Pages[0].Changed))
}
