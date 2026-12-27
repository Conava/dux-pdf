package pdfwrite

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/enginetest"
)

const firstField = 4 // the number of the first object given to formFile

// formFile has one page with these annotations.
func formFile(form, annots string, objects ...string) []byte {
	return written("", append([]string{
		"<</Type/Catalog/Pages 2 0 R/AcroForm<<" + form + ">>>>", onePage, "<</Type/Page/Parent 2 0 R/Annots[" + annots + "]>>",
	}, objects...)...)
}

func widget(entries string) string {
	return "<</Type/Annot/Subtype/Widget/Rect[10 10 60 30]" + entries + ">>"
}

func formOf(t *testing.T, data []byte) doc.Form {
	t.Helper()
	form, err := ReadForm(t.Context(), section(data), "")
	require.NoError(t, err)
	return form
}

// oneField reads a form with a single field.
func oneField(t *testing.T, form, entries string, more ...string) doc.FormField {
	t.Helper()
	found := formOf(t, formFile(form+"/Fields[4 0 R]", "4 0 R", append([]string{widget("/T(a)" + entries)}, more...)...))
	require.Len(t, found.Fields, 1)
	return found.Fields[0]
}

func plain(look doc.FieldLook) []doc.Place {
	look.Rect = [4]float64{10, 10, 60, 30}
	if look.Color == "" {
		look.Color = "#000000"
	}
	return []doc.Place{{Look: look}}
}

func TestEveryKindOfFieldIsRead(t *testing.T) {
	button := func(mark doc.Mark, on, export string, states ...string) []doc.Place {
		places := plain(doc.FieldLook{Mark: mark})
		places[0].On, places[0].Export, places[0].States = on, export, states
		return places
	}
	const looks = "/AP<</N<</Off 5 0 R/One#20a 5 0 R>>>>"
	text := []doc.Place(plain(doc.FieldLook{}))
	for name, tc := range map[string]struct {
		entries string
		want    doc.FormField
	}{
		"text":              {"/FT/Tx/V(Ada)", doc.FormField{Type: doc.TextField, Values: []string{"Ada"}, Places: text}},
		"text without one":  {"/FT/Tx/V()", doc.FormField{Type: doc.TextField, Places: text}},
		"several lines":     {`/FT/Tx/Ff 4096/V(a\rb\r\nc\nd)`, doc.FormField{Type: doc.TextField, Values: []string{"a\nb\nc\nd"}, Places: plain(doc.FieldLook{Multiline: true})}},
		"boxes for letters": {"/FT/Tx/Ff 16777216/MaxLen 6", doc.FormField{Type: doc.TextField, MaxLen: 6, Places: plain(doc.FieldLook{Comb: 6})}},
		"locked, required and explained": {"/FT/Tx/Ff 3/TU(Your name)", doc.FormField{
			Type: doc.TextField, Label: "Your name", ReadOnly: true, Required: true, Places: text,
		}},
		"password":                  {"/FT/Tx/Ff 8192/V(secret)", doc.FormField{Type: doc.OtherField, Places: text}},
		"file":                      {"/FT/Tx/Ff 1048576/V(/etc/passwd)", doc.FormField{Type: doc.OtherField, Places: text}},
		"barcode":                   {"/FT/Tx/PMD<<>>/V(1)", doc.FormField{Type: doc.OtherField, Places: text}},
		"unknown":                   {"/FT/New/V(1)", doc.FormField{Type: doc.OtherField, Places: text}},
		"ticked":                    {"/FT/Btn/V/One#20a/AS/One#20a" + looks, doc.FormField{Type: doc.Checkbox, Values: []string{"One a"}, Places: button(doc.CheckMark, "One a", "One a", "Off", "One a")}},
		"not ticked":                {"/FT/Btn/V/One#20a/AS/Off" + looks, doc.FormField{Type: doc.Checkbox, Places: button(doc.CheckMark, "One a", "One a", "Off", "One a")}},
		"without a state":           {"/FT/Btn/V/One#20a" + looks, doc.FormField{Type: doc.Checkbox, Values: []string{"One a"}, Places: button(doc.CheckMark, "One a", "One a", "Off", "One a")}},
		"value as text":             {"/FT/Btn/V(One a)" + looks, doc.FormField{Type: doc.Checkbox, Values: []string{"One a"}, Places: button(doc.CheckMark, "One a", "One a", "Off", "One a")}},
		"off by value":              {"/FT/Btn/V/Off", doc.FormField{Type: doc.Checkbox, Places: button(doc.CheckMark, "Yes", "Yes")}},
		"the first of two states":   {"/FT/Btn/AS/A/AP<</N<</A 5 0 R/B 5 0 R>>>>", doc.FormField{Type: doc.Checkbox, Values: []string{"A"}, Places: button(doc.CheckMark, "A", "A", "A", "B")}},
		"the second of two states":  {"/FT/Btn/AS/B/AP<</N<</A 5 0 R/B 5 0 R>>>>", doc.FormField{Type: doc.Checkbox, Values: []string{"B"}, Places: button(doc.CheckMark, "B", "B", "A", "B")}},
		"a state that is no UTF-16": {"/FT/Btn/AS/#FE#FFab/AP<</N<</#FE#FFab 5 0 R>>>>", doc.FormField{Type: doc.Checkbox, Values: []string{"þÿab"}, Places: button(doc.CheckMark, "þÿab", "þÿab", "þÿab")}},
		"without looks":             {"/FT/Btn/V/Yes/MK<</CA(8)>>", doc.FormField{Type: doc.Checkbox, Values: []string{"Yes"}, Places: button(doc.CrossMark, "Yes", "Yes")}},
		"with empty looks": {"/FT/Btn/AS/Off/AP<</N<</Off 6 0 R/On 6 0 R>>>>", doc.FormField{
			Type: doc.Checkbox, Places: button(doc.CheckMark, "On", "On", "Off"),
		}},
		"numbered states": {"/FT/Btn/Ff 32768/AS/1/Opt[(Zero)(\xd6l)]/AP<</N<</1 5 0 R>>>>", doc.FormField{
			Type: doc.Radio, Values: []string{"1"}, Places: button(doc.CircleMark, "1", "Öl", "1"),
		}},
		"radio that stays": {"/FT/Btn/Ff 49152/MK<</CA(u)>>", doc.FormField{Type: doc.Radio, KeepsOne: true, Places: button(doc.DiamondMark, "0", "0")}},
		"drop-down": {"/FT/Ch/Ff 131072/V(g)/Opt[[(r)(Red)][(g)(Green)]]", doc.FormField{
			Type: doc.Dropdown, Values: []string{"g"}, Options: []doc.Option{{Export: "r", Label: "Red"}, {Export: "g", Label: "Green"}}, Places: text,
		}},
		"drop-down with a label as its value": {"/FT/Ch/Ff 131072/V(Green)/Opt[[(r)(Red)][(g)(Green)]]", doc.FormField{
			Type: doc.Dropdown, Values: []string{"g"}, Options: []doc.Option{{Export: "r", Label: "Red"}, {Export: "g", Label: "Green"}}, Places: text,
		}},
		"drop-down for any text": {"/FT/Ch/Ff 393216/V(Blue)/Opt[(Red) 7 []]", doc.FormField{
			Type: doc.Dropdown, Editable: true, Values: []string{"Blue"}, Options: []doc.Option{{Export: "Red", Label: "Red"}, {}}, Places: text,
		}},
		"list": {"/FT/Ch/V[(b)(c)]/Opt[(a)(b)(c)]", doc.FormField{
			Type: doc.ListField, Values: []string{"b"}, Options: []doc.Option{{Export: "a", Label: "a"}, {Export: "b", Label: "b"}, {Export: "c", Label: "c"}}, Places: text,
		}},
		"list with several": {"/FT/Ch/Ff 2097152/V[(b)(c)]/Opt[(a)(b)(c)]", doc.FormField{
			Type: doc.ListField, Multi: true, Values: []string{"b", "c"}, Options: []doc.Option{{Export: "a", Label: "a"}, {Export: "b", Label: "b"}, {Export: "c", Label: "c"}}, Places: text,
		}},
		"button":    {"/FT/Btn/Ff 65536/V/x", doc.FormField{Type: doc.PushButton, Places: text}},
		"signature": {"/FT/Sig", doc.FormField{Type: doc.SignatureField, Places: text}},
	} {
		t.Run(name, func(t *testing.T) {
			tc.want.Name = "a"
			if tc.want.Label == "" {
				tc.want.Label = "a"
			}
			got := oneField(t, "", tc.entries, "<</Length 3>>\nstream\nq Q\nendstream", "<</Length 0>>\nstream\n\nendstream")
			assert.Equal(t, tc.want, got)
		})
	}
	assert.Equal(t, doc.Form{}, formOf(t, pdftest.Text(1)), "a file without a form")
}

