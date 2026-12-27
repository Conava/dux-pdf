package pdftest

import (
	"fmt"
	"strings"
)

// LaTeXForm is a form as LaTeX with hyperref writes it: no field has a value or says its state, a group of radio
// buttons is one field per button with the same name, and only the first of them is in the list of fields.
func LaTeXForm() []byte {
	d := newDocument()
	annots := d.reserve()
	d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", annots), text("F1", 12, 60, 760, "Form"))
	name := func(s string) string { return `(\376\377\000` + strings.Join(strings.Split(s, ""), `\000`) + ")" }
	widget := func(y int, entries string) int {
		return d.add("<</Type/Annot/Subtype/Widget/Rect[150 %d 300 %d]/F 4/BS<</W 1/S/S>>/MK<</BC[1 0 0]/BG[1 1 1]%s>>", y, y+14, entries)
	}
	chosen := d.stream("/Type/XObject/Subtype/Form/BBox[0 0 4 7]/Resources<<>>", "0 0 4 7 re f")
	button := func(y int, state string) int {
		return widget(y, fmt.Sprintf(`/CA(H)>>/T%s/FT/Btn/Ff 49152/H/P/DA(/ZaDb 10 Tf 0 0 0 rg)/V/\Fld@default#20/AP<</N<</%s %d 0 R>>>>`, name("way"), state, chosen))
	}
	const helvetica = ">>/Q 0/DA(/Helv 10 Tf 0 0 0 rg)"
	const choices = `/Opt[[(\376\377\0001)(\376\377\000O\000n\000e)][(\376\377\0002)(\376\377\000T\000w\000o)]]`
	fields := []int{
		widget(700, helvetica+"/T"+name("name")+"/FT/Tx/DV()/V()"),
		widget(680, "/CA(4)>>/T"+name("tick")+"/FT/Btn/AP<</N<</Yes<<>>>>>>/DA(/ZaDb 10 Tf 0 0 0 rg)/V/Off/AS/Off"),
		button(660, `\376\377\0001`),
		button(640, `\376\377\0002`),
		widget(620, helvetica+"/T"+name("one")+"/FT/Ch/Ff 917504"+choices),
		widget(600, helvetica+"/T"+name("several")+"/FT/Ch/Ff 2097152"+choices),
		widget(580, helvetica+"/T"+name("total")+`/FT/Tx/V()/AA<</C<</S/JavaScript/JS(AFSimple_Calculate("SUM", new Array ("name"));)>>>>`),
	}
	refs := func(numbers []int) string {
		var b strings.Builder
		for _, number := range numbers {
			fmt.Fprintf(&b, "%d 0 R ", number)
		}
		return b.String()
	}
	d.set(annots, "[%s]", refs(fields))
	listed := append(append([]int{}, fields[:3]...), fields[4:]...)
	return d.finish(fmt.Sprintf("/AcroForm<</Fields[%s]/CO[%d 0 R]/DR<</Font<</Helv %d 0 R>>>>/DA(/Helv 10 Tf 0 g)/NeedAppearances true>>",
		refs(listed), fields[6], d.regular))
}

