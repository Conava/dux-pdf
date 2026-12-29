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
		"radio a", "radio b", "good", "cleared", "label", "embedded", "no", "zero", "false", "unsaid",
	}
	for i, name := range names {
		y := 760 - float64(i)*35
		width := 200.0
		if name == "tick" || name == "as off" || name == "as on" || name == "no" || name == "zero" || name == "false" || name == "unsaid" || strings.HasPrefix(name, "radio ") {
			width = 20
		}
		places[name] = [4]float64{60, y, 60 + width, y + 30}
	}
	return places
}

// Needed has a filled form that asks the viewer to draw the values, as LibreOffice writes it: the looks of the fields
// that hold text show nothing, and the box "tick" holds "Yes" while its looks are called "on" and "Off". "bare" has no
// look at all, and "as off" and "as on" show the other state than the one they hold. The fields "stale" to "embedded"
// have red looks that show something, whatever they hold. The boxes "no", "zero" and "false" are off.
// "unsaid" is on, and only its look says so.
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
	// Clips and shows an empty string, which draws nothing either.
	text("right", fmt.Sprintf("/FT/Tx/Q 2/V(right)/AP<</N %d 0 R>>", form("right", "/Tx BMC\nq 1 1 198 28 re W n BT () Tj ET Q\nEMC\n")))
	text("no", "/FT/Btn/V/No/DV/No/AS/Off"+states("no", "Yes"))
	text("zero", "/FT/Btn/V(0)/AS/Off"+states("zero", "Yes"))
	text("false", "/FT/Btn/V(false)/AS/Off"+states("false", "Yes"))
	text("unsaid", "/FT/Btn/AS/Yes"+states("unsaid", "Yes"))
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

// SharedLook has a form whose places all have the same look, which unpacks to size bytes and shows nothing.
func SharedLook(places, size int) []byte {
	d := newDocument()
	list := d.reserve()
	page := d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", list), "")
	packed := Deflate([]byte(strings.Repeat(" ", size)))
	look := d.add("<</Type/XObject/Subtype/Form/BBox[0 0 20 20]/Length %d/Filter/FlateDecode>>\nstream\n%s\nendstream", len(packed), packed)
	field := d.reserve()
	var kids strings.Builder
	for range places {
		fmt.Fprintf(&kids, "%d 0 R ", d.add("<</Type/Annot/Subtype/Widget/P %d 0 R/Parent %d 0 R/Rect[0 0 20 20]/AP<</N %d 0 R>>>>", page, field, look))
	}
	d.set(field, "<</FT/Tx/T(shared)/V(value)/Kids[%s]>>", kids.String())
	d.set(list, "[%s]", kids.String())
	return d.finish(fmt.Sprintf("/AcroForm<</Fields[%d 0 R]/NeedAppearances true>>", field))
}