func TestOnlyWhatTheFormLeavesOpenCanBeFilledIn(t *testing.T) {
	for entries, want := range map[string]bool{
		"/FT/Tx": true, "/FT/Btn": true, "/FT/Btn/Ff 32768": true, "/FT/Ch": true, "/FT/Ch/Ff 131072": true,
		"/FT/Tx/Ff 1": false, "/FT/Tx/Ff 8192": false, "/FT/Btn/Ff 65536": false, "/FT/Sig": false,
		"/FT/Tx/Ff 1/AA<</C<</S/JavaScript/JS(event.value = 1)>>>>":                                      true,
		`/FT/Tx/Ff 1/AA<</C<</S/JavaScript/JS(AFSimple_Calculate\("SUM", ["a"]\))>>>>`:                   false,
		"/FT/Tx/V(" + strings.Repeat("a", maxFieldValue+1) + ")":                                         false,
		"/FT/Ch/Ff 2097152/V[" + strings.Repeat("("+strings.Repeat("a", maxFieldValue/2+1)+")", 2) + "]": false,
		"/FT/Ch/Opt[" + strings.Repeat("(a)", maxOptions+1) + "]":                                        false,
		"/FT/Ch/Opt[" + strings.Repeat("("+strings.Repeat("a", 4000)+")", 600) + "]":                     false,
		"/FT/Ch/Opt[" + strings.Repeat("("+strings.Repeat("a", 4000)+")", 500) + "]/T(big)":              true,
	} {
		f := oneField(t, "", entries)
		assert.Equal(t, want, f.Fillable(), entries[:min(len(entries), 90)])
	}
	unnamed := formOf(t, formFile("/Fields[4 0 R 5 0 R]", "4 0 R 5 0 R", widget("/FT/Tx/V(a)"), widget("/FT/Tx/V(b)")))
	require.Len(t, unnamed.Fields, 2, "fields without a name have nothing in common")
	assert.False(t, unnamed.Fields[0].Fillable())
}

