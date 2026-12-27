package doc

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	german  = &NumberFormat{Decimals: 2, Thousands: ".", Decimal: ","}
	english = &NumberFormat{Decimals: 2, Thousands: ",", Decimal: "."}
)

func TestANumberIsReadAsPeopleWriteIt(t *testing.T) {
	euro := &NumberFormat{Decimals: 2, Thousands: ".", Decimal: ",", Currency: " €"}
	rand := &NumberFormat{Decimals: 2, Thousands: ",", Decimal: ".", Currency: "R 1", CurrencyBefore: true}
	bad := math.NaN()
	for _, test := range []struct {
		text   string
		format *NumberFormat
		want   float64
	}{
		{"12", nil, 12},
		{" -3.5 ", nil, -3.5},
		{"+3", nil, 3},
		{"2,5", nil, 2.5},
		{".5", nil, 0.5},
		{"1,234.5", nil, 1234.5},
		{"1.234,5", nil, 1234.5},
		{"1,234,567", nil, 1234567},
		{"1'234.5", nil, 1234.5},
		{"1 234,5", nil, 1234.5},
		{"1\u00a0234", nil, 1234},
		{"€ 5", nil, 5},
		{"5€", nil, 5},
		{"$-5", nil, -5},
		{"-$5", nil, -5},
		{"(5)", nil, -5},
		{"1.234", german, 1234},
		{"1.234,50", german, 1234.5},
		{"1234,5", german, 1234.5},
		// as other programs store it
		{"1234.5", german, 1234.5},
		{"0.125", german, 0.125},
		{"12.5", german, 12.5},
		{"1,234", english, 1234},
		{"1234,5", english, 1234.5},
		{"1.234", english, 1.234},
		{"1.234,50 €", euro, 1234.5},
		{"(1.234,50 €)", euro, -1234.5},
		{"R 1100.00", rand, 100},
		{"", nil, bad},
		{"-", nil, bad},
		{"A4", nil, bad},
		{"5 pieces", nil, bad},
		{"1,2,3", nil, bad},
		{"1.2.3", nil, bad},
		{"1-2", nil, bad},
		{"1e5", nil, bad},
		{"0x10", nil, bad},
		{"Inf", nil, bad},
		{"NaN", nil, bad},
	} {
		plain, ok := test.format.number(test.text)
		assert.Equal(t, !math.IsNaN(test.want), ok, "%q", test.text)
		if ok {
			got, err := strconv.ParseFloat(plain, 64)
			require.NoError(t, err)
			assert.InDelta(t, test.want, got, 1e-9, "%q", test.text)
		}
	}
}

func TestANumberIsShownAsTheFormAsks(t *testing.T) {
	for _, test := range []struct {
		number float64
		format *NumberFormat
		want   string
		red    bool
	}{
		{1234567.891, german, "1.234.567,89", false},
		{-1234.5, english, "-1,234.50", false},
		{0.005, english, "0.01", false},
		{2.675, english, "2.68", false},
		{-0.001, english, "0.00", false},
		{12, &NumberFormat{Decimal: "."}, "12", false},
		{999.5, &NumberFormat{Thousands: "'", Decimal: "."}, "1'000", false},
		{5, &NumberFormat{Decimals: 1, Decimal: ",", Currency: " €"}, "5,0 €", false},
		{-5, &NumberFormat{Decimal: ".", Currency: "$", CurrencyBefore: true}, "-$5", false},
		{-5, &NumberFormat{Decimal: ".", Currency: "$", CurrencyBefore: true, Parentheses: true}, "($5)", false},
		{-5, &NumberFormat{Decimal: ".", Red: true}, "5", true},
		{-5, &NumberFormat{Decimal: ".", Red: true, Parentheses: true}, "(5)", true},
		{5, &NumberFormat{Decimal: ".", Red: true}, "5", false},
	} {
		got, red := test.format.show(strconv.FormatFloat(test.number, 'f', -1, 64))
		assert.Equal(t, test.want, got)
		assert.Equal(t, test.red, red, test.want)
	}
}

