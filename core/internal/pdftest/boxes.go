package pdftest

import (
	"fmt"
	"strings"
)

// BoxLooks are where the push buttons of Boxes are.
func BoxLooks() []Look {
	return []Look{
		{"clear", 0, [4]float64{60, 560, 200, 588}, [3]byte{217, 217, 217}},
		{"print", 0, [4]float64{220, 560, 360, 588}, [3]byte{0, 0, 0}},
		{"save", 0, [4]float64{380, 560, 520, 588}, [3]byte{255, 255, 255}},
	}
}

// Boxes is a form of two pages with rows of fields for one character each: "p1" to "p6" before the longer "name", "n1"
// to "n3" before the checkbox "tick", "s1" before "lines", which takes several lines, and "r1" after "odd", which holds two
// characters all the same. "z1" and "z2" at the end of page 1 go on with "a1" and "a2" at the end of page 2, before the
// longer "after" and "e1", the last field. The push buttons are light, black and white, and have labels.
func Boxes() []byte {
	d := newDocument()
	lists := []int{d.reserve(), d.reserve()}
	for i, list := range lists {
		d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", list), text("F2", 20, 60, 790, fmt.Sprintf("Boxes, page %d", i+1)))
	}
	annots := make([]strings.Builder, len(lists))
	var fields strings.Builder
	add := func(page int, x, y, width float64, entries string) {
		number := d.add("<</Type/Annot/Subtype/Widget/F 4/Rect[%g %g %g %g]/DA(/F1 12 Tf 0 g)/MK<</BC[0 0 0]>>%s>>", x, y, x+width, y+17, entries)
		fmt.Fprintf(&annots[page], "%d 0 R ", number)
		fmt.Fprintf(&fields, "%d 0 R ", number)
	}
	row := func(page int, y float64, names ...string) {
		for i, name := range names {
			// not exactly in line, as forms drawn by hand are
			add(page, 60+float64(i)*16, y+float64(i%3)*0.4, 13, "/FT/Tx/MaxLen 1/T("+name+")")
		}
	}
	row(0, 740, "p1", "p2", "p3", "p4", "p5", "p6")
	add(0, 60, 710, 200, "/FT/Tx/T(name)")
	row(0, 680, "n1", "n2")
	add(0, 92, 680, 13, "/FT/Tx/Ff 16777216/MaxLen 1/T(n3)")
	add(0, 60, 650, 17, "/FT/Btn/T(tick)")
	add(0, 110, 650, 13, "/FT/Tx/MaxLen 1/T(s1)")
	add(0, 140, 650, 200, "/FT/Tx/Ff 4096/T(lines)")
	add(0, 60, 620, 40, "/FT/Tx/MaxLen 1/T(odd)/V(ab)")
	add(0, 110, 620, 13, "/FT/Tx/MaxLen 1/T(r1)")
	actions := []string{"/S/ResetForm", "/S/Named/N/Print", "/S/Named/N/SaveAs"}
	for i, look := range BoxLooks() {
		r := look.Rect
		shade := func(c byte) string { return fmt.Sprintf("%.3g", float64(c)/255) }
		ink := "0"
		if look.Color[0] == 0 {
			ink = "1"
		}
		drawn := d.stream(fmt.Sprintf("/Type/XObject/Subtype/Form/BBox[0 0 %g %g]/Resources<</Font<</F1 %d 0 R>>>>", r[2]-r[0], r[3]-r[1], d.regular),
			fmt.Sprintf("%s g 0 G 0.5 0.5 139 27 re B %s g ", shade(look.Color[0]), ink)+text("F1", 12, 30, 10, "Button "+look.Name))
		number := d.add("<</Type/Annot/Subtype/Widget/F 4/Rect[%g %g %g %g]/FT/Btn/Ff 65536/T(%s)/TU(What %s does)/A<<%s>>/AP<</N %d 0 R>>>>",
			r[0], r[1], r[2], r[3], look.Name, look.Name, actions[i], drawn)
		fmt.Fprintf(&annots[0], "%d 0 R ", number)
		fmt.Fprintf(&fields, "%d 0 R ", number)
	}
	row(0, 60, "z1", "z2")
	row(1, 90, "a1", "a2")
	add(1, 60, 60, 200, "/FT/Tx/T(after)")
	row(1, 30, "e1")
	for i, list := range lists {
		d.set(list, "[%s]", annots[i].String())
	}
	return d.finish(fmt.Sprintf("/AcroForm<</Fields[%s]/DR<</Font<</F1 %d 0 R>>>>>>", fields.String(), d.regular))
}