// What a field doesn't say itself comes from its parents or from the form.
func TestEntriesComeFromAnyParent(t *testing.T) {
	data := formFile("/Fields[4 0 R]/DA(/Helv 9 Tf 1 0 0 rg)/Q 1", "7 0 R 8 0 R 10 0 R",
		"<</T(top)/FT/Tx/Ff 4097/MaxLen 20/Kids[5 0 R 9 0 R]>>",
		"<</T(middle)/Parent 4 0 R/V(shared)/Q 2/Kids[6 0 R]>>",
		"<</T(low)/Parent 5 0 R/TU(Two places)/DA(/Helv 0 Tf 0 g)/Kids[7 0 R 8 0 R]>>",
		widget("/Parent 6 0 R"), widget("/Parent 6 0 R/Q 0"),
		"<</T(other)/Parent 4 0 R/Ff 2/MaxLen 5/FT/Ch/Kids[10 0 R]>>", widget("/Parent 9 0 R"))
	places := func(index int, looks ...doc.FieldLook) (list []doc.Place) {
		for i, look := range looks {
			p := plain(look)[0]
			p.Index = index + i
			list = append(list, p)
		}
		return list
	}
	form := formOf(t, data)
	assert.Equal(t, doc.Form{
		Kind: doc.NormalForm,
		Fields: []doc.FormField{
			{
				Name: "top.middle.low", Label: "Two places", Type: doc.TextField, ReadOnly: true, MaxLen: 20, Values: []string{"shared"},
				Places: places(0, doc.FieldLook{Multiline: true, Align: doc.AlignRight}, doc.FieldLook{Multiline: true}),
			},
			{
				Name: "top.other", Label: "top.other", Type: doc.ListField, Required: true,
				Places: places(2, doc.FieldLook{Color: "#ff0000", Size: 9, Align: doc.AlignCenter}),
			},
		},
		Pages: [][]doc.Spot{{{Field: 0, Place: 0}, {Field: 0, Place: 1}, {Field: 1, Place: 0}}},
	}, form)
}

func TestAFormFromLaTeXIsRead(t *testing.T) {
	form := formOf(t, pdftest.LaTeXForm())
	type field struct {
		name     string
		kind     doc.FieldType
		values   []string
		on       []string
		fillable bool
	}
	var got []field
	for i := range form.Fields {
		f := &form.Fields[i]
		short := field{name: f.Name, kind: f.Type, values: f.Values, fillable: f.Fillable()}
		for _, p := range f.Places {
			if p.On != "" {
				short.on = append(short.on, p.On)
			}
			assert.Equal(t, 1.0, p.Look.Border)
			assert.Equal(t, "#ff0000", p.Look.BorderColor)
			assert.Equal(t, "#ffffff", p.Look.Fill)
			assert.Equal(t, 10.0, p.Look.Size)
		}
		got = append(got, short)
	}
	assert.Equal(t, []field{
		{"name", doc.TextField, nil, nil, true},
		{"tick", doc.Checkbox, nil, []string{"Yes"}, true},
		{"way", doc.Radio, nil, []string{`\376\377\0001`, `\376\377\0002`}, true},
		{"one", doc.Dropdown, nil, nil, true},
		{"several", doc.ListField, nil, nil, true},
		{"total", doc.TextField, nil, nil, false},
	}, got)
	assert.Equal(t, []doc.Option{{Export: "1", Label: "One"}, {Export: "2", Label: "Two"}}, form.Fields[3].Options)
	assert.Empty(t, form.Fields[1].Places[0].States, "an entry for the look that is no look")
}

// The list of fields doesn't always lead to every place, and some places aren't fields.
func TestPlacesAreFoundWhereverTheyAreListed(t *testing.T) {
	names := func(data []byte) (list []string) {
		form := formOf(t, data)
		for i := range form.Fields {
			list = append(list, fmt.Sprintf("%s %s %d", form.Fields[i].Name, form.Fields[i].Type, len(form.Fields[i].Places)))
		}
		return list
	}
	for name, tc := range map[string]struct {
		data []byte
		want []string
	}{
		"in no list": {formFile("/Fields[]", "4 0 R", widget("/FT/Tx/T(a)")), []string{"a text 1"}},
		"below a parent in no list": {
			formFile("", "5 0 R 6 0 R", "<</FT/Tx/T(a)/Kids[5 0 R]>>", widget("/Parent 4 0 R"), widget("/Parent 4 0 R/T(b)")), []string{"a text 1", "a.b text 1"},
		},
		"without a type":              {formFile("/Fields[4 0 R]", "4 0 R", widget("/T(a)")), nil},
		"no widget":                   {formFile("/Fields[]", "4 0 R", "<</Type/Annot/Subtype/Square/FT/Tx/T(a)/Rect[0 0 9 9]>>"), nil},
		"standing in the page's list": {formFile("/Fields[]", widget("/FT/Tx/T(a)")+widget("/FT/Tx/T(a)")), []string{"a text 2"}},
		"no way back to the parent":   {formFile("/Fields[4 0 R]", "5 0 R", "<</FT/Tx/T(a)/Kids[5 0 R]>>", widget("")), []string{"a text 1"}},
		"parts in place of the field": {formFile("/Fields[5 0 R 4 0 R]", "5 0 R", "<</FT/Tx/T(a)/Kids[5 0 R]>>", widget("/Parent 4 0 R")), []string{"a text 1"}},
		"no place at all":             {formFile("/Fields[4 0 R]", "", "<</FT/Tx/T(a)/V(1)>>"), []string{"a text 0"}},
		"one name, two kinds":         {formFile("/Fields[4 0 R 5 0 R]", "4 0 R 5 0 R", widget("/FT/Tx/T(a)"), widget("/FT/Btn/T(a)")), []string{"a text 1", "a checkbox 1"}},
		"one name, two objects":       {formFile("/Fields[4 0 R 5 0 R]", "4 0 R 5 0 R", widget("/FT/Tx/T(a)"), widget("/FT/Tx/T(a)/V(1)")), []string{"a text 2"}},
		"no form":                     {written("", catalog, onePage, "<</Type/Page/Parent 2 0 R/Annots["+widget("/FT/Tx/T(a)")+"]>>"), nil},
	} {
		assert.Equal(t, tc.want, names(tc.data), name)
	}
	both := formOf(t, formFile("/Fields[4 0 R 5 0 R]", "4 0 R 5 0 R", widget("/FT/Tx/T(a)"), widget("/FT/Tx/T(a)/V(1)")))
	assert.Equal(t, []string{"1"}, both.Fields[0].Values, "the second object has the value")
	both = formOf(t, formFile("/Fields[4 0 R 5 0 R]", "4 0 R 5 0 R", widget("/FT/Tx/T(a)/Ff 3"), widget("/FT/Tx/T(a)")))
	assert.True(t, both.Fields[0].ReadOnly && both.Fields[0].Required, "one part locks the field")
	both = formOf(t, formFile("/Fields[4 0 R 5 0 R]", "4 0 R 5 0 R", widget("/FT/Tx/T(a)"), widget("/FT/Tx/T(a)/Ff 3")))
	assert.True(t, both.Fields[0].ReadOnly && both.Fields[0].Required, "one part locks the field")
	for flags, want := range map[int]bool{0: false, 4: false, 2: true, 32: true, 36: true} {
		assert.Equal(t, want, oneField(t, "", fmt.Sprintf("/FT/Tx/F %d", flags)).Places[0].Hidden, "flags %d", flags)
	}
}

