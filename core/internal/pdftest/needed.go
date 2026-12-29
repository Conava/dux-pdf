package pdftest

import (
	"fmt"
	"strings"
)

// NeededPlaces are where the fields of Needed are, by name. A radio button is named by its group and state.
func NeededPlaces() map[string][4]float64 {
	places := map[string][4]float64{}
	names := []string{
		"text", "dropdown", "list", "open list", "bare", "stale", "comb", "lines", "right", "tick", "as off", "as on",
		"radio a", "radio b", "good", "cleared", "label", "embedded",
	}
	for i, name := range names {
		y := 760 - float64(i)*40
		width := 200.0
		if name == "tick" || name == "as off" || name == "as on" || strings.HasPrefix(name, "radio ") {
			width = 20
		}
		places[name] = [4]float64{60, y, 60 + width, y + 30}
	}
	return places
}

// Needed has a filled form that asks the viewer to draw the values, as LibreOffice writes it: the looks of the fields
// that hold text are empty, and the box "tick" holds "Yes" while its looks are called "on" and "Off". "bare" has no
// look at all, "stale" has a red one of an older value and "cleared" one of a value that is gone, and "as off" and
// "as on" show the other state than the one they hold. The red look of "good" shows the value it has. The read-only
// "label" has a red look and no value, and the text of the one of "embedded" is written as numbers.
func Needed() []byte {
	d := newDocument()
	list := d.reserve()
	page := d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", list), "")
	places := NeededPlaces()
	var annots, fields strings.Builder
	widget := func(name, entries string) int {
		r := places[name]
		n := d.add("<</Type/Annot/Subtype/Widget/F 4/P %d 0 R/Rect[%g %g %g %g]/DA(/F1 12 Tf 0 g)%s>>",
			page, r[0], r[1], r[2], r[3], entries)
		fmt.Fprintf(&annots, "%d 0 R ", n)
		if !strings.Contains(entries, "/Parent ") {
			fmt.Fprintf(&fields, "%d 0 R ", n)
		}
		return n
	}
	form := func(name, content string) int {
		r := places[name]
		return d.stream(fmt.Sprintf("/Type/XObject/Subtype/Form/BBox[0 0 %g %g]/Resources<<>>", r[2]-r[0], r[3]-r[1]), content)
	}
	const nothing = "/Tx BMC\nEMC\n"
	empty := func(name string) string { return fmt.Sprintf("/AP<</N %d 0 R>>", form(name, nothing)) }
	states := func(name, on string) string {
		return fmt.Sprintf("/AP<</N<</%s %d 0 R/Off %d 0 R>>>>", on, form(name, "0 g 4 4 12 22 re f"), form(name, nothing))
	}
	text := func(name, entries string) {
		widget(name, fmt.Sprintf("/T(%s)%s", name, entries))
	}
	text("text", "/FT/Tx/V(Main Street)"+empty("text"))
	text("dropdown", "/FT/Ch/Ff 131072/Opt[(Austria)(Spain)]/V(Austria)"+empty("dropdown"))
	text("list", "/FT/Ch/Opt[(Austria)(Spain)]/V(Spain)"+empty("list"))
	text("open list", "/FT/Ch/Opt[(Austria)(Spain)]"+empty("open list"))
	text("bare", "/FT/Tx/V(No look)")
	written := func(name, text string) string {
		r := places[name]
		stream := d.stream(fmt.Sprintf("/Type/XObject/Subtype/Form/BBox[0 0 %g %g]/Resources<</Font<</F1 %d 0 R>>>>",
			r[2]-r[0], r[3]-r[1], d.regular), fmt.Sprintf("/Tx BMC\nBT 1 0 0 rg /F1 24 Tf 2 6 Td %s Tj ET\nEMC\n", text))
		return fmt.Sprintf("/AP<</N %d 0 R>>", stream)
	}
	text("stale", "/FT/Tx/V(Newer)"+written("stale", "(Older)"))
	text("good", "/FT/Tx/V(Real \\(look\\))"+written("good", "(Real \\(look\\))"))
	text("cleared", "/FT/Tx/V()"+written("cleared", "(Gone)"))
	text("label", "/FT/Tx/Ff 1"+written("label", "(Label)"))
	text("embedded", "/FT/Tx/V(Something)"+written("embedded", "<536F6D65>"))
	text("comb", "/FT/Tx/Ff 16777216/MaxLen 4/V(WWWW)"+empty("comb"))
	text("lines", "/FT/Tx/Ff 4096/V(first\\rsecond)"+empty("lines"))
	text("right", "/FT/Tx/Q 2/V(right)"+empty("right"))
	text("tick", "/FT/Btn/V/Yes/DV/Yes/AS/Yes"+states("tick", "on"))
	text("as off", "/FT/Btn/V/Yes/AS/Off"+states("as off", "Yes"))
	text("as on", "/FT/Btn/V/Off/AS/Yes"+states("as on", "Yes"))
	radio := d.reserve()
	a := widget("radio a", fmt.Sprintf("/Parent %d 0 R/AS/a", radio)+states("radio a", "a"))
	b := widget("radio b", fmt.Sprintf("/Parent %d 0 R/AS/Off", radio)+states("radio b", "b"))
	d.set(radio, "<</FT/Btn/Ff 32768/T(radio)/V/b/Kids[%d 0 R %d 0 R]>>", a, b)
	fmt.Fprintf(&fields, "%d 0 R ", radio)
	d.set(list, "[%s]", annots.String())
	return d.finish(fmt.Sprintf("/AcroForm<</Fields[%s]/DR<</Font<</F1 %d 0 R>>>>/NeedAppearances true>>", fields.String(), d.regular))
}
