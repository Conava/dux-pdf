package pdftest

import (
	"fmt"
	"strings"
)

// SecretAmount is the value of the field "amount" of SecretForm, and SecretTotal what is worked out from it.
const (
	SecretAmount = "73519.25"
	SecretTotal  = "73529.25"
)

// SecretFields is a place on the first page of SecretForm with a part of every field, in user space.
var SecretFields = [4]float64{40, 400, 560, 800}

// SecretForm has SecretWord and SecretAmount as values of fields, in every way a form can hold them. Each field has a
// place on the first page, in SecretFields, and all but the amounts have another on the second. That page also has
// "other", which is 10, the calculated "total" of both amounts, "double", which only takes the first, and "again", which
// only takes the other. "group.first" and "group.second" have their value from the group. Page 3 has "name", "again" and
// "group.first" once more. "press" is a blue button without a value.
func SecretForm() []byte { return OddSecretForm("name", 0) }

// OddSecretForm has another name for the field "name", and this many more options in "several".
func OddSecretForm(name string, more int) []byte {
	d := newDocument()
	lists := []int{d.reserve(), d.reserve(), d.reserve()}
	for i, list := range lists {
		d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", list), text("F2", 20, 60, 100, fmt.Sprintf("Page %d", i+1)))
	}
	look := func(value string) int {
		return d.stream("/Type/XObject/Subtype/Form/BBox[0 0 200 20]/Resources<</Font<</F1 "+fmt.Sprint(d.regular)+" 0 R>>>>", text("F1", 12, 2, 5, value))
	}
	shown, blank := look(SecretWord), d.stream("/Type/XObject/Subtype/Form/BBox[0 0 20 20]/Resources<<>>", "0 0 1 rg 0 0 20 20 re f")
	word := secretText(SecretWord)
	script := func(code string) string {
		return "<</S/JavaScript/JS(" + strings.NewReplacer("(", `\(`, ")", `\)`).Replace(code) + ")>>"
	}

	var on [3]strings.Builder
	var fields, order strings.Builder
	place := func(page, line int, entries string) int {
		y := 780 - line*30
		number := d.add("<</Type/Annot/Subtype/Widget/F 4/Rect[60 %d 260 %d]%s>>", y, y+20, entries)
		fmt.Fprintf(&on[page], "%d 0 R ", number)
		return number
	}
	field := func(line int, entries, kids string, pages ...int) int {
		number := d.reserve()
		var list strings.Builder
		for _, page := range pages {
			fmt.Fprintf(&list, "%d 0 R ", place(page, line, fmt.Sprintf("/Parent %d 0 R%s", number, kids)))
		}
		d.set(number, "<<%s/Kids[%s]>>", entries, list.String())
		fmt.Fprintf(&fields, "%d 0 R ", number)
		return number
	}
	showing := fmt.Sprintf("/AP<</N %d 0 R>>", shown)
	field(1, fmt.Sprintf("/FT/Tx/T(%s)/TU(Your name)/DA(/F1 12 Tf 0 g)/V %s/DV(%s)/RV(<p>%[3]s</p>)/AA<</V%s/K%[4]s>>",
		name, word, SecretWord, script(`if (event.value == "`+SecretWord+`") app.beep();`)), showing+"/Contents(Not a value)", 0, 1, 2)
	long := d.stream("", SecretWord+" in a long value")
	field(2, fmt.Sprintf("/FT/Tx/T(story)/DA(/F1 12 Tf 0 g)/V %d 0 R", long), showing, 0, 1)
	options := d.add("[[(a)(Another)][(x)%s][(b)(Third)]]", word)
	field(3, fmt.Sprintf("/FT/Ch/Ff 131072/T(choice)/DA(/F1 12 Tf 0 g)/Opt %d 0 R/V(x)/DV(x)/I[1]", options), showing, 0, 1)
	field(4, fmt.Sprintf("/FT/Ch/Ff 2097152/T(several)/DA(/F1 12 Tf 0 g)/Opt[(One)(%s)(Two)%s]/V[(One)(%[1]s)]/I[0 1]/TI 0", SecretWord, strings.Repeat("(More)", more)), showing, 0, 1)
	way := d.reserve()
	states := func(name string, state string) string {
		return fmt.Sprintf("/Parent %d 0 R/AS/%s/AP<</N<</%s %d 0 R/Off %d 0 R>>>>", way, state, name, blank, blank)
	}
	first, second := place(0, 5, states("0", "Off")), place(1, 5, states("1", "1"))
	d.set(way, "<</FT/Btn/Ff 49152/T(way)/V/1/DV/1/Opt[(By car)(%s)]/Kids[%d 0 R %d 0 R]>>", SecretWord, first, second)
	fmt.Fprintf(&fields, "%d 0 R ", way)
	signed := d.add("<</Filter/Adobe.PPKLite/Name(%s)>>", SecretWord)
	field(6, fmt.Sprintf("/FT/Sig/T(signed)/V %d 0 R", signed), showing, 0, 1)

	const format = `AFNumber_Format(2, 2, 0, 0, "", true);`
	number := "/FT/Tx/DA(/F1 12 Tf 0 g)"
	amount := look(SecretAmount)
	single := func(page, line int, entries string) int {
		n := place(page, line, number+entries)
		fmt.Fprintf(&fields, "%d 0 R ", n)
		return n
	}
	single(0, 7, fmt.Sprintf("/T(amount)/V(%s)/DV(%[1]s)/AP<</N %d 0 R>>/AA<</F%s>>", SecretAmount, amount, script(format)))
	single(1, 7, "/T(other)/V(10)/AA<</F"+script(format)+">>")
	for i, calculated := range [][3]string{{"total", SecretTotal, `"amount", "other"`}, {"double", SecretAmount[:2] + "000", `"amount"`}} {
		n := single(1, 8+i, fmt.Sprintf("/Ff 1/T(%s)/V(%s)/AP<</N %d 0 R>>/AA<</C%s/F%s>>", calculated[0], calculated[1], look(calculated[1]),
			script(`AFSimple_Calculate("SUM", new Array (`+calculated[2]+`));`), script(format)))
		fmt.Fprintf(&order, "%d 0 R ", n)
	}

	sum := script(`AFSimple_Calculate("SUM", new Array ("other"));`)
	fmt.Fprintf(&order, "%d 0 R ", field(11, number+"/Ff 1/T(again)/V(10)/AA<</C"+sum+">>", "", 1, 2))

	field(12, "/FT/Btn/Ff 65536/T(press)", fmt.Sprintf("/AP<</N %d 0 R>>", blank), 0, 1)

	group := d.reserve()
	one := d.reserve()
	parts := []int{place(0, 10, fmt.Sprintf("/Parent %d 0 R%s", one, showing)), place(2, 10, fmt.Sprintf("/Parent %d 0 R%s", one, showing))}
	d.set(one, "<</Parent %d 0 R/T(first)/Kids[%d 0 R %d 0 R]>>", group, parts[0], parts[1])
	two := place(1, 10, fmt.Sprintf("/Parent %d 0 R/T(second)", group))
	d.set(group, "<</T(group)/FT/Tx/DA(/F1 12 Tf 0 g)/V(Shared value)/Kids[%d 0 R %d 0 R]>>", one, two)
	fmt.Fprintf(&fields, "%d 0 R ", group)

	for i, list := range lists {
		d.set(list, "[%s]", on[i].String())
	}
	return d.finish(fmt.Sprintf("/AcroForm<</Fields[%s]/CO[%s]/DR<</Font<</F1 %d 0 R>>>>>>", fields.String(), order.String(), d.regular))
}