func TestTheLookOfAFieldIsRead(t *testing.T) {
	const bordered = "/MK<</BC[0]>>"
	black := doc.FieldLook{Border: 1, BorderColor: "#000000", BorderStyle: doc.SolidBorder}
	with := func(look doc.FieldLook, change func(*doc.FieldLook)) doc.FieldLook {
		change(&look)
		return look
	}
	for entries, want := range map[string]doc.FieldLook{
		"/DA(/Helv 12 Tf 0 0 1 rg)":                     {Size: 12, Color: "#0000ff"},
		"/DA(1 g/Helv 8 Tf 0.5 g/F 9.5 Tf)":             {Size: 9.5, Color: "#808080"},
		"/DA(0 1 1 0 k /Helv 0 Tf)":                     {Color: "#ff0000"},
		"/DA(0 0 0 0.5 k q BT rg 1 rg Tf NaN Tf Inf g)": {Color: "#808080"},
		"/DA(/Helv -7 Tf)":                              {Size: 7},
		"/DA(/Helv 99999 Tf)":                           {},
		"/DA 7/Q 9":                                     {},
		"/Q 2/MK<</R 90>>":                              {Align: doc.AlignRight, Turns: 1},
		"/MK<</R -90/BG[1 0 0]>>":                       {Turns: 3, Fill: "#ff0000"},
		"/MK<</R 45/BG[]/BC[1 0]>>":                     {},
		"/MK<</BG[0 0 0 1]>>/BS<</W 3>>":                {Fill: "#000000"},
		"/MK<</BG[(a) 0 0]>>":                           {},
		bordered:                                        black,
		bordered + "/BS<</W 0>>":                        {},
		bordered + "/BS<</W 2.5/S/B>>":                  with(black, func(l *doc.FieldLook) { l.Border, l.BorderStyle = 2.5, doc.BeveledBorder }),
		bordered + "/BS<</S/I>>":                        with(black, func(l *doc.FieldLook) { l.BorderStyle = doc.InsetBorder }),
		bordered + "/BS<</S/U>>/Border[0 0 5]":          with(black, func(l *doc.FieldLook) { l.BorderStyle = doc.UnderlineBorder }),
		bordered + "/BS<</S/D/D[4 2]>>":                 with(black, func(l *doc.FieldLook) { l.BorderStyle, l.Dash = doc.DashedBorder, []float64{4, 2} }),
		bordered + "/BS<</S/D/D[0 0]>>":                 with(black, func(l *doc.FieldLook) { l.BorderStyle, l.Dash = doc.DashedBorder, []float64{3} }),
		bordered + "/BS<</S/D/D[5 -1]>>":                with(black, func(l *doc.FieldLook) { l.BorderStyle, l.Dash = doc.DashedBorder, []float64{3} }),
		bordered + "/Border[0 0 2]":                     with(black, func(l *doc.FieldLook) { l.Border = 2 }),
		bordered + "/Border[0 0 2[1]]":                  with(black, func(l *doc.FieldLook) { l.Border, l.BorderStyle, l.Dash = 2, doc.DashedBorder, []float64{1} }),
		"/Ff 16781312/MaxLen 6":                         {Multiline: true},
		"/Ff 16777216":                                  {},
		"/Ff 16777216/MaxLen 1000000":                   {},
	} {
		assert.Equal(t, plain(want), oneField(t, "", "/FT/Tx"+entries).Places, entries)
	}
	for rect, want := range map[string]doc.Place{
		"[60 30 10 10]":       {Look: doc.FieldLook{Rect: [4]float64{10, 10, 60, 30}, Color: "#000000"}},
		"[0 0 1e300 5]":       {Hidden: true, Look: doc.FieldLook{Color: "#000000"}},
		"[0 0 99999999999 5]": {Hidden: true, Look: doc.FieldLook{Color: "#000000"}},
		"[0 0 5]":             {Hidden: true, Look: doc.FieldLook{Color: "#000000"}},
		"[5 5 5 9]":           {Hidden: true, Look: doc.FieldLook{Rect: [4]float64{5, 5, 5, 9}, Color: "#000000"}},
	} {
		form := formOf(t, formFile("/Fields[4 0 R]", "4 0 R", "<</Subtype/Widget/FT/Tx/T(a)/Rect"+rect+">>"))
		assert.Equal(t, []doc.Place{want}, form.Fields[0].Places, rect)
	}
}