// sheet is a form with the text fields a, b, ... on page 1, one place each.
func sheet(formulas map[int]Formula, order ...int) *Form {
	form := &Form{Kind: NormalForm, Pages: [][]Spot{nil}, Order: order}
	for i := range 6 {
		f := FormField{Name: string(rune('a' + i)), Type: TextField, Places: []Place{{Index: i}}}
		if formula, ok := formulas[i]; ok {
			f.Formula, f.Calculated = &formula, true
		}
		form.Fields = append(form.Fields, f)
		form.Pages[0] = append(form.Pages[0], Spot{i, 0})
	}
	return form
}

func TestEveryFormulaIsCalculated(t *testing.T) {
	inputs := []int{0, 1, 2, 1}
	for function, want := range map[Function]string{Sum: "8.5", Product: "27", Average: "2.125", Smallest: "1", Largest: "3"} {
		form := sheet(map[int]Formula{3: {function, inputs}}, 3)
		form.Fields[1].Values, form.Fields[2].Values = []string{"3"}, []string{"1"}
		env := formEnv(t, 1, *form)
		op, err := fillAt(env, 0, 0, "1.5")
		require.NoError(t, err)
		if function == Product {
			want = "13.5"
		}
		assert.Equal(t, []string{want}, resultOf(op, "d"), function)

		// What can't be read is 0, also for the average.
		op, err = fillAt(env, 0, 0, "none")
		require.NoError(t, err)
		want := map[Function]string{Sum: "7", Product: "0", Average: "1.75", Smallest: "0", Largest: "3"}[function]
		assert.Equal(t, []string{want}, resultOf(op, "d"), function)
	}
}

func resultOf(op *FormFill, field string) []string {
	for i := range op.Fields {
		if op.Fields[i].Name == field {
			return op.Fields[i].Values
		}
	}
	return []string{"none"}
}

func TestResultsFollowTheOrderOfTheForm(t *testing.T) {
	double := func(input int) Formula { return Formula{Sum, []int{input, input}} }
	t.Run("one after another", func(t *testing.T) {
		op, err := fillAt(formEnv(t, 1, *sheet(map[int]Formula{1: double(2), 2: double(0)}, 2, 1)), 0, 0, "1")
		require.NoError(t, err)
		assert.Equal(t, []string{"4"}, resultOf(op, "b"))
	})
	t.Run("a loop ends", func(t *testing.T) {
		form := sheet(map[int]Formula{1: {Sum, []int{0, 2}}, 2: {Sum, []int{1}}}, 1, 2)
		form.Fields[2].Values = []string{"10"}
		op, err := fillAt(formEnv(t, 1, *form), 0, 0, "1")
		require.NoError(t, err)
		assert.Equal(t, []string{"11"}, resultOf(op, "b"))
		assert.Equal(t, []string{"11"}, resultOf(op, "c"))
	})
	t.Run("only what changes is in the operation", func(t *testing.T) {
		form := sheet(map[int]Formula{1: double(2), 3: double(0), 4: double(0)}, 1, 3, 4)
		form.Fields[1].Values, form.Fields[4].Locked = []string{"0"}, true
		op, err := fillAt(formEnv(t, 1, *form), 0, 0, "1")
		require.NoError(t, err)
		require.Len(t, op.Fields, 2, "neither a result that stays nor one that a signature locks")
		assert.Equal(t, []string{"2"}, resultOf(op, "d"))
	})
	t.Run("a field that is gone with its page doesn't count", func(t *testing.T) {
		form := sheet(map[int]Formula{3: {Average, []int{0, 1, 2}}}, 3)
		form.Fields[1].Values, form.Fields[1].Places[0].Page = []string{"100"}, 1
		form.Fields[2].Values = []string{"3"}
		op, err := fillAt(formEnv(t, 1, *form), 0, 0, "1")
		require.NoError(t, err)
		assert.Equal(t, []string{"2"}, resultOf(op, "d"))
	})
	t.Run("a number too large for any is no result", func(t *testing.T) {
		form := sheet(map[int]Formula{3: {Product, []int{0, 0}}}, 3)
		op, err := fillAt(formEnv(t, 1, *form), 0, 0, "1"+strings.Repeat("0", 200))
		require.NoError(t, err)
		assert.Equal(t, []string{"none"}, resultOf(op, "d"))
	})
}

