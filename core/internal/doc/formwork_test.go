package doc

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var twoDecimals = &NumberFormat{Decimals: 2, Thousands: ",", Decimal: "."}

func onePage(f FormField, places int) Form {
	spots := []Spot{}
	for i := range places {
		f.Places = append(f.Places, Place{Index: i})
		spots = append(spots, Spot{0, i})
	}
	return Form{Kind: NormalForm, Fields: []FormField{f}, Pages: [][]Spot{spots}}
}

func TestAVeryLongNumberIsText(t *testing.T) {
	for _, digits := range []int{maxNumber, maxNumber + 1, 60_000} {
		value := strings.Repeat("7", digits)
		f := FormField{Name: "a", Type: TextField, Format: twoDecimals, Values: []string{value}}
		text, _ := f.shown(f.Values)
		amount := f.amount([]string{strings.Repeat("0", digits-1) + "7"})
		if digits <= maxNumber {
			assert.True(t, strings.HasSuffix(text, ",777.00"))
			assert.InDelta(t, 7.0, amount, 0)
			continue
		}
		assert.Empty(t, text)
		assert.Zero(t, amount)
		assert.Equal(t, value, f.Typed(value))
	}
}

func TestTheLargestResultsAreNumbers(t *testing.T) {
	for _, factors := range [][2]string{{"1" + strings.Repeat("0", 150), "-1" + strings.Repeat("0", 158)}, {"0." + strings.Repeat("0", 160) + "7", "0." + strings.Repeat("0", 150) + "123456789012345"}} {
		form := sheet(map[int]Formula{2: {Product, []int{0, 1}}, 3: {Sum, []int{2}}}, 2, 3)
		form.Fields[1].Values = []string{factors[1]}
		form.Fields[2].Format = twoDecimals
		op, err := fillAt(formEnv(t, 1, *form), 0, 0, factors[0])
		require.NoError(t, err)
		product := resultOf(op, "c")
		require.Len(t, product, 1)
		assert.Greater(t, len(product[0]), 300)
		assert.NotEmpty(t, op.Fields[1].Shown)
		assert.Equal(t, product, resultOf(op, "d"), "it counts in the next one")
	}
}

func TestAFieldIsReadOnceForAllFormulas(t *testing.T) {
	const formulas, inputs = 50, 200
	form := &Form{Kind: NormalForm, Fields: []FormField{{Name: "a", Type: TextField}}}
	for i := range formulas {
		all := slices.Repeat([]int{0}, inputs)
		if i > 0 {
			all[0] = i // the result before this one
		}
		form.Fields = append(form.Fields, FormField{Name: fmt.Sprint(i), Type: TextField, Formula: &Formula{Sum, all}})
		form.Order = append(form.Order, i+1)
	}
	asked := map[int]int{}
	results := form.calculate(func(field int) ([]string, bool) {
		asked[field]++
		return []string{"1"}, true
	})
	assert.Equal(t, "200", results[1])
	assert.Equal(t, fmt.Sprint(200+199*(formulas-1)), results[formulas])
	for field, times := range asked {
		assert.LessOrEqual(t, times, 2, "field %d", field)
	}
}

func TestAResultReplacesTheValueThatCountedBefore(t *testing.T) {
	form := sheet(map[int]Formula{1: {Sum, []int{2}}, 2: {Sum, []int{0}}, 3: {Sum, []int{2}}}, 1, 2, 3)
	form.Fields[2].Values = []string{"5"}
	op, err := fillAt(formEnv(t, 1, *form), 0, 0, "7")
	require.NoError(t, err)
	assert.Equal(t, []string{"5"}, resultOf(op, "b"))
	assert.Equal(t, []string{"7"}, resultOf(op, "d"))
}

// The text of a number is made anew each time it is worked out.
func TestAValueIsWorkedOutOnceForAllItsPlaces(t *testing.T) {
	form := onePage(FormField{Name: "a", Type: TextField, Format: twoDecimals, Values: []string{"-1234.5"}}, 100)
	env := formEnv(t, 3, form)
	for _, page := range env.State.Pages {
		page.Index = 0
	}
	same := func(places []Override, want int) {
		t.Helper()
		require.Len(t, places, want)
		for i := range places {
			require.Equal(t, "-1,234.50", places[i].Annot.Field.Shown)
			assert.Same(t, unsafe.StringData(places[0].Annot.Field.Shown), unsafe.StringData(places[i].Annot.Field.Shown))
		}
	}
	var places []Override
	for _, place := range form.Unseen() {
		places = append(places, place)
	}
	same(places, 100)

	h := NewHistory(env.State)
	require.True(t, h.ShowFields("s1", [][]Override{places}))
	places = nil
	for _, page := range h.State().Pages {
		assert.Equal(t, page.AnnotID(7), page.Changed[7].Annot.ID)
		places = append(places, page.Changed...)
	}
	same(places, 300)

	form.Fields[0].Values = nil
	op, err := fillAt(env, 0, 0, "-1234.5")
	require.NoError(t, err)
	env.State, _, err = op.Apply(env.State, &IDs{})
	require.NoError(t, err)
	insert := &PagesInsert{}
	for i := range 5 {
		insert.Pages = append(insert.Pages, InsertedPage{ID: fmt.Sprint("n", i), Source: "s1"})
	}
	env.agree(insert)
	places = nil
	for _, page := range insert.Pages {
		places = append(places, page.Changed...)
	}
	same(places, 500)
}

func TestTextAtTooManyPlacesIsRefused(t *testing.T) {
	const places = 1000
	for name, test := range map[string]struct {
		field FormField
		value func(size int) string
	}{
		"text": {FormField{Type: TextField}, func(size int) string { return strings.Repeat("x", size) }},
		"list": {FormField{Type: ListField, Options: []Option{
			{Export: "short", Label: "x"}, {Export: "long", Label: strings.Repeat("x", maxFilledLetters/places)},
		}}, func(int) string { return "short" }},
	} {
		t.Run(name, func(t *testing.T) {
			test.field.Name = "a"
			_, err := fillAt(formEnv(t, 1, onePage(test.field, places)), 0, 0, test.value(maxFilledLetters/places+1))
			assert.Equal(t, CodeTooMany, codeOf(err))
			_, err = fillAt(formEnv(t, 1, onePage(test.field, places/2)), 0, 0, test.value(maxFilledLetters/places+1))
			assert.NoError(t, err)
		})
	}
}

func TestPlacesAreOnlyCollectedUntilTheyAreTooMany(t *testing.T) {
	const places, pages = 5000, 100
	env := formEnv(t, pages, onePage(FormField{Name: "a", Type: TextField}, places))
	for _, page := range env.State.Pages {
		page.Index = 0
	}
	_, err := fillAt(env, 0, 0, "x")
	assert.Equal(t, CodeTooMany, codeOf(err))
	form, err := env.Form(env.State.Pages[0])
	require.NoError(t, err)
	assert.LessOrEqual(t, len(env.filled("s1", &form.Fields[0], []string{"x"}).Places), maxFilledPlaces+1)
}
