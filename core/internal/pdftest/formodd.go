package pdftest

import (
	"fmt"
	"strings"
)

// OddValues is one page of fields whose values the app would not write like that: too long, with line breaks, other
// letters or a choice the field doesn't offer. The fields after "empty" hold nothing.
func OddValues() []byte {
	d := newDocument()
	annots := d.reserve()
	d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", annots), text("F2", 20, 60, 800, "Odd values"))
	var all strings.Builder
	at := 0
	// two columns, from the top
	next := func(height int) string {
		x, y := 60+at%2*260, 750-at/2*48
		at++
		return fmt.Sprintf("/Type/Annot/Subtype/Widget/F 4/Rect[%d %d %d %d]/DA(/F1 12 Tf 0 g)", x, y+40-height, x+200, y+40)
	}
	field := func(name string, height int, entries string) {
		fmt.Fprintf(&all, "%d 0 R ", d.add("<<%s/T(%s)%s>>", next(height), name, entries))
	}
	const towns = "/Opt[(Aachen)(Hamburg)(Vienna)]"
	field("limit", 20, "/FT/Tx/MaxLen 5/V(1234567890)")
	field("breaks", 20, `/FT/Tx/V(one\ntwo)`)
	field("endings", 40, `/FT/Tx/Ff 4096/V(a\r\nb\rc)`)
	field("capped", 40, `/FT/Tx/Ff 4096/MaxLen 3/V(abcdef\r\nghij)`)
	// two Chinese letters, a no-break space and a tab
	field("letters", 20, "/FT/Tx/V<FEFF4E2D658700A00078000900792028007A>")
	field("spaces", 20, "/FT/Tx/V(  tail   )")
	field("huge", 20, "/FT/Tx/V("+strings.Repeat("x", 40_000)+")")
	field("comb", 20, "/FT/Tx/Ff 16777216/MaxLen 4/V(123456789)")
	field("combed", 20, `/FT/Tx/Ff 16777216/MaxLen 8/V(12\r\n34)`)
	field("number", 20, `/FT/Tx/V(1234.5)/AA<</F<</S/JavaScript/JS(AFNumber_Format\(2, 2, 0, 0, "", true\);)>>>>`)
	field("words", 20, `/FT/Tx/V(about 5)/AA<</F<</S/JavaScript/JS(AFNumber_Format\(2, 2, 0, 0, "", true\);)>>>>`)
	field("choice", 20, "/FT/Ch/Ff 131072/V(Nowhere)"+towns)
	field("own", 20, "/FT/Ch/Ff 393216/V(Somewhere)"+towns)
	field("picks", 40, "/FT/Ch/V(Nope)"+towns)
	field("several", 40, "/FT/Ch/Ff 2097152/V[(Hamburg)(Nope)]"+towns)
	field("tick", 20, "/FT/Btn/V/Maybe/AS/Off/MK<</BC[0 0 0]>>")
	way := d.reserve()
	var kids strings.Builder
	for _, on := range []string{"car", "train"} {
		number := d.add("<<%s/Parent %d 0 R/AS/Off/MK<</BC[0 0 0]>>/AP<</N<</%s<<>>>>>>>>", next(20), way, on)
		fmt.Fprintf(&kids, "%d 0 R ", number)
		fmt.Fprintf(&all, "%d 0 R ", number)
	}
	d.set(way, "<</T(way)/FT/Btn/Ff 49152/V/boat/Kids[%s]>>", kids.String())
	field("empty", 20, "/FT/Ch/Ff 131072"+towns)
	field("emptyown", 20, "/FT/Ch/Ff 393216"+towns)
	field("twins", 20, "/FT/Ch/Ff 393216/Opt[[(e1)(Same)][(e2)(Same)]]")
	field("cross", 20, "/FT/Ch/Ff 393216/Opt[[(A)(B)][(B)(C)]]")
	field("notes", 40, "/FT/Tx/Ff 4096")
	field("last", 20, "/FT/Tx")
	d.set(annots, "[%s]", all.String())
	roots := strings.Replace(all.String(), kids.String(), fmt.Sprintf("%d 0 R ", way), 1)
	return d.finish(fmt.Sprintf("/AcroForm<</Fields[%s]/DR<</Font<</F1 %d 0 R>>>>>>", roots, d.regular))
}

// ColoredFields is one page of fields with their own look: a fill color and a black block where text would be. The
// last one is empty.
func ColoredFields() []byte {
	d := newDocument()
	annots := d.reserve()
	d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", annots), text("F2", 20, 60, 800, "Colored fields"))
	var all strings.Builder
	for i, field := range []struct{ name, fill, block string }{
		{"white", "1 1 1", "0 g 10 5 60 20 re f"},
		{"yellow", "1 1 0", "0 g 10 5 60 20 re f"},
		{"red", "1 0 0", "0 g 10 5 60 20 re f"},
		{"blue", "0.6 0.8 1", "0 g 10 5 60 20 re f"},
		{"bare", "1 1 1", ""},
	} {
		look := d.stream("/Type/XObject/Subtype/Form/BBox[0 0 200 30]/Resources<<>>",
			field.fill+" rg 0 0 200 30 re f "+field.block)
		value := "/V(x)"
		if field.block == "" {
			value = ""
		}
		y := 720 - i*48
		fmt.Fprintf(&all, "%d 0 R ", d.add("<</Type/Annot/Subtype/Widget/F 4/Rect[60 %d 260 %d]/FT/Tx/T(%s)%s/DA(/F1 12 Tf 0 g)/MK<</BG[%s]>>/AP<</N %d 0 R>>>>",
			y, y+30, field.name, value, field.fill, look))
	}
	d.set(annots, "[%s]", all.String())
	return d.finish(fmt.Sprintf("/AcroForm<</Fields[%s]/DR<</Font<</F1 %d 0 R>>>>>>", all.String(), d.regular))
}

// FieldsAndLinks is one page with a line of text, a link to a web address, a field to fill in and a read-only one with
// a label.
func FieldsAndLinks() []byte {
	d := newDocument()
	annots := d.reserve()
	d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", annots), text("F2", 20, 60, 800, "Fields and links")+" "+text("F1", 12, 60, 660, "Read the terms"))
	link := d.add("<</Type/Annot/Subtype/Link/Rect[60 655 160 675]/Border[0 0 0]/A<</S/URI/URI(https://example.com/terms)>>>>")
	line := d.add("<</Type/Annot/Subtype/Widget/F 4/Rect[60 560 260 580]/FT/Tx/T(line)/DA(/F1 12 Tf 0 g)>>")
	fixed := d.add("<</Type/Annot/Subtype/Widget/F 4/Rect[60 500 260 520]/FT/Tx/Ff 1/T(fixed)/TU(Set by the office)/DA(/F1 12 Tf 0 g)>>")
	d.set(annots, "[%d 0 R %d 0 R %d 0 R]", link, line, fixed)
	return d.finish(fmt.Sprintf("/AcroForm<</Fields[%d 0 R %d 0 R]/DR<</Font<</F1 %d 0 R>>>>>>", line, fixed, d.regular))
}