func TestTextIsReadInEveryEncoding(t *testing.T) {
	for written, want := range map[string]string{
		`(\344\200)`:                  "ä•",
		"<FEFF00e4D83DDE00>":          "ä😀",
		"<EFBBBFc3a4>":                "ä",
		`(\376\377\000a\330\075)`:     "a\ufffd",
		`(\376\377\000a\000)`:         "a",
		`(\(a\\\))`:                   `(a\)`,
		"/Name":                       "Name",
		"5 0 R":                       "from a stream",
		"[(a)]":                       "",
		"7":                           "",
		"<</Type/Sig/Contents(abc)>>": "",
	} {
		f := oneField(t, "", "/FT/Tx/V "+written, "<</Length 13>>\nstream\nfrom a stream\nendstream")
		assert.Equal(t, want, strings.Join(f.Values, "|"), written)
	}
}

func TestFormulasAreFoundWithTheirFields(t *testing.T) {
	const custom = `event.value = this.getField("net").value * 1.19;`
	form := formOf(t, pdftest.Invoice(custom))
	index := map[string]int{}
	names := func(fields []int) (list []string) {
		for _, i := range fields {
			list = append(list, form.Fields[i].Name)
		}
		return list
	}
	for i := range form.Fields {
		index[form.Fields[i].Name] = i
	}
	formula := func(name string) (doc.Function, []string) {
		f := form.Fields[index[name]].Formula
		require.NotNil(t, f, name)
		return f.Function, names(f.Inputs)
	}
	function, inputs := formula("total.2")
	assert.Equal(t, doc.Product, function)
	assert.Equal(t, []string{"price.2", "count.2"}, inputs)
	for name, want := range map[string]doc.Function{"net": doc.Sum, "average": doc.Average, "smallest": doc.Smallest, "largest": doc.Largest} {
		function, inputs = formula(name)
		assert.Equal(t, want, function)
		assert.Equal(t, []string{"total.1", "total.2", "total.3"}, inputs, "a parent stands for its fields")
	}
	assert.Equal(t, []string{"total.1", "total.2", "total.3", "net", "average", "smallest", "largest"}, names(form.Order))
	assert.Equal(t, &doc.NumberFormat{Decimals: 2, Thousands: ".", Decimal: ",", CurrencyBefore: true}, form.Fields[index["net"]].Format)
	assert.Nil(t, form.Fields[index["count.1"]].Format)
	assert.False(t, form.Fields[index["count.1"]].Calculated)

	extra := form.Fields[index["extra"]]
	assert.True(t, extra.Calculated)
	assert.Nil(t, extra.Formula)
	assert.True(t, extra.Fillable())
	assert.True(t, form.HasUnknownFormula())
	form = formOf(t, pdftest.Invoice(""))
	assert.False(t, form.HasUnknownFormula())
}

