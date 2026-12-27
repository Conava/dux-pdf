package pdftest

import (
	"fmt"
	"strings"
)

// Look is where a field of Form or BareForm shows on its page, in PDF user space, and the color of its appearance.
type Look struct {
	Name  string
	Page  int
	Rect  [4]float64
	Color [3]byte // red, green, blue; black for a look that PDFium makes itself
}

// FormLooks are the fields of Form that are on screen.
func FormLooks() []Look {
	return []Look{
		{"text", 0, [4]float64{60, 700, 260, 730}, [3]byte{255, 0, 0}},
		{"ticked", 0, [4]float64{60, 660, 80, 680}, [3]byte{0, 255, 0}},
		{"unticked", 0, [4]float64{100, 660, 120, 680}, [3]byte{0, 0, 255}},
		{"radio chosen", 0, [4]float64{60, 620, 80, 640}, [3]byte{255, 0, 255}},
		{"radio other", 0, [4]float64{100, 620, 120, 640}, [3]byte{0, 255, 255}},
		{"drop-down", 0, [4]float64{60, 580, 200, 600}, [3]byte{255, 255, 0}},
		{"list", 0, [4]float64{60, 510, 200, 560}, [3]byte{255, 0, 0}},
		{"signature", 0, [4]float64{60, 420, 260, 470}, [3]byte{0, 0, 255}},
		{"button", 0, [4]float64{300, 420, 380, 450}, [3]byte{0, 255, 0}},
		{"turned", 1, [4]float64{60, 700, 260, 730}, [3]byte{255, 0, 0}},
		{"cropped", 2, [4]float64{100, 600, 300, 630}, [3]byte{0, 0, 255}},
	}
}

// FormUnseen are fields of Form that have a look and stay off the screen.
func FormUnseen() []Look {
	return []Look{
		{"hidden", 0, [4]float64{300, 700, 400, 730}, [3]byte{255, 0, 0}},
		{"for print only", 0, [4]float64{300, 650, 400, 680}, [3]byte{255, 0, 0}},
		{"not shown on screen", 0, [4]float64{300, 600, 400, 630}, [3]byte{255, 0, 0}},
	}
}

type formDocument struct {
	*document
	bare   bool
	annots []strings.Builder
	fields strings.Builder
}

func (f *formDocument) look(l Look, states ...string) string {
	form := func(color [3]byte) int {
		w, h := l.Rect[2]-l.Rect[0], l.Rect[3]-l.Rect[1]
		return f.stream(fmt.Sprintf("/Type/XObject/Subtype/Form/BBox[0 0 %g %g]/Resources<<>>", w, h),
			fmt.Sprintf("%d %d %d rg 0 0 %g %g re f", color[0]/255, color[1]/255, color[2]/255, w, h))
	}
	if len(states) == 0 {
		return fmt.Sprintf("/AP<</N %d 0 R>>", form(l.Color))
	}
	// The state that isn't chosen is grey, so a wrong one shows.
	on, off := l.Color, [3]byte{0, 0, 0}
	chosen := states[0]
	if chosen == "Off" {
		on, off = off, l.Color
	}
	return fmt.Sprintf("/AS/%s/AP<</N<</%s %d 0 R/Off %d 0 R>>>>", chosen, states[1], form(on), form(off))
}

// widget adds an annotation to a page, and to the form's fields unless entries name a parent.
func (f *formDocument) widget(page int, rect [4]float64, entries string) int {
	n := f.add("<</Type/Annot/Subtype/Widget/P %d 0 R/Rect[%g %g %g %g]%s>>",
		f.kids[page], rect[0], rect[1], rect[2], rect[3], entries)
	fmt.Fprintf(&f.annots[page], "%d 0 R ", n)
	if !strings.Contains(entries, "/Parent ") {
		fmt.Fprintf(&f.fields, "%d 0 R ", n)
	}
	return n
}

// Form has a filled form with every kind of field on page 1, one field on a turned page 2 and one on page 3, whose
// crop box starts off the corner. Every field has a look, of one color each. The list of page 1 also has an entry
// that is no annotation.
func Form() []byte { return form(false) }

// BareForm is Form without looks for the fields that hold text, as some programs write them: the file asks the viewer
// to make them.
func BareForm() []byte { return form(true) }