// Invoice has three lines with a price, a count and a total each, and below them their net, average, smallest and
// largest total. Every number has two decimals behind a comma, except the counts. The totals are calculated before
// what needs them, although they come last in the list of fields. A field "extra" with this script is added if it
// isn't empty.
func Invoice(script string) []byte {
	d := newDocument()
	annots := d.reserve()
	d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", annots), text("F2", 20, 60, 760, "Invoice"))
	const format = `/F<</S/JavaScript/JS(AFNumber_Format\(2, 2, 0, 0, "", true\);)>>`
	calculate := func(function, names string) string {
		return fmt.Sprintf(`/C<</S/JavaScript/JS(AFSimple_Calculate\("%s", new Array \(%s\)\);)>>`, function, names)
	}
	var widgets, results, totals strings.Builder
	widget := func(x, y int, entries, events string) int {
		number := d.add("<</Type/Annot/Subtype/Widget/F 4/Rect[%d %d %d %d]/MK<</BC[0 0 0]>>%s/AA<<%s>>>>", x, y, x+90, y+18, entries, events)
		fmt.Fprintf(&widgets, "%d 0 R ", number)
		return number
	}
	var groups [3]strings.Builder
	parents := [3]int{d.reserve(), d.reserve(), d.reserve()}
	for line := 1; line <= 3; line++ {
		y := 700 - line*24
		for column, events := range []string{format, "", calculate("PRD", fmt.Sprintf(`"price.%d", "count.%[1]d"`, line)) + format} {
			entries := fmt.Sprintf("/T(%d)/Parent %d 0 R", line, parents[column])
			if column == 2 {
				entries += "/Ff 1"
			}
			number := widget(60+column*100, y, entries, events)
			fmt.Fprintf(&groups[column], "%d 0 R ", number)
			if column == 2 {
				fmt.Fprintf(&totals, "%d 0 R ", number)
			}
		}
	}
	for column, name := range []string{"price", "count", "total"} {
		d.set(parents[column], "<</T(%s)/FT/Tx/DA(/F1 10 Tf 0 g)/Q 2/Kids[%s]>>", name, groups[column].String())
	}
	for i, result := range [][2]string{{"net", "SUM"}, {"average", "AVG"}, {"smallest", "MIN"}, {"largest", "MAX"}} {
		fmt.Fprintf(&results, "%d 0 R ", widget(260, 600-i*24, "/FT/Tx/Ff 1/T("+result[0]+")/DA(/F1 10 Tf 0 g)/Q 2", calculate(result[1], `"total"`)+format))
	}
	order := totals.String() + results.String()
	if script != "" {
		extra := widget(260, 480, "/FT/Tx/Ff 1/T(extra)/DA(/F1 10 Tf 0 g)/Q 2", "/C<</S/JavaScript/JS("+strings.NewReplacer("(", `\(`, ")", `\)`).Replace(script)+")>>")
		order += fmt.Sprintf("%d 0 R ", extra)
		fmt.Fprintf(&results, "%d 0 R ", extra)
	}
	d.set(annots, "[%s]", widgets.String())
	return d.finish(fmt.Sprintf("/AcroForm<</Fields[%s%d 0 R %d 0 R %d 0 R]/CO[%s]/DR<</Font<</F1 %d 0 R>>>>>>",
		results.String(), parents[0], parents[1], parents[2], order, d.regular))
}

