package session

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func resetOp(t *testing.T, id string) []byte {
	t.Helper()
	op, err := json.Marshal(map[string]any{"type": "form.reset", "id": id})
	require.NoError(t, err)
	return op
}

func press(t *testing.T, s *Session, button string) {
	t.Helper()
	_, err := s.Edit(t.Context(), Mutation{BaseRev: s.Snapshot().Rev}, resetOp(t, fieldOf(t, s, 0, button).ID))
	require.NoError(t, err)
}

func presses(t *testing.T, s *Session) map[string]string {
	t.Helper()
	found := map[string]string{}
	for _, f := range fieldsOf(t, s, 0) {
		if f.Type == "button" {
			found[f.Name] = string(f.Press)
		}
	}
	return found
}

// valuesOfButtons has the values of every field that isn't a button, a radio button's from its group.
func valuesOfButtons(t *testing.T, s *Session) map[string][]string {
	t.Helper()
	found := map[string][]string{}
	for _, f := range fieldsOf(t, s, 0) {
		if f.Type != "button" && f.Type != "signature" {
			found[f.Name] = f.Values
		}
	}
	return found
}

func buttonValues(changed map[string][]string) map[string][]string {
	values := map[string][]string{
		"name": {"typed"}, "plain": {"written"}, "agree": {}, "way": {"b"}, "color": {"Green"}, "sizes": {"L"},
		"fixed": {"stays"}, "kept": {"keep"}, "first": {"1"}, "second": {"2"}, "total": {"3"},
		"group.x": {"in x"}, "group.y": {"in y"},
	}
	for name, value := range changed {
		values[name] = value
	}
	return values
}

func TestAPushButtonSaysWhatItDoes(t *testing.T) {
	want := map[string]string{
		"save": "saveAs", "print": "print", "print too": "print", "reset": "reset", "reset some": "reset",
		"reset others": "reset", "script": "", "link": "", "submit": "", "program": "", "hide": "", "next page": "",
		"locked button": "", "scripted then print": "print", "silent": "",
	}
	s := openForm(t, saveStore(t), pdftest.Buttons())
	assert.Equal(t, want, presses(t, s))

	// Saving and printing don't change the document, so only resetting goes where filling in isn't allowed.
	closed := openForm(t, saveStore(t), encrypted(t, pdftest.Buttons(), ciphers["AES-256"], "", model.PermissionsNone))
	for name, does := range want {
		if does == "reset" {
			want[name] = ""
		}
	}
	assert.Equal(t, want, presses(t, closed))
}

func TestAResetButtonPutsTheDefaultsBackInOneStep(t *testing.T) {
	for button, changed := range map[string]map[string][]string{
		"reset": {
			"name": {"Default name"}, "plain": {}, "agree": {"Yes"}, "way": {"a"}, "color": {"Red"}, "sizes": {"S", "M"},
			"kept": {"kept default"}, "first": {"10"}, "second": {"20"}, "total": {"30"}, "group.x": {}, "group.y": {"why"},
		},
		"reset some": {"name": {"Default name"}, "agree": {"Yes"}, "group.x": {}, "group.y": {"why"}},
		"reset others": {
			"name": {"Default name"}, "plain": {}, "agree": {"Yes"}, "way": {"a"}, "color": {"Red"}, "sizes": {"S", "M"},
			"first": {"10"}, "second": {"20"}, "total": {"30"}, "group.x": {},
		},
	} {
		t.Run(button, func(t *testing.T) {
			s := openForm(t, saveStore(t), pdftest.Buttons())
			require.Equal(t, buttonValues(nil), valuesOfButtons(t, s))
			press(t, s, button)
			assert.Equal(t, buttonValues(changed), valuesOfButtons(t, s))

			rev := s.Snapshot().Rev
			press(t, s, button)
			assert.Equal(t, rev, s.Snapshot().Rev, "there is nothing left to reset")

			_, err := s.Undo(rev)
			require.NoError(t, err)
			assert.Equal(t, buttonValues(nil), valuesOfButtons(t, s))
			assert.False(t, s.Document()["canUndo"].(bool))

			_, err = s.Redo(s.Snapshot().Rev)
			require.NoError(t, err)
			again := saveForm(t, s, "")
			assert.Equal(t, buttonValues(changed), valuesOfButtons(t, again))
		})
	}
}

func TestOnlyAResetButtonResets(t *testing.T) {
	s := openForm(t, saveStore(t), pdftest.Buttons())
	for _, name := range []string{"save", "script", "name"} {
		_, err := s.Edit(t.Context(), Mutation{BaseRev: 1}, resetOp(t, fieldOf(t, s, 0, name).ID))
		assert.Equal(t, CodeInvalid, code(err), name)
	}
}

func TestAResetAsksBeforeItBreaksASignature(t *testing.T) {
	s := openForm(t, saveStore(t), pdftest.CertifiedButtons())
	id := fieldOf(t, s, 0, "reset").ID
	_, err := s.Edit(t.Context(), Mutation{BaseRev: 1}, resetOp(t, id))
	require.Equal(t, CodeSigned, code(err))
	_, err = s.Edit(t.Context(), Mutation{BaseRev: 1, ConfirmSigned: true}, resetOp(t, id))
	require.NoError(t, err)
	assert.Equal(t, []string{"Default name"}, fieldOf(t, s, 0, "name").Values)
}