func form(bare bool) []byte {
	f := &formDocument{document: newDocument(), bare: bare}
	lists := []int{f.reserve(), f.reserve(), f.reserve()}
	for i, attributes := range []string{"", "/Rotate 90", "/CropBox[60 80 500 700]"} {
		f.page(595, 842, fmt.Sprintf("/Annots %d 0 R%s", lists[i], attributes),
			text("F1", 12, 70, 760-float64(i)*100, fmt.Sprintf("Form, page %d", i+1)))
	}
	f.annots = make([]strings.Builder, len(lists))
	f.annots[0].WriteString("7 ")

	looks := FormLooks()
	held := func(l Look) string {
		if bare {
			return "/DA(/F1 12 Tf 0 g)"
		}
		return "/DA(/F1 12 Tf 0 g)" + f.look(l)
	}
	f.widget(0, looks[0].Rect, "/F 4/FT/Tx/T(name)/V(Ada Lovelace)"+held(looks[0]))
	f.widget(0, looks[1].Rect, "/F 4/FT/Btn/T(ticked)/V/Yes"+f.look(looks[1], "Yes", "Yes"))
	f.widget(0, looks[2].Rect, "/F 4/FT/Btn/T(unticked)/V/Off"+f.look(looks[2], "Off", "Yes"))
	radio := f.reserve()
	first := f.widget(0, looks[3].Rect, fmt.Sprintf("/F 4/Parent %d 0 R", radio)+f.look(looks[3], "a", "a"))
	second := f.widget(0, looks[4].Rect, fmt.Sprintf("/F 4/Parent %d 0 R", radio)+f.look(looks[4], "Off", "b"))
	f.set(radio, "<</FT/Btn/Ff 32768/T(radio)/V/a/Kids[%d 0 R %d 0 R]>>", first, second)
	fmt.Fprintf(&f.fields, "%d 0 R ", radio)
	f.widget(0, looks[5].Rect, "/F 4/FT/Ch/Ff 131072/T(color)/Opt[(Red)(Green)]/V(Green)"+held(looks[5]))
	f.widget(0, looks[6].Rect, "/F 4/FT/Ch/T(size)/Opt[(Small)(Large)]/V(Large)"+held(looks[6]))
	f.widget(0, looks[7].Rect, "/F 4/FT/Sig/T(signature)"+f.look(looks[7]))
	f.widget(0, looks[8].Rect, "/F 4/FT/Btn/Ff 65536/T(send)"+f.look(looks[8]))
	f.widget(1, looks[9].Rect, "/F 4/FT/Tx/T(turned)/V(Sideways)"+held(looks[9]))
	f.widget(2, looks[10].Rect, "/F 4/FT/Tx/T(cropped)/V(Cropped)"+held(looks[10]))
	// Hidden, then no view and print, then no view alone.
	for i, flags := range []int{2, 36, 32} {
		l := FormUnseen()[i]
		f.widget(0, l.Rect, fmt.Sprintf("/F %d/FT/Tx/T(unseen %d)/V(secret)/DA(/F1 12 Tf 0 g)", flags, i)+f.look(l))
	}

	for i, list := range lists {
		f.set(list, "[%s]", f.annots[i].String())
	}
	needed := ""
	if bare {
		needed = "/NeedAppearances true"
	}
	return f.finish(fmt.Sprintf("/AcroForm<</Fields[%s]/DR<</Font<</F1 %d 0 R>>>>%s>>", f.fields.String(), f.regular, needed))
}

// ManyFields has one page full of text fields, each with a look.
func ManyFields(count int) []byte {
	f := &formDocument{document: newDocument()}
	list := f.reserve()
	f.page(595, 842, fmt.Sprintf("/Annots %d 0 R", list), "")
	f.annots = make([]strings.Builder, 1)
	look := f.look(Look{Rect: [4]float64{0, 0, 4, 4}, Color: [3]byte{255, 0, 0}})
	for i := range count {
		x, y := float64(10+i%100*5), float64(820-i/100*5)
		f.widget(0, [4]float64{x, y, x + 4, y + 4}, fmt.Sprintf("/F 4/FT/Tx/T(f%d)/V(x)", i)+look)
	}
	f.set(list, "[%s]", f.annots[0].String())
	return f.finish(fmt.Sprintf("/AcroForm<</Fields[%s]>>", f.fields.String()))
}