func TestAChosenButtonCountsAsItsNumber(t *testing.T) {
	form := sheet(map[int]Formula{3: {Sum, []int{0, 1}}}, 3)
	form.Fields[1].Type, form.Fields[1].Values = Checkbox, []string{"0"}
	form.Fields[1].Places[0].On, form.Fields[1].Places[0].Export = "0", "25"
	op, err := fillAt(formEnv(t, 1, *form), 0, 0, "1")
	require.NoError(t, err)
	assert.Equal(t, []string{"26"}, resultOf(op, "d"))
}

// Other programs read the value with a point, whatever is shown.
func TestATypedNumberIsKeptPlainAndShownInItsFormat(t *testing.T) {
	form := sheet(map[int]Formula{3: {Sum, []int{0}}}, 3)
	form.Fields[0].Format, form.Fields[3].Format = german, german
	env := formEnv(t, 1, *form)
	op, err := fillAt(env, 0, 0, "1.234,5")
	require.NoError(t, err)
	for i, name := range []string{"a", "d"} {
		assert.Equal(t, []string{"1234.5"}, resultOf(op, name))
		assert.Equal(t, "1.234,50", op.Fields[i].Shown)
	}
	assert.Equal(t, "1234,5", form.Fields[0].Typed("1234.5"), "what the user gets for editing")
	for _, same := range []string{"1234,5", "1.234,50", "1234.5"} {
		env.State, _, err = op.Apply(env.State, &IDs{})
		require.NoError(t, err)
		again, err := fillAt(env, 0, 0, same)
		require.NoError(t, err)
		assert.Empty(t, again.Fields, same)
	}
	op, err = fillAt(env, 0, 0, "on request")
	require.NoError(t, err)
	assert.Equal(t, []string{"on request"}, resultOf(op, "a"))
	assert.Empty(t, op.Fields[0].Shown)
	assert.Equal(t, "on request", form.Fields[0].Typed("on request"))
}

func TestValuesOfAFileAreCounted(t *testing.T) {
	form := sheet(map[int]Formula{3: {Sum, []int{0, 1, 2}}, 4: {Sum, []int{0}}}, 3, 4)
	for i := range form.Fields {
		form.Fields[i].Format = &NumberFormat{Decimals: 2, Thousands: ".", Decimal: ",", Red: true}
	}
	form.Fields[1].Values = []string{"1.125"} // plain, although it could be read as a thousand
	form.Fields[2].Values, form.Fields[2].Places = []string{"-10.2"}, nil
	form.Fields[4].Values = []string{"1.000,00"}
	op, err := fillAt(formEnv(t, 1, *form), 0, 0, "1000")
	require.NoError(t, err)
	assert.Equal(t, []string{"990.925"}, resultOf(op, "d"))
	assert.Equal(t, []string{"none"}, resultOf(op, "e"), "it has this result, as another program wrote it")
	assert.Empty(t, op.Fields[1].Places[0].Look.Color)

	op, err = fillAt(formEnv(t, 1, *form), 0, 0, "0,1")
	require.NoError(t, err)
	assert.Equal(t, []string{"-8.975"}, resultOf(op, "d"))
	assert.Equal(t, "8,98", op.Fields[1].Shown)
	assert.Equal(t, "#ff0000", op.Fields[1].Places[0].Look.Color)

	form.Fields[2].Values = []string{"0.2"}
	form.Fields[1].Values = nil
	op, err = fillAt(formEnv(t, 1, *form), 0, 0, "0,1")
	require.NoError(t, err)
	assert.Equal(t, []string{"0.3"}, resultOf(op, "d"))
}
