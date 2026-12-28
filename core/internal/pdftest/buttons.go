package pdftest

import (
	"fmt"
	"regexp"
	"strings"
)

// ButtonLooks are where the push buttons of Buttons are.
func ButtonLooks() []Look {
	names := []string{
		"save", "print", "print too", "reset", "reset some", "reset others", "script", "link", "submit", "program", "hide",
		"next page", "locked button", "scripted then print", "silent",
	}
	looks := make([]Look, len(names))
	for i, name := range names {
		x, y := 60+float64(i%3)*160, 420-float64(i/3)*40
		looks[i] = Look{name, 0, [4]float64{x, y, x + 140, y + 28}, [3]byte{0, 255, 0}}
	}
	return looks
}

// Buttons has a page with fields that hold other values than their defaults, and push buttons with every kind of
// action, at each place an action can be. "group" is the parent of two fields, and "total" adds "first" and "second".
func Buttons() []byte { return buttons(0, unsigned) }

// CertifiedButtons is Buttons with a signature that allows no change. It isn't valid.
func CertifiedButtons() []byte { return buttons(0, certified) }

// LockedButtons is Buttons with a signature that locks the field "kept". It isn't valid.
func LockedButtons() []byte { return buttons(0, locking) }

type signed int

const (
	unsigned signed = iota
	certified
	locking
)

// The extra content streams of page 1 do nothing.
func buttons(extra int, signature signed) []byte {
	f := &formDocument{document: newDocument(), annots: make([]strings.Builder, 1)}
	list := f.reserve()
	f.page(595, 842, fmt.Sprintf("/Annots %d 0 R", list), text("F1", 12, 70, 800, "Buttons"))
	contents := make([]string, extra)
	for i := range contents {
		contents[i] = fmt.Sprintf("%d 0 R", f.stream("", fmt.Sprintf("%% %d\n", i)))
	}
	if extra > 0 {
		page := f.objects[f.kids[0]-1]
		first := regexp.MustCompile(`/Contents (\d+ 0 R)`)
		f.set(f.kids[0], "%s", first.ReplaceAllString(page, "/Contents [$1 "+strings.Join(contents, " ")+"]"))
	}

	row := 0
	field := func(entries string) int {
		x, y := 60+float64(row%2)*240, 760-float64(row/2)*30
		row++
		return f.widget(0, [4]float64{x, y, x + 200, y + 20}, "/F 4/DA(/F1 12 Tf 0 g)/MK<</BC[0 0 0]>>"+entries)
	}
	field("/FT/Tx/T(name)/V(typed)/DV(Default name)")
	field("/FT/Tx/T(plain)/V(written)")
	agree := field("/FT/Btn/T(agree)/V/Off/DV/Yes" + f.look(Look{Rect: [4]float64{0, 0, 20, 20}, Color: [3]byte{255, 0, 0}}, "Off", "Yes"))
	way := f.reserve()
	a := field(fmt.Sprintf("/Parent %d 0 R", way) + f.look(Look{Rect: [4]float64{0, 0, 20, 20}, Color: [3]byte{255, 0, 0}}, "Off", "a"))
	b := field(fmt.Sprintf("/Parent %d 0 R", way) + f.look(Look{Rect: [4]float64{0, 0, 20, 20}, Color: [3]byte{255, 0, 0}}, "b", "b"))
	f.set(way, "<</FT/Btn/Ff 32768/T(way)/V/b/DV/a/Kids[%d 0 R %d 0 R]>>", a, b)
	fmt.Fprintf(&f.fields, "%d 0 R ", way)
	field("/FT/Ch/Ff 131072/T(color)/Opt[(Red)(Green)]/V(Green)/DV(Red)")
	field("/FT/Ch/Ff 2097152/T(sizes)/Opt[(S)(M)(L)]/V(L)/DV[(S)(M)]")
	field("/FT/Tx/Ff 1/T(fixed)/V(stays)/DV(other)")
	field("/FT/Tx/T(kept)/V(keep)/DV(kept default)")
	field("/FT/Tx/T(first)/V(1)/DV(10)")
	field("/FT/Tx/T(second)/V(2)/DV(20)")
	total := field(`/FT/Tx/Ff 1/T(total)/V(3)/AA<</C<</S/JavaScript/JS(AFSimple_Calculate\("SUM", new Array \("first", "second"\)\);)>>>>`)
	group := f.reserve()
	x := field(fmt.Sprintf("/Parent %d 0 R/T(x)/V(in x)", group))
	y := field(fmt.Sprintf("/Parent %d 0 R/T(y)/V(in y)/DV(why)", group))
	f.set(group, "<</FT/Tx/T(group)/Kids[%d 0 R %d 0 R]>>", x, y)
	fmt.Fprintf(&f.fields, "%d 0 R ", group)

	// An action that stands on its own, as most programs write it.
	own := func(key, action string) string {
		return fmt.Sprintf("/AA<</%s %d 0 R>>", key, f.add("<<%s>>", action))
	}
	actions := []string{
		own("D", "/S/Named/N/SaveAs"),
		own("U", "/S/Named/N/Print"),
		"/A<</S/Named/N/Print>>",
		own("D", "/S/ResetForm"),
		fmt.Sprintf("/A<</S/ResetForm/Fields[(name) %d 0 R (group)]>>", agree),
		"/A<</S/ResetForm/Flags 1/Fields[(kept) (group.y)]>>",
		`/A<</S/JavaScript/JS(app.alert\(1\))>>`,
		"/A<</S/URI/URI(https://example.com)>>",
		"/A<</S/SubmitForm/F<</FS/URL/F(https://example.com)>>>>",
		"/A<</S/Launch/F(program)>>",
		"/A<</S/Hide/T(name)>>",
		"/A<</S/Named/N/NextPage>>",
		"/Ff 65537/A<</S/Named/N/Print>>",
		`/A<</S/JavaScript/JS(1)>>/AA<</U<</S/Named/N/Print>>>>`,
		"",
	}
	for i, l := range ButtonLooks() {
		flags := "/Ff 65536"
		if strings.HasPrefix(actions[i], "/Ff ") {
			flags = ""
		}
		f.widget(0, l.Rect, fmt.Sprintf("/F 4/FT/Btn%s/T(%s)%s", flags, l.Name, actions[i])+f.look(l))
	}
	perms := ""
	if signature != unsigned {
		reference, lock := "", "/Lock<</Action/Include/Fields[(kept)]>>"
		if signature == certified {
			reference, lock = "/Reference[<</Type/SigRef/TransformMethod/DocMDP/TransformParams<</Type/TransformParams/P 1/V/1.2>>>>]", ""
		}
		value := f.add("<</Type/Sig/Filter/Adobe.PPKLite/SubFilter/adbe.pkcs7.detached/ByteRange%s/Contents<3080>%s>>", Unfitted, reference)
		f.widget(0, [4]float64{}, fmt.Sprintf("/FT/Sig/T(signature)/V %d 0 R%s", value, lock))
		if signature == certified {
			perms = fmt.Sprintf("/Perms<</DocMDP %d 0 R>>", value)
		}
	}
	f.set(list, "[%s]", f.annots[0].String())
	data := f.finish(fmt.Sprintf("/AcroForm<</Fields[%s]/CO[%d 0 R]/DR<</Font<</F1 %d 0 R>>>>/NeedAppearances true>>%s",
		f.fields.String(), total, f.regular, perms))
	if signature != unsigned {
		data = Fitted(data)
	}
	return data
}