func TestWhatCountsAsACalculation(t *testing.T) {
	const sum = `AFSimple_Calculate\("SUM", ["b", "missing", "b"]\);`
	script := func(js string) string { return "/AA<</C<</S/JavaScript/JS" + js + ">>>>" }
	for name, tc := range map[string]struct {
		event, order string
		calculated   bool
		inputs       []int
	}{
		"in the order":                  {script("(" + sum + ")"), "4 0 R", true, []int{1, 1}},
		"not in the order":              {script("(" + sum + ")"), "", true, []int{1, 1}},
		"in the order twice":            {script("(" + sum + ")"), "4 0 R 4 0 R 99 0 R 7", true, []int{1, 1}},
		"in a stream":                   {script(" 6 0 R"), "4 0 R", true, []int{1}},
		"in the order alone":            {"", "4 0 R", false, nil},
		"an empty script":               {script("( \\n )"), "4 0 R", false, nil},
		"another action":                {"/AA<</C<</S/Named/N/NextPage>>>>", "4 0 R", false, nil},
		"another event":                 {"/AA<</V<</S/JavaScript/JS(" + sum + ")>>>>", "4 0 R", false, nil},
		"with an action behind it":      {"/AA<</C<</S/JavaScript/JS(" + sum + ")/Next<</S/JavaScript/JS(x)>>>>>>", "4 0 R", true, nil},
		"more than is read":             {script("(" + strings.Repeat("x", 9<<16) + ")"), "4 0 R", true, nil},
		"more in a stream than is read": {script(" 7 0 R"), "4 0 R", true, nil},
	} {
		t.Run(name, func(t *testing.T) {
			js := `AFSimple_Calculate("SUM", "b")`
			form := formOf(t, formFile("/Fields[4 0 R 5 0 R]/CO["+tc.order+"]", "4 0 R 5 0 R", widget("/FT/Tx/T(a)"+tc.event), widget("/FT/Tx/T(b)"),
				fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(js), js), fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", 9<<16, strings.Repeat("x", 9<<16))))
			f := form.Fields[0]
			assert.Equal(t, tc.calculated, f.Calculated)
			if tc.inputs == nil {
				assert.Nil(t, f.Formula)
				assert.Empty(t, form.Order)
				return
			}
			assert.Equal(t, &doc.Formula{Function: doc.Sum, Inputs: tc.inputs}, f.Formula)
			assert.Equal(t, []int{0}, form.Order)
		})
	}
}

// A script asks for a field by its name and gets the first one.
func TestAFormulaCountsOneFieldForAName(t *testing.T) {
	form := formOf(t, formFile("/Fields[4 0 R 5 0 R 6 0 R]", "", "<</FT/Btn/T(b)>>", "<</FT/Tx/T(b)>>",
		`<</FT/Tx/T(a)/AA<</C<</S/JavaScript/JS(AFSimple_Calculate\("SUM", "b"\))>>>>>>`))
	assert.Equal(t, []int{0}, form.Fields[2].Formula.Inputs)
}

func TestASignatureLocksTheFieldsItNames(t *testing.T) {
	locked := func(value, lock string) (names []string) {
		form := formOf(t, formFile("/Fields[4 0 R 5 0 R 6 0 R 8 0 R]", "4 0 R",
			widget("/FT/Tx/T(a)"), "<</T(b)/FT/Tx/Kids[7 0 R]>>", "<</T(bc)/FT/Tx>>", "<</T(c)/Parent 5 0 R>>", "<</T(s)/FT/Sig"+value+lock+">>"))
		for i := range form.Fields {
			if form.Fields[i].Locked {
				names = append(names, form.Fields[i].Name)
			}
		}
		return names
	}
	const signed = "/V<</Type/Sig/Contents<30>>>"
	reference := func(params string) string {
		return "/V<</Type/Sig/Contents<30>/Reference[<</TransformMethod/FieldMDP/TransformParams<<" + params + ">>>>]>>"
	}
	assert.Empty(t, locked("", "/Lock<</Action/All>>"), "nobody has signed yet")
	assert.Empty(t, locked("/V<</Type/Sig/Contents<>>>", "/Lock<</Action/All>>"))
	assert.Empty(t, locked(signed, ""))
	assert.Equal(t, []string{"a", "b.c", "bc", "s"}, locked(signed, "/Lock<</Action/All>>"))
	assert.Equal(t, []string{"a", "b.c", "bc", "s"}, locked(signed, "/Lock<</Action/New>>"), "not understood")
	assert.Equal(t, []string{"b.c"}, locked(signed, "/Lock<</Action/Include/Fields[(b)(x)]>>"))
	assert.Equal(t, []string{"a", "bc", "s"}, locked(signed, "/Lock<</Action/Exclude/Fields[(b)]>>"))
	assert.Equal(t, []string{"a", "b.c"}, locked(reference("/Action/Include/Fields[(a)]"), "/Lock<</Action/Include/Fields[(b.c)]>>"))
}

func TestAdobesOwnFormsAreTold(t *testing.T) {
	field := widget("/FT/Tx/T(a)")
	const xfa = "/XFA[(template) 5 0 R]"
	for name, tc := range map[string]struct {
		data []byte
		want doc.FormKind
	}{
		"normal":                 {formFile("/Fields[4 0 R]", "4 0 R", field), doc.NormalForm},
		"empty":                  {formFile("/Fields[]", ""), doc.NoForm},
		"with a copy":            {formFile("/Fields[4 0 R]"+xfa, "4 0 R", field), doc.XFAToo},
		"with an empty copy":     {formFile("/Fields[4 0 R]/XFA[]", "4 0 R", field), doc.NormalForm},
		"in a single stream":     {formFile("/Fields[4 0 R]/XFA 5 0 R", "4 0 R", field, "<</Length 0>>\nstream\n\nendstream"), doc.XFAToo},
		"alone":                  {formFile("/Fields[]"+xfa, ""), doc.XFAOnly},
		"with fields on no page": {formFile("/Fields[4 0 R]"+xfa, "", field), doc.XFAOnly},
		"with only a signature":  {formFile("/Fields[4 0 R]"+xfa, "4 0 R", widget("/FT/Sig/T(a)")), doc.XFAOnly},
	} {
		assert.Equal(t, tc.want, formOf(t, tc.data).Kind, name)
	}
}

func TestTheTabKeyGoesTheWayThePageSays(t *testing.T) {
	order := func(attributes string, rects ...[4]int) (list []int) {
		var annots, fields strings.Builder
		var objects []string
		for i, r := range rects {
			fmt.Fprintf(&annots, "%d 0 R ", firstField+i)
			objects = append(objects, fmt.Sprintf("<</Subtype/Widget/FT/Tx/T(%d)/Rect[%d %d %d %d]>>", i, r[0], r[1], r[2], r[3]))
		}
		form := formOf(t, written("", append([]string{
			"<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[" + fields.String() + "]>>>>",
			"<</Type/Pages/Kids[3 0 R]/Count 1/MediaBox[0 0 100 100]" + attributes + ">>", "<</Type/Page/Parent 2 0 R/Annots[" + annots.String() + "]" + attributes + ">>",
		}, objects...)...))
		for _, spot := range form.Pages[0] {
			list = append(list, spot.Field)
		}
		return list
	}
	// 1 stands a little higher than 3 in the same row, and 0 is the last.
	places := [][4]int{{10, 10, 30, 20}, {60, 82, 80, 95}, {10, 50, 30, 60}, {10, 80, 30, 90}, {60, 50, 80, 60}}
	assert.Equal(t, []int{0, 1, 2, 3, 4}, order("", places...))
	assert.Equal(t, []int{0, 1, 2, 3, 4}, order("/Tabs/S", places...))
	assert.Equal(t, []int{3, 1, 2, 4, 0}, order("/Tabs/R", places...))
	assert.Equal(t, []int{3, 2, 0, 1, 4}, order("/Tabs/C", places...))
	// Turned clockwise, the left column is the top row, read from the bottom of the page upwards.
	assert.Equal(t, []int{0, 2, 3, 4, 1}, order("/Tabs/R/Rotate 90", places...))
}

func TestPagesHaveTheirOwnPlaces(t *testing.T) {
	data := written("", "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[6 0 R]>>>>",
		"<</Type/Pages/Kids[3 0 R 4 0 R 5 0 R 5 0 R]/Count 4/MediaBox[0 0 100 100]>>",
		"<</Type/Page/Parent 2 0 R/Annots 9>>", "<</Type/Page/Parent 2 0 R/Annots[null 7 0 R]>>", "<</Type/Page/Parent 2 0 R/Annots[8 0 R]>>",
		"<</T(a)/FT/Tx/Kids[7 0 R 8 0 R]>>", widget("/Parent 6 0 R"), widget("/Parent 6 0 R"))
	form := formOf(t, data)
	require.Len(t, form.Fields, 1)
	var at [][2]int
	for _, p := range form.Fields[0].Places {
		at = append(at, [2]int{p.Page, p.Index})
	}
	assert.Equal(t, [][2]int{{1, 1}, {2, 0}, {3, 0}}, at, "the last page is in the file twice")
	assert.Equal(t, [][]doc.Spot{nil, {{Field: 0, Place: 0}}, {{Field: 0, Place: 1}}, {{Field: 0, Place: 2}}}, form.Pages)
}

// PDFium is told by its index which annotation is meant.
func TestPlacesHaveTheIndexThatPDFiumGives(t *testing.T) {
	annots := "7 " + widget("/FT/Tx/T(a)") + " null 99 0 R (x) 4 0 R <</Subtype/Square/Rect[0 0 5 5]>> 5 0 R"
	at := func(left int, name string) string {
		return fmt.Sprintf("<</Type/Annot/Subtype/Widget/Rect[%d 40 90 60]/FT/Tx/T(%s)>>", left, name)
	}
	data := formFile("/Fields[]", annots, at(20, "b"), at(30, "c"))
	want := map[int]float64{}
	for _, f := range formOf(t, data).Fields {
		want[f.Places[0].Index] = f.Places[0].Look.Rect[0]
	}
	require.Len(t, want, 3)
	src, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), "")
	require.NoError(t, err)
	e := enginetest.Start(t, pdftest.CompileCache(filepath.Join(os.TempDir(), "dpdf-test-compiled")))
	require.NoError(t, e.With(t.Context(), src, engine.Interactive, func(d engine.Doc) error {
		found, err := d.Annots(0)
		require.NoError(t, err)
		got := map[int]float64{}
		for index := range want {
			require.Less(t, index, len(found))
			got[index] = found[index].Rect[0]
		}
		assert.Equal(t, want, got)
		return nil
	}))
}

