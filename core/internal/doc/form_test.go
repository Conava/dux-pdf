package doc

import (
	"encoding/json/v2"
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func formEnv(t *testing.T, pages int, form Form) Env {
	t.Helper()
	state, err := NewState("s1", make([]Box, pages), Meta{}, nil)
	require.NoError(t, err)
	return Env{State: state, Form: func(*Page) (*Form, error) { return &form, nil }}
}

func fillAt(env Env, page, index int, values ...string) (*FormFill, error) {
	raw, _ := json.Marshal(map[string]any{"type": "form.fill", "id": env.State.Pages[page].AnnotID(index), "values": values})
	op, err := Decode(raw, env)
	if err != nil {
		return nil, err
	}
	return op.(*FormFill), nil
}

// A list can have thousands of options, and each place of it is in the record.
func TestARecordHasTheOptionsInSight(t *testing.T) {
	const count, rows = 5000, 6
	list := FormField{Name: "list", Type: ListField, Places: []Place{{Look: FieldLook{Rect: [4]float64{0, 0, 100, 60}, Size: 10}}}}
	for i := range count {
		list.Options = append(list.Options, Option{Export: fmt.Sprint(i), Label: fmt.Sprint("Option ", i)})
	}
	form := Form{Kind: NormalForm, Fields: []FormField{list}, Pages: [][]Spot{{{0, 0}}}}
	for _, chosen := range []int{0, 3, 2500, count - 1} {
		op, err := fillAt(formEnv(t, 1, form), 0, 0, fmt.Sprint(chosen))
		require.NoError(t, err)
		options := op.Fields[0].Places[0].Options
		assert.Less(t, len(options), 4*rows)
		first := min(chosen, count-rows)
		if chosen < rows {
			first = 0
		}
		for i := first; i < min(first+rows, count); i++ {
			assert.Contains(t, options, list.Options[i], "%d is in sight with %d chosen", i, chosen)
		}
	}
}

func TestAFieldWithTooManyPlacesIsRefused(t *testing.T) {
	field := FormField{Name: "a", Type: TextField}
	page := []Spot{}
	for i := range 10_000 {
		field.Places = append(field.Places, Place{Index: i})
		page = append(page, Spot{0, i})
	}
	form := Form{Kind: NormalForm, Fields: []FormField{field}, Pages: [][]Spot{page}}
	env := formEnv(t, 1, form)
	op, err := fillAt(env, 0, 0, "x")
	require.NoError(t, err)
	next, _, err := op.Apply(env.State, &IDs{})
	require.NoError(t, err)
	assert.Len(t, next.Pages[0].Changed, 10_000)
	for range 2 {
		copied := *env.State.Pages[0]
		copied.ID = newID("p")
		env.State.Pages = append(env.State.Pages, &copied)
	}
	_, err = fillAt(env, 0, 0, "x")
	assert.Equal(t, CodeTooMany, codeOf(err))
}

func TestATextIsStoredWithoutControlCharacters(t *testing.T) {
	form := Form{Kind: NormalForm, Pages: [][]Spot{{{0, 0}, {1, 0}}}, Fields: []FormField{
		{Name: "line", Type: TextField, Places: []Place{{Index: 0}}},
		{Name: "lines", Type: TextField, Places: []Place{{Index: 1, Look: FieldLook{Multiline: true}}}},
	}}
	for index, want := range []string{"a b c", "a b\nc"} {
		op, err := fillAt(formEnv(t, 1, form), 0, index, "a\tb\x01\r\nc")
		require.NoError(t, err)
		assert.Equal(t, []string{want}, op.Fields[0].Values)
	}
}

// Records can be damaged in ways that still are JSON.
func TestARecordThatDoesNotFitTheDocumentIsRefused(t *testing.T) {
	env := formEnv(t, 1, Form{})
	page := env.State.Pages[0].ID
	env.State.Pages[0].Deleted = []int{4}
	fill := func(places ...FilledPlace) *FormFill {
		return &FormFill{Fields: []FilledField{{Name: "a", Type: TextField, Values: []string{"x"}, Places: places}}}
	}
	_, _, err := fill(FilledPlace{Page: page, Index: 3, Drawn: true}).Apply(env.State, &IDs{})
	require.NoError(t, err)
	for name, op := range map[string]*FormFill{
		"no field":        {},
		"no place":        fill(),
		"no page":         fill(FilledPlace{Page: "p0"}),
		"a deleted place": fill(FilledPlace{Page: page, Index: 4}),
		"one place twice": fill(FilledPlace{Page: page, Index: 3}, FilledPlace{Page: page, Index: 3}),
		"no index":        fill(FilledPlace{Page: page, Index: -1}),
		"no number":       fill(FilledPlace{Page: page, Drawn: true, Look: FieldLook{Size: math.NaN()}}),
	} {
		next, _, err := op.Apply(env.State, &IDs{})
		assert.Error(t, err, name)
		assert.Nil(t, next, name)
	}
}