// Questionnaire has three pages. The field "name" is on all of them, and the others are on page 1, one per line from
// the top, each in Questions. None has a value. The buttons of "ticked" and "way" have a look of the file, red when
// they are chosen and blue when not. level is that of a certification that isn't valid, 0 for no signature.
func Questionnaire(level int) []byte {
	d := newDocument()
	lists := []int{d.reserve(), d.reserve(), d.reserve()}
	for i, list := range lists {
		d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", list), text("F2", 20, 60, 780, fmt.Sprintf("Page %d", i+1)))
	}
	look := func(color string) int {
		return d.stream("/Type/XObject/Subtype/Form/BBox[0 0 20 20]/Resources<<>>", color+" rg 0 0 20 20 re f")
	}
	red, blue := look("1 0 0"), look("0 0 1")
	var first, fields strings.Builder
	place := func(name string, column int, entries string) int {
		r := Questions()[name]
		return d.add("<</Type/Annot/Subtype/Widget/F 4/Rect[%g %g %g %g]%s>>", r[0]+float64(column)*40, r[1], r[2]+float64(column)*40, r[3], entries)
	}
	field := func(name, entries string) {
		number := place(name, 0, fmt.Sprintf("/T(%s)/DA(/F1 12 Tf 0 g)%s", name, entries))
		fmt.Fprintf(&first, "%d 0 R ", number)
		fmt.Fprintf(&fields, "%d 0 R ", number)
	}
	states := func(on string) string {
		return fmt.Sprintf("/AS/Off/AP<</N<</%s %d 0 R/Off %d 0 R>>>>", on, red, blue)
	}
	name := d.reserve()
	var kids [3]int
	for i := range kids {
		kids[i] = place("name", 0, fmt.Sprintf("/Parent %d 0 R", name))
	}
	d.set(name, "<</T(name)/TU(Your name)/FT/Tx/DA(/F1 12 Tf 0 g)/Kids[%d 0 R %d 0 R %d 0 R]>>", kids[0], kids[1], kids[2])
	fmt.Fprintf(&first, "%d 0 R ", kids[0])
	fmt.Fprintf(&fields, "%d 0 R ", name)

	field("story", "/FT/Tx/Ff 4096")
	field("code", "/FT/Tx/Ff 16777216/MaxLen 6/MK<</BC[0 0 0]>>")
	field("ticked", "/FT/Btn"+states("Yes"))
	field("bare", "/FT/Btn/MK<</BC[0 0 0]>>")
	way := d.reserve()
	car := place("way", 0, fmt.Sprintf("/Parent %d 0 R", way)+states("car"))
	train := place("way", 1, fmt.Sprintf("/Parent %d 0 R", way)+states("train"))
	fmt.Fprintf(&first, "%d 0 R %d 0 R ", car, train)
	d.set(way, "<</T(way)/FT/Btn/Ff 49152/Kids[%d 0 R %d 0 R]>>", car, train)
	fmt.Fprintf(&fields, "%d 0 R ", way)
	field("color", "/FT/Ch/Ff 131072/Opt[[(r)(Red)][(g)(Green)]]")
	field("town", "/FT/Ch/Ff 393216/Opt[(Ulm)(Hof)]")
	field("sizes", "/FT/Ch/Ff 2097152/Opt[(S)(M)(L)(XL)]")
	field("fixed", "/FT/Tx/Ff 1")
	if level > 0 {
		value := d.add("<</Type/Sig/Filter/Adobe.PPKLite/SubFilter/adbe.pkcs7.detached/ByteRange%s/Contents<3080>/Reference[<</Type/SigRef/TransformMethod/DocMDP/TransformParams<</Type/TransformParams/P %d/V/1.2>>>>]>>", Unfitted, level)
		number := d.add("<</Type/Annot/Subtype/Widget/FT/Sig/T(Sig)/Rect[0 0 0 0]/V %d 0 R>>", value)
		fmt.Fprintf(&first, "%d 0 R ", number)
		fmt.Fprintf(&fields, "%d 0 R ", number)
	}
	d.set(lists[0], "[%s]", first.String())
	d.set(lists[1], "[%d 0 R]", kids[1])
	d.set(lists[2], "[%d 0 R]", kids[2])
	data := d.finish(fmt.Sprintf("/AcroForm<</Fields[%s]/DR<</Font<</F1 %d 0 R>>>>>>", fields.String(), d.regular))
	if level > 0 {
		data = Fitted(data)
	}
	return data
}

// Questions are where the fields of Questionnaire show. The second button of "way" is 40 points right of the first.
func Questions() map[string][4]float64 {
	places := map[string][4]float64{"way": {60, 540, 80, 560}, "ticked": {60, 580, 80, 600}, "bare": {100, 580, 120, 600}}
	for name, top := range map[string]float64{
		"name": 760, "story": 730, "code": 630, "color": 520, "town": 490, "sizes": 460, "fixed": 380,
	} {
		height := map[string]float64{"story": 80, "sizes": 60}[name]
		if height == 0 {
			height = 20
		}
		places[name] = [4]float64{60, top - height, 260, top}
	}
	return places
}

// AdobeForm has its fields in a format that only Adobe's own reader shows.
func AdobeForm() []byte {
	d := newDocument()
	d.page(595, 842, "", text("F2", 20, 60, 780, "Please wait"))
	return d.finish("/AcroForm<</Fields[]/XFA[(template)(<template/>)]>>")
}