func TestAResetComesBackAfterACrash(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openForm(t, st, pdftest.Lengthless())
	press(t, s, "reset")
	want := valuesOfButtons(t, s)
	s, _ = cameBack(t, st, root)
	awaitForm(t, s)
	assert.Equal(t, want, valuesOfButtons(t, s))
	assert.Equal(t, []string{"Default name"}, want["name"])
}

// Its streams end where their data says, also where that is a line break.
func TestAFormWithoutStreamLengthsIsFilledInAndSaved(t *testing.T) {
	check := func(t *testing.T, s *Session) {
		t.Helper()
		assert.Equal(t, []string{"Ada"}, fieldOf(t, s, 0, "name").Values)
		assert.Equal(t, []string{"Yes"}, fieldOf(t, s, 0, "agree").Values)
		assert.Equal(t, []string{"Buttons"}, textOf(t, s.store, s.Source(s.base), 0))
	}
	t.Run("added to", func(t *testing.T) {
		data := pdftest.Lengthless()
		s := openForm(t, saveStore(t), data)
		fillIn(t, s, 0, "name", "Ada")
		fillIn(t, s, 0, "agree", "Yes")
		again := saveForm(t, s, "")
		check(t, again)
		assert.True(t, bytes.HasPrefix(contents(t, again.Snapshot().Path), data), "the file it was added to has changed")
		fillIn(t, again, 0, "plain", "once more")
		assert.Equal(t, []string{"once more"}, fieldOf(t, saveForm(t, again, ""), 0, "plain").Values)
	})
	t.Run("written anew", func(t *testing.T) {
		s := inserted(t, pdftest.LengthlessOpen(), pdftest.Text(1))
		fillIn(t, s, 0, "name", "Ada")
		fillIn(t, s, 0, "agree", "Yes")
		edit(t, s, `{"type":"pages.move","pages":["P1"],"before":"P0"}`)
		again := saveForm(t, s, "")
		assert.Equal(t, []string{"Ada"}, fieldOf(t, again, 1, "name").Values)
		assert.Equal(t, []string{"Yes"}, fieldOf(t, again, 1, "agree").Values)
	})
}

func TestWhatAResetLeaves(t *testing.T) {
	for name, test := range map[string]struct {
		data    []byte
		refused string
		want    map[string][]string
	}{
		"a file that allows nothing": {
			data:    encrypted(t, pdftest.Buttons(), ciphers["AES-256"], "", model.PermissionsNone),
			refused: CodeNotAllowed,
			want:    map[string][]string{"name": {"typed"}, "plain": {"written"}},
		},
		"a field that a signature locks": {
			data: pdftest.LockedButtons(),
			want: map[string][]string{"name": {"Default name"}, "plain": {}, "kept": {"keep"}},
		},
		"defaults that can't be used": {
			data: pdftest.UnusableDefaults(),
			want: map[string][]string{
				"no such option": {}, "not in the list": {}, "too long for it": {}, "too long to hold": {},
				"no such state": {}, "one stays": {}, "may be empty": {},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := openForm(t, saveStore(t), test.data)
			// A reset that isn't allowed has no button to get its id from.
			_, err := s.Edit(t.Context(), Mutation{BaseRev: 1, ConfirmSigned: true}, resetOp(t, fieldOf(t, s, 0, "reset").ID))
			if test.refused == "" {
				require.NoError(t, err)
			} else {
				assert.Equal(t, test.refused, code(err))
			}
			values := valuesOfButtons(t, s)
			for field, value := range test.want {
				assert.ElementsMatch(t, value, values[field], field)
			}
		})
	}
}

// shownStates are those of the places of a radio group and its value, as the file has them.
func shownStates(t *testing.T, path, group string) (value string, states []string) {
	t.Helper()
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	require.NoError(t, err)
	conf.Cmd = model.LISTINFO
	ctx, err := api.ReadContext(context.Background(), bytes.NewReader(contents(t, path)), conf)
	require.NoError(t, err)
	root, err := ctx.Catalog()
	require.NoError(t, err)
	form, err := ctx.DereferenceDict(root["AcroForm"])
	require.NoError(t, err)
	fields, err := ctx.DereferenceArray(form["Fields"])
	require.NoError(t, err)
	for _, entry := range fields {
		field, err := ctx.DereferenceDict(entry)
		require.NoError(t, err)
		if name := field.StringEntry("T"); name == nil || *name != group {
			continue
		}
		if v := field.NameEntry("V"); v != nil {
			value = *v
		}
		kids, err := ctx.DereferenceArray(field["Kids"])
		require.NoError(t, err)
		for _, kid := range kids {
			widget, err := ctx.DereferenceDict(kid)
			require.NoError(t, err)
			require.NotNil(t, widget.NameEntry("AS"))
			states = append(states, *widget.NameEntry("AS"))
		}
	}
	return value, states
}

func TestAResetClearsRadioButtonsThatAClickCannot(t *testing.T) {
	s := openForm(t, saveStore(t), pdftest.UnusableDefaults())
	press(t, s, "reset")
	assert.Empty(t, fieldOf(t, s, 0, "one stays").Values)

	_, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	assert.Equal(t, []string{"b"}, fieldOf(t, s, 0, "one stays").Values)
	assert.False(t, s.Document()["canUndo"].(bool))

	_, err = s.Redo(s.Snapshot().Rev)
	require.NoError(t, err)
	saved := saveForm(t, s, "")
	assert.Empty(t, fieldOf(t, saved, 0, "one stays").Values)
	value, states := shownStates(t, saved.Snapshot().Path, "one stays")
	assert.Equal(t, "Off", value)
	assert.Equal(t, []string{"Off", "Off"}, states)
}