// UnusableDefaults has fields whose defaults they can't be given, each with a value of its own, and a button that
// resets them all. "one stays" and "may be empty" are radio buttons with the second one chosen.
func UnusableDefaults() []byte {
	f := &formDocument{document: newDocument(), annots: make([]strings.Builder, 1)}
	list := f.reserve()
	f.page(595, 842, fmt.Sprintf("/Annots %d 0 R", list), "")
	row := 0
	field := func(entries string) int {
		y := 760 - float64(row)*30
		row++
		return f.widget(0, [4]float64{60, y, 260, y + 20}, "/F 4/DA(/F1 12 Tf 0 g)"+entries)
	}
	button := func(entries, shown, on string) string {
		return entries + f.look(Look{Rect: [4]float64{0, 0, 20, 20}, Color: [3]byte{255, 0, 0}}, shown, on)
	}
	field("/FT/Ch/Ff 131072/T(no such option)/Opt[(Red)(Green)]/V(Green)/DV(Blue)")
	field("/FT/Ch/Ff 2097152/T(not in the list)/Opt[(S)(M)]/V(M)/DV[(S)(XL)]")
	field("/FT/Tx/T(too long for it)/MaxLen 5/V(short)/DV(much too long)")
	field("/FT/Tx/T(too long to hold)/V(typed)/DV(" + strings.Repeat("x", 100_000) + ")")
	field(button("/FT/Btn/T(no such state)/V/Yes/DV/Maybe", "Yes", "Yes"))
	for _, group := range []struct {
		name  string
		flags int
	}{{"one stays", 32768 | 16384}, {"may be empty", 32768}} {
		parent := f.reserve()
		a := field(button(fmt.Sprintf("/Parent %d 0 R", parent), "Off", "a"))
		b := field(button(fmt.Sprintf("/Parent %d 0 R", parent), "b", "b"))
		f.set(parent, "<</FT/Btn/Ff %d/T(%s)/V/b/DV/c/Kids[%d 0 R %d 0 R]>>", group.flags, group.name, a, b)
		fmt.Fprintf(&f.fields, "%d 0 R ", parent)
	}
	f.widget(0, [4]float64{60, 100, 200, 128}, "/F 4/FT/Btn/Ff 65536/T(reset)/A<</S/ResetForm>>")
	f.set(list, "[%s]", f.annots[0].String())
	return f.finish(fmt.Sprintf("/AcroForm<</Fields[%s]/DR<</Font<</F1 %d 0 R>>>>/NeedAppearances true>>", f.fields.String(), f.regular))
}
