package redact

import (
	"bytes"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// span is an entry of a list: where its data starts, and where it ends.
type span struct {
	data, to int
	name     string
}

func spans(r *run, all []byte, from int, start string, entry *regexp.Regexp) (list []span) {
	for {
		at := bytes.Index(all[from:], []byte(start))
		if at < 0 {
			return list
		}
		r.spend(20)
		from += at
		found := entry.FindSubmatch(all[from:min(len(all), from+200)])
		if found == nil {
			from += len(start)
			continue
		}
		length, err := strconv.Atoi(string(found[2]))
		s := span{data: from + len(found[0]), name: string(found[1])}
		if s.to = s.data + length; err != nil || length > len(all)-s.data {
			return list
		}
		list = append(list, s)
		from = s.to
	}
}

// step is a number or an operator of a program. A number is what it says, an operator what it is written as.
type step1 struct {
	number   int
	operator []byte
	hint     []byte // the hints that take the place of the ones before, as a program of their own
}

type unfolder1 struct {
	*run
	subrs [][]byte
	out   []step1
	ended bool
}

var (
	replaceHints = []byte{12, 16}
	pop          = []byte{12, 17}
)

// The first four programs are the same in every font: they draw flat curves and end programs with hints.
const sharedPrograms = 4

func isShared(subrs [][]byte) bool {
	steps := func(numbers ...int) (all []byte) {
		for _, n := range numbers {
			all = append(all, byte(n+139))
		}
		return all
	}
	return len(subrs) >= sharedPrograms &&
		bytes.Equal(subrs[0], append(steps(3, 0), 12, 16, 12, 17, 12, 17, 12, 33, 11)) &&
		bytes.Equal(subrs[1], append(steps(0, 1), 12, 16, 11)) &&
		bytes.Equal(subrs[2], append(steps(0, 2), 12, 16, 11)) &&
		bytes.Equal(subrs[3], []byte{11})
}

func (u *unfolder1) take() int {
	last := len(u.out) - 1
	if last < 0 || u.out[last].operator != nil || u.out[last].hint != nil {
		damaged()
	}
	n := u.out[last].number
	u.out = u.out[:last]
	return n
}

func (u *unfolder1) unfold(data []byte, shared bool, depth int) {
	if depth > 10 || len(u.out) > 100_000 {
		damaged()
	}
	for at := 0; at < len(data) && !u.ended; {
		u.spend(1)
		c := int(data[at])
		at++
		switch {
		case c == 255:
			u.out = append(u.out, step1{number: int(int32(u32(data, at)))})
			at += 4
			continue
		case c >= 251:
			u.out = append(u.out, step1{number: -(c-251)*256 - int(data[at]) - 108})
			at++
			continue
		case c >= 247:
			u.out = append(u.out, step1{number: (c-247)*256 + int(data[at]) + 108})
			at++
			continue
		case c >= 32:
			u.out = append(u.out, step1{number: c - 139})
			continue
		}
		operator := []byte{byte(c)}
		if c == 12 {
			operator = append(operator, data[at])
			at++
		}
		switch {
		case c == 11:
			return
		case c == 10:
			last := len(u.out) - 1
			if last >= 0 && bytes.Equal(u.out[last].operator, pop) {
				u.changeHints(shared, depth)
				continue
			}
			called := u.take()
			if shared && called >= 0 && called < sharedPrograms {
				u.out = append(u.out, step1{number: called}, step1{operator: operator})
				continue
			}
			if called < 0 || called >= len(u.subrs) || u.subrs[called] == nil {
				damaged()
			}
			u.unfold(u.subrs[called], shared, depth+1)
			continue
		case c == endChar || bytes.Equal(operator, []byte{12, 6}):
			u.ended = true
		}
		u.out = append(u.out, step1{operator: operator})
	}
}

// changeHints is for the way in which a glyph gets other hints on its way: the number of a program, how many numbers
// that is, the procedure 3, a call to that, and one to what it gives back.
func (u *unfolder1) changeHints(shared bool, depth int) {
	u.out = u.out[:len(u.out)-1]
	if last := len(u.out) - 1; !shared || last < 0 || !bytes.Equal(u.out[last].operator, replaceHints) {
		damaged()
	}
	u.out = u.out[:len(u.out)-1]
	kind, count := u.take(), u.take()
	called := u.take()
	if kind != 3 || count != 1 || called < 0 || called >= len(u.subrs) || u.subrs[called] == nil {
		damaged()
	}
	inner := &unfolder1{run: u.run, subrs: u.subrs}
	inner.unfold(u.subrs[called], shared, depth+1)
	if slices.ContainsFunc(inner.out, func(s step1) bool { return s.hint != nil }) {
		damaged()
	}
	u.out = append(u.out, step1{hint: append(packed1(inner.out, nil), 11)})
}

// packed1 writes the steps. numbers are those of the programs with hints.
func packed1(steps []step1, numbers map[string]int) (out []byte) {
	number := func(n int) {
		switch {
		case n >= -107 && n <= 107:
			out = append(out, byte(n+139))
		case n >= 108 && n <= 1131:
			out = append(out, byte((n-108)>>8+247), byte(n-108))
		case n >= -1131 && n <= -108:
			out = append(out, byte((-n-108)>>8+251), byte(-n-108))
		default:
			out = append(out, 255, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
		}
	}
	for _, s := range steps {
		switch {
		case s.hint != nil:
			number(numbers[string(s.hint)])
			number(1)
			number(3)
			out = append(out, 12, 16, 12, 17, 10)
		case s.operator != nil:
			out = append(out, s.operator...)
		default:
			number(s.number)
		}
	}
	return out
}

func (f *type1Font) steps(r *run, index int) []step1 {
	if index < 0 || index >= len(f.glyphs) {
		damaged()
	}
	u := &unfolder1{run: r, subrs: f.subrs}
	u.unfold(f.glyphs[index], isShared(f.subrs), 0)
	return u.out
}

func (f *type1Font) sum(r *run, index int) (sum []byte) {
	steps := f.steps(r, index)
	for _, s := range steps {
		sum = append(sum, s.hint...)
	}
	return append(sum, packed1(steps, nil)...)
}

// These entries of a font say how its glyphs are drawn at small sizes. They hold for the whole typeface.
var (
	listsOf   = []string{"BlueValues", "OtherBlues", "FamilyBlues", "FamilyOtherBlues", "StdHW", "StdVW", "StemSnapH", "StemSnapV"}
	numbersOf = []string{"BlueScale", "BlueShift", "BlueFuzz", "LanguageGroup", "ExpansionFactor", "ForceBold", "RndStemUp"}
	listed    = `\s*[\[{]([-+.\deE\s]*)[\]}]`
	settings  = map[string]*regexp.Regexp{"FontMatrix": regexp.MustCompile(`/FontMatrix` + listed)}
)

var unusualInName = regexp.MustCompile(`[^\w+,.-]`)

func init() {
	for _, key := range listsOf {
		settings[key] = regexp.MustCompile(`/` + key + listed)
	}
	for _, key := range slices.Concat(numbersOf, []string{"PaintType", "StrokeWidth"}) {
		settings[key] = regexp.MustCompile(`/` + key + `\s+([-+.\deE]+|true|false)\s`)
	}
}

// setting returns the numbers of an entry, or true or false.
func setting(text []byte, key string) (values []string) {
	found := settings[key].FindSubmatch(text)
	if found == nil {
		return nil
	}
	for _, value := range strings.Fields(string(found[1])) {
		if value != "true" && value != "false" {
			number, err := strconv.ParseFloat(value, 64)
			if err != nil || len(values) > 20 {
				damaged()
			}
			value = strconv.FormatFloat(number, 'f', -1, 64)
		}
		values = append(values, value)
	}
	return values
}

// with returns a font with the given glyphs, and how long its three parts are.
func (f *type1Font) with(r *run, w written) (data []byte, lengths [3]int) {
	const none = -1
	glyphs, names := append([]int{none}, w.glyphs...), append([]string{".notdef"}, w.names...)
	for i := 1; i < len(glyphs); i++ {
		o := &outliner{run: r, type1: true}
		if err := o.draw(f.glyphs[glyphs[i]], f.subrs, nil); err != nil {
			damaged()
		}
		if o.accents == nil {
			continue
		}
		for _, code := range o.accents[2:4] {
			index, ok := accentOf(f.names, int(code))
			if !ok {
				damaged()
			}
			name := standard().std[int(code)]
			if at := slices.Index(names, name); at < 0 {
				glyphs, names = append(glyphs, index), append(names, name)
			} else if glyphs[at] != index {
				damaged()
			}
		}
	}
	programs := make([][]step1, len(glyphs))
	hints := map[string]int{}
	programs[0] = []step1{{number: 0}, {number: 0}, {operator: []byte{13}}, {operator: []byte{endChar}}}
	for i := 1; i < len(glyphs); i++ {
		programs[i] = f.steps(r, glyphs[i])
		for _, s := range programs[i] {
			if s.hint != nil {
				hints[string(s.hint)] = 0
			}
		}
	}
	var subrs [][]byte
	if isShared(f.subrs) {
		subrs = slices.Clone(f.subrs[:sharedPrograms])
	}
	for _, hint := range slices.Sorted(maps.Keys(hints)) {
		hints[hint] = len(subrs)
		subrs = append(subrs, []byte(hint))
	}

	hide := func(program []byte) []byte { return encrypted1(append(make([]byte, 4), program...), 4330) }
	var private bytes.Buffer
	private.WriteString("dup /Private 20 dict dup begin\n/RD {string currentfile exch readstring pop} executeonly def\n" +
		"/ND {noaccess def} executeonly def\n/NP {noaccess put} executeonly def\n/MinFeature {16 16} ND\n/password 5839 def\n")
	for _, key := range listsOf {
		if values := setting(f.private, key); values != nil {
			fmt.Fprintf(&private, "/%s [%s] ND\n", key, strings.Join(values, " "))
		}
	}
	for _, key := range numbersOf {
		if values := setting(f.private, key); len(values) == 1 {
			fmt.Fprintf(&private, "/%s %s def\n", key, values[0])
		}
	}
	if len(subrs) > 0 {
		// Viewers have the procedures that these programs call themselves.
		fmt.Fprintf(&private, "/OtherSubrs [{} {} {} {}] ND\n/Subrs %d array\n", len(subrs))
		for i, program := range subrs {
			data := hide(program)
			fmt.Fprintf(&private, "dup %d %d RD %s NP\n", i, len(data), data)
		}
		private.WriteString("ND\n")
	}
	fmt.Fprintf(&private, "2 index /CharStrings %d dict dup begin\n", len(glyphs))
	for i, program := range programs {
		data := hide(packed1(program, hints))
		fmt.Fprintf(&private, "/%s %d RD %s ND\n", names[i], len(data), data)
	}
	private.WriteString("end\nend\nreadonly put\nnoaccess put\ndup /FontName get exch definefont pop\nmark currentfile closefile\n")

	w.name = unusualInName.ReplaceAllString(w.name, "")
	var clear bytes.Buffer
	fmt.Fprintf(&clear, "%%!PS-AdobeFont-1.0: %s\n11 dict begin\n/FontType 1 def\n", w.name)
	if matrix := setting(f.clear, "FontMatrix"); len(matrix) == 6 {
		fmt.Fprintf(&clear, "/FontMatrix [%s] readonly def\n", strings.Join(matrix, " "))
	} else {
		clear.WriteString("/FontMatrix [0.001 0 0 0.001 0 0] readonly def\n")
	}
	fmt.Fprintf(&clear, "/FontName /%s def\n/FontBBox {%d %d %d %d} readonly def\n", w.name, w.box[0], w.box[1], w.box[2], w.box[3])
	for _, key := range []string{"PaintType", "StrokeWidth"} {
		if values := setting(f.clear, key); len(values) == 1 {
			fmt.Fprintf(&clear, "/%s %s def\n", key, values[0])
		}
	}
	clear.WriteString("/Encoding 256 array\n0 1 255 {1 index exch /.notdef put} for\n")
	for i, code := range w.codes {
		fmt.Fprintf(&clear, "dup %d /%s put\n", code, w.names[i])
	}
	clear.WriteString("readonly def\ncurrentdict end\ncurrentfile eexec\n")
	secret := encrypted1(append(make([]byte, 4), private.Bytes()...), 55665)
	end := []byte(strings.Repeat(strings.Repeat("0", 64)+"\n", 8) + "cleartomark\n")
	return slices.Concat(clear.Bytes(), secret, end), [3]int{clear.Len(), len(secret), len(end)}
}

// encrypted1 is the way back from decrypted.
func encrypted1(data []byte, key uint16) []byte {
	out := make([]byte, len(data))
	for i, c := range data {
		out[i] = c ^ byte(key>>8)
		key = (uint16(out[i])+key)*52845 + 22719
	}
	return out
}