func TestAProtectedFormIsRead(t *testing.T) {
	data, err := Encrypt(t.Context(), pdftest.Invoice(""), "pw")
	require.NoError(t, err)
	form, err := ReadForm(t.Context(), section(data), "pw")
	require.NoError(t, err)
	assert.Equal(t, formOf(t, pdftest.Invoice("")), form)
	_, err = ReadForm(t.Context(), section(data), "wrong")
	assert.Error(t, err)
}

func TestHostileFormsEnd(t *testing.T) {
	many := func(count, first int) string {
		var b strings.Builder
		for i := range count {
			fmt.Fprintf(&b, "%d 0 R ", first+i)
		}
		return b.String()
	}
	chain := func(depth int, entry func(i int) string) (objects []string) {
		for i := range depth {
			objects = append(objects, entry(firstField+i))
		}
		return objects
	}
	fields := func(count int, entries string) (objects []string) {
		for i := range count {
			objects = append(objects, fmt.Sprintf("<</FT/Tx/T(%d)%s>>", i, entries))
		}
		return objects
	}
	t.Run("too much", func(t *testing.T) {
		long := strings.Repeat("n", 1000)
		for name, data := range map[string][]byte{
			"fields":            formFile("/Fields["+many(maxFields+1, firstField)+"]", "", fields(maxFields+1, "")...),
			"places of a field": formFile("/Fields[4 0 R]", strings.Repeat("4 0 R ", maxFields+1), widget("/FT/Tx/T(a)")),
			"parts":             formFile("/Fields[4 0 R]", "", "<</FT/Tx/T(a)/Kids["+strings.Repeat("<<>>", maxFormNodes+1)+"]>>"),
			"depth": formFile("/Fields[4 0 R]", "", chain(maxDepth+5, func(i int) string {
				return fmt.Sprintf("<</FT/Tx/T(a)/Kids[%d 0 R]>>", i+1)
			})...),
			"depth upwards": formFile("", "4 0 R", chain(maxDepth+5, func(i int) string {
				return widget(fmt.Sprintf("/FT/Tx/T(a)/Parent %d 0 R", i+1))
			})...),
			"a name": formFile("/Fields[4 0 R]", "", "<</FT/Tx/T("+strings.Repeat("a", maxFieldName+1)+")>>"),
			"a name with its parents": formFile("/Fields[4 0 R]", "", chain(10, func(i int) string {
				return fmt.Sprintf("<</FT/Tx/T(%s)/Kids[%d 0 R]>>", long, i+1)
			})...),
		} {
			t.Run(name, func(t *testing.T) {
				form, err := ReadForm(t.Context(), section(data), "")
				assert.ErrorIs(t, err, ErrTooLarge)
				assert.Equal(t, doc.Form{}, form)
			})
		}
	})
	t.Run("the same thing again and again", func(t *testing.T) {
		pdftest.TooSlowWithRace(t)
		const count = 5000
		for name, tc := range map[string]struct{ entries, shared string }{
			"list of parts":   {"/Kids 4 0 R", "[" + strings.Repeat("null ", 50_000) + "]"},
			"list of options": {"/FT/Ch/Opt 4 0 R", "[" + strings.Repeat("(a)", maxOptions) + "]"},
			"label":           {"/TU 4 0 R", "(" + strings.Repeat("a", 30_000) + ")"},
			"value":           {"/V 4 0 R", "(" + strings.Repeat("a", maxFieldValue) + ")"},
			"script":          {"/AA<</C<</S/JavaScript/JS 4 0 R>>>>", "(" + strings.Repeat("a", 60_000) + ")"},
		} {
			t.Run(name, func(t *testing.T) {
				data := formFile("/Fields["+many(count, firstField+1)+"]", "", append([]string{tc.shared}, fields(count, tc.entries)...)...)
				_, err := ReadForm(t.Context(), section(data), "")
				assert.ErrorIs(t, err, ErrTooLarge)
			})
		}
	})
	t.Run("a signature that names a group again and again", func(t *testing.T) {
		const count = 5000
		objects := append([]string{
			"<</T(s)/FT/Sig/V<</Contents<30>>>/Lock<</Action/Include/Fields[" + strings.Repeat("(g)", count) + "]>>>>",
			"<</T(g)/FT/Tx/Kids[" + many(count, 6) + "]>>",
		}, fields(count, "")...)
		_, err := ReadForm(t.Context(), section(formFile("/Fields[4 0 R 5 0 R]", "", objects...)), "")
		assert.ErrorIs(t, err, ErrTooLarge)
	})
	t.Run("nonsense", func(t *testing.T) {
		for name, tc := range map[string]struct {
			data []byte
			want int // fields
		}{
			"a loop of parts":        {formFile("/Fields[4 0 R]", "", "<</T(a)/FT/Tx/Kids[5 0 R]>>", "<</T(b)/Kids[4 0 R 5 0 R]>>"), 1},
			"a loop of parents":      {formFile("", "4 0 R", widget("/T(a)/FT/Tx/Parent 5 0 R"), "<</Parent 4 0 R>>"), 1},
			"its own parent":         {formFile("", "4 0 R", widget("/FT/Tx/Parent 4 0 R")), 1},
			"a list of itself":       {formFile("/Fields 4 0 R", "", "[4 0 R]"), 0},
			"no lists":               {formFile("/Fields 7/CO(a)/XFA 7/DA[]/Q(a)", "4 0 R", widget("/T(a)/FT/Tx/Kids 7/AA 7/MK 7/BS 7/AP 7/Opt 7/F(a)/Ff/x/Parent 7")), 1},
			"entries of other types": {formFile("/Fields[7(a)/b null[]]", "7(a)/b null[]"), 0},
			"a type that is none":    {formFile("/Fields[4 0 R]", "4 0 R", widget("/T(a)/FT(Tx)")), 0},
			"the form is no form":    {written("", "<</Type/Catalog/Pages 2 0 R/AcroForm[7]>>", onePage, page), 0},
			"huge numbers": {formFile("/Fields[4 0 R]", "4 0 R",
				widget("/T(a)/FT/Tx/Ff 16777216/MaxLen 99999999999999/Q 99999999999999/F 99999999999999/MK<</R 99999999999999/BC[1e99]>>/BS<</W 1e99>>")), 1},
		} {
			t.Run(name, func(t *testing.T) {
				form, err := ReadForm(t.Context(), section(tc.data), "")
				require.NoError(t, err)
				assert.Len(t, form.Fields, tc.want)
				for _, f := range form.Fields {
					for _, p := range f.Places {
						assert.False(t, math.IsInf(p.Look.Border, 0))
					}
				}
			})
		}
	})
	t.Run("formulas beyond the limits aren't known", func(t *testing.T) {
		script := `/AA<</C<</S/JavaScript/JS(AFSimple_Calculate\("SUM", "g"\))>>>>`
		objects := append([]string{"<</T(g)/FT/Tx/Kids[" + many(101, 5) + "]>>"}, fields(101, "")...)
		objects = append(objects, fields(150, script)...)
		form := formOf(t, formFile("/Fields[4 0 R "+many(150, 106)+"]", "", objects...))
		known := 0
		for i := range form.Fields {
			if form.Fields[i].Formula != nil {
				known++
				assert.Len(t, form.Fields[i].Formula.Inputs, 101)
			}
		}
		assert.Equal(t, maxInputs/101, known)
		assert.True(t, form.HasUnknownFormula())

		form = formOf(t, formFile("/Fields["+many(maxFormulas+1, firstField)+"]", "", fields(maxFormulas+1, strings.Replace(script, `"g"`, `"none"`, 1))...))
		assert.Len(t, form.Order, maxFormulas)
	})
}

func FuzzTextLook(f *testing.F) {
	f.Add("0 0 1 rg /Helv 12 Tf")
	f.Add("/F#201 0 Tf 0.1 0.2 0.3 0.4 k -1e400 g")
	f.Fuzz(func(t *testing.T, line string) {
		color, size := textLook(line)
		assert.Regexp(t, "^#[0-9a-f]{6}$", color)
		assert.True(t, size >= 0 && size <= largestFontSize)
	})
}
