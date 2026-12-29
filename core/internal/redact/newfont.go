package redact

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// A font that was made for a file tells more than its letters. Programs number the glyphs as they come up in the text,
// so the order alone can spell a word that is gone. A renumbered font has only the glyphs that are still shown, in an
// order that follows from what they are.

// shown is a code of a font as it is used.
type shown struct {
	code    string
	glyph   int // in the program
	meaning String
	name    string
	width   float64 // in thousandths of the size, or in the units of a font made of drawings
	known   bool    // whether the width is
	down    [3]float64
	proc    *Stream
	look    [sha256.Size]byte
	sum     []byte // tells apart what looks the same
	spaced  bool   // the space between words is added to it
}

func compareShown(a, b *shown) int {
	return cmp.Or(bytes.Compare(a.meaning, b.meaning), cmp.Compare(a.name, b.name), cmp.Compare(a.width, b.width),
		slices.Compare(a.down[:], b.down[:]), bytes.Compare(a.look[:], b.look[:]), bytes.Compare(a.sum, b.sum),
		cmp.Compare(one(a.spaced), one(b.spaced)))
}

// renumbered is a font that takes the place of another one, and the new codes. Without codes they stay.
type renumbered struct {
	dict  Dict
	codes map[string]string
	// guessed says that programs could take different glyphs for a code.
	guessed bool
}

// stuck says why a font can't be changed.
type stuck struct{ reason string }

func (s stuck) Error() string { return s.reason }

// renumber never fails for damage that only this font has: it returns a stuck.
func (r *run) renumber(f *font, used map[string]bool, number int, procs map[string]*Stream) (made *renumbered, err error) {
	defer r.endsIn(&err)
	made = &renumbered{dict: Dict{}}
	if f.opaque || f.type3 == nil && f.program != nil && f.program.broken {
		return nil, stuck{"a font that can't be read"}
	}
	f.readMeaning(r)
	if f.broken {
		return nil, stuck{"a font with a damaged table of characters"}
	}
	list := make([]*shown, 0, len(used))
	for _, code := range slices.Sorted(maps.Keys(used)) {
		if used[code] && f.encoding != nil {
			// The new codes have two bytes, and the space between words is only added to one of a single byte.
			return nil, stuck{"a font of longer codes with space between its words"}
		}
		s, err := r.lookUp(f, code, procs, made)
		if err != nil {
			return nil, err
		}
		s.spaced = used[code]
		list = append(list, s)
	}
	switch {
	case f.encoding != nil:
		err = r.renumberPairs(f, list, number, made)
	default:
		err = r.renumberSingle(f, list, number, made)
	}
	if err != nil {
		return nil, err
	}
	return made, r.checkRenumbered(f, list, made)
}

// lookUp returns all that a font says about a code.
func (r *run) lookUp(f *font, code string, procs map[string]*Stream, made *renumbered) (s *shown, err error) {
	defer r.endsIn(&err)
	s = &shown{code: code, meaning: f.meaning[codeNumber(code)]}
	index := codeNumber(code)
	if f.encoding != nil {
		_, index = f.encoding.next(r, []byte(code))
		if f.down != nil {
			s.down = f.down(index)
		}
	} else if s.name = f.glyphNames[index]; s.name == "" && f.program != nil {
		s.name = f.program.nameOf(index)
	}
	width, known := f.width(index)
	s.width, s.known = width*1000, known
	if f.type3 != nil {
		s.width = f.type3.rawWidth(index)
		s.proc = procs[code]
	}
	if s.meaning == nil && f.encoding == nil {
		s.meaning = meaningOf(s.name)
		if s.meaning == nil && f.program != nil && f.program.trueType != nil {
			s.meaning = meaningOf(standard().mac[index])
		}
		if s.meaning == nil && r.spelled(f, index, s.name) {
			s.meaning = meaningOfCharacter(rune(index))
		}
	}
	switch outside := f.program == nil && f.type3 == nil; {
	case outside && f.encoding == nil && s.name == "":
		s.name = missingName
	case outside && f.encoding == nil && s.name != missingName && !neutral(s.name) && standard().dingbats.widths[s.name] == 0:
		return nil, stuck{"a font that isn't in the file, with an unknown name of a character"}
	case !outside && !neutral(s.name):
		s.name = "" // a font that isn't in the file is only known by such names
	}
	h := sha256.New()
	to := func(numbers ...float64) {
		r.spend(1)
		for _, n := range numbers {
			h.Write(binary.BigEndian.AppendUint64(nil, math.Float64bits(n)))
		}
	}
	switch {
	case s.proc != nil:
		r.hashed(h, s.proc.Data)
	case f.type3 != nil:
	case f.program != nil:
		var certain bool
		if s.glyph, certain = f.glyphOf(r, index); !certain {
			made.guessed = true
		}
		if err := f.program.shape(r, s.glyph, to); err != nil {
			return nil, stuck{"a font with a damaged glyph"}
		}
		s.sum = f.program.sum(r, s.glyph)
	default:
		// Another font is shown in its place.
		h.Write([]byte(string(untagged(r.name(f.dict["BaseFont"]))) + " " + s.name))
		if f.encoding != nil {
			to(float64(index))
		}
	}
	h.Sum(s.look[:0])
	return s, nil
}

func (p *program) sum(r *run, index int) []byte {
	switch {
	case p.trueType != nil:
		return p.trueType.sum(r, index, 0)
	case p.cff != nil:
		return p.cff.sum(r, index)
	}
	return p.type1.sum(r, index)
}

func (p *program) nameOf(code int) string {
	index, ok := p.builtIn[code]
	if !ok {
		return ""
	}
	if p.names == nil {
		p.names = map[int]string{}
		for _, name := range slices.Sorted(maps.Keys(p.byName)) {
			p.names[p.byName[name]] = name
		}
	}
	return p.names[index]
}

// meaningOf reads a name as the Adobe Glyph List says: what follows a dot tells variants apart, and _ joins the parts of
// a ligature.
func meaningOf(name string) (out String) {
	name, _, _ = strings.Cut(name, ".")
	for part := range strings.SplitSeq(name, "_") {
		character := unicodeOf(part)
		if character == 0 {
			return nil
		}
		out = append(out, meaningOfCharacter(rune(character))...)
	}
	return out
}

func meaningOfCharacter(character rune) (out String) {
	for _, unit := range utf16.Encode([]rune{character}) {
		out = binary.BigEndian.AppendUint16(out, unit)
	}
	return out
}

// spelled says whether the code of a character is that of ASCII. The bitmap fonts that pdfTeX writes name each drawing
// after its code, which is its place in an encoding of TeX. Ghostscript has the same names, but counts the drawings as
// they come up in the text, so its numbers would tell about removed ones.
func (r *run) spelled(f *font, code int, name string) bool {
	if f.type3 == nil || code < ' ' || code >= 0x7f || name != "a"+strconv.Itoa(code) {
		return false
	}
	procSet, _ := get[Array](r, r.dict(f.dict["Resources"])["ProcSet"])
	m := f.type3.matrix
	return m[0] == m[3] && m[0] > 0 && m[0] < 1 && len(procSet) == 2 && r.name(procSet[0]) == "PDF" && r.name(procSet[1]) == "ImageB"
}

// distinct puts the codes in order, and gives those that are the same in every way one place.
func distinct(list []*shown) (order []*shown, places map[string]int) {
	sorted := slices.SortedFunc(slices.Values(list), compareShown)
	places = map[string]int{}
	for _, s := range sorted {
		if last := len(order) - 1; last < 0 || compareShown(order[last], s) != 0 {
			order = append(order, s)
		}
		places[s.code] = len(order) - 1
	}
	return order, places
}

func (r *run) renumberPairs(f *font, list []*shown, number int, made *renumbered) error {
	inner := r.dict(f.descendant)
	system, _ := get[Dict](r, inner["CIDSystemInfo"])
	ordering, _ := get[String](r, system["Ordering"])
	order, places := distinct(list)
	made.codes = map[string]string{}
	numbers := make([]int, len(order))
	for i := range order {
		numbers[i] = i + 1
	}
	encoding := Name("Identity-H")
	if f.vertical {
		encoding = "Identity-V"
	}
	program := f.program
	collected := slices.Contains([]string{"Japan1", "GB1", "CNS1", "Korea1", "KR"}, string(ordering))
	fixed := program == nil || collected && f.meaning == nil
	if fixed {
		// The codes are those of a list that everybody has, and only that says what they mean.
		if !f.encoding.identity {
			return stuck{"a font with codes of its own that isn't in the file"}
		}
		order = slices.SortedFunc(slices.Values(list), func(a, b *shown) int { return cmp.Compare(a.code, b.code) })
		numbers = numbers[:0]
		for _, s := range order {
			numbers = append(numbers, codeNumber(s.code))
		}
		made.codes = nil
	} else {
		system = Dict{"Registry": String("Adobe"), "Ordering": String("Identity"), "Supplement": 0.0}
		for code, place := range places {
			made.codes[code] = string(binary.BigEndian.AppendUint16(nil, uint16(place+1)))
		}
	}
	if len(order) >= 0xffff {
		return stuck{"a font with too many codes"}
	}

	d := Dict{"Type": Name("Font"), "Subtype": r.name(inner["Subtype"]), "CIDSystemInfo": system}
	usual := float64(usualWidth)
	if program == nil {
		usual = r.number(inner["DW"], usual)
	}
	var widths, downs Array
	for i, s := range order {
		if s.width != usual {
			widths = append(widths, float64(numbers[i]), Array{s.width})
		}
		if f.down != nil {
			downs = append(downs, float64(numbers[i]), Array{s.down[0], s.down[1], s.down[2]})
		}
	}
	d["DW"] = usual
	if widths != nil {
		d["W"] = joinedRuns(widths)
	}
	if downs != nil {
		d["W2"] = joinedRuns(downs)
	}
	name := r.name(f.dict["BaseFont"])
	meanings := map[string]String{}
	for i, s := range order {
		if s.meaning != nil {
			meanings[string(binary.BigEndian.AppendUint16(nil, uint16(numbers[i])))] = s.meaning
		}
	}
	made.dict = Dict{"Type": Name("Font"), "Subtype": Name("Type0"), "Encoding": encoding, "DescendantFonts": Array{d}}
	if len(meanings) > 0 {
		made.dict["ToUnicode"] = r.add(packed(Dict{}, meaningTable(meanings)))
	}
	if program == nil {
		d["BaseFont"], made.dict["BaseFont"] = untagged(r.name(inner["BaseFont"])), untagged(name)
		if r.get(inner["CIDToGIDMap"]) == Name("Identity") {
			d["CIDToGIDMap"] = Name("Identity")
		}
		d["FontDescriptor"] = r.descriptor(inner["FontDescriptor"], "", nil)
		return nil
	}
	name = tagged(name, number)
	d["BaseFont"], made.dict["BaseFont"] = name, name
	w := written{name: string(name), numbers: numbers}
	for _, s := range order {
		w.glyphs = append(w.glyphs, s.glyph)
	}
	w.box = r.around(program, order)
	descriptor := r.descriptor(inner["FontDescriptor"], name, &w.box)
	switch {
	case program.trueType != nil:
		data := program.trueType.with(r, w.glyphs, nil)
		descriptor["FontFile2"] = r.add(packed(Dict{"Length1": float64(len(data))}, data))
		d["Subtype"], d["CIDToGIDMap"] = Name("CIDFontType2"), Name("Identity")
		if fixed {
			table := make([]byte, 2*(numbers[len(numbers)-1]+1))
			for i, number := range numbers {
				binary.BigEndian.PutUint16(table[2*number:], uint16(i+1))
			}
			d["CIDToGIDMap"] = r.add(packed(Dict{}, table))
		}
	case program.cff != nil:
		descriptor["FontFile3"] = r.add(packed(Dict{"Subtype": Name("CIDFontType0C")}, program.cff.with(r, w)))
		d["Subtype"] = Name("CIDFontType0")
	default:
		return stuck{"a composite font of the wrong kind"}
	}
	d["FontDescriptor"] = descriptor
	return nil
}

// joinedRuns puts the values of numbers that follow each other into one list.
func joinedRuns(list Array) (joined Array) {
	next := -1.0
	for i := 0; i < len(list); i += 2 {
		first := list[i].(float64)
		if first == next {
			last := len(joined) - 1
			joined[last] = append(joined[last].(Array), list[i+1].(Array)...)
		} else {
			joined = append(joined, first, slices.Clone(list[i+1].(Array)))
		}
		next = first + 1
	}
	return joined
}

// Some programs work the heights of a font out from the letters that they put in, so those of the file would tell about
// removed ones.
const (
	lineAbove, lineBelow = 750, -250
	usualWidth           = 1000
)

// around returns the box of all glyphs. It has the height of a line at least, which is what programs mark when somebody
// selects text.
func (r *run) around(p *program, list []*shown) [4]int {
	all := rect{0, lineBelow / 1000.0, 0, lineAbove / 1000.0}
	for _, s := range list {
		if box, err := p.box(r, s.glyph); err == nil && !box.empty() {
			all = all.union(box)
		}
	}
	return boxOf(all.times(1000))
}

var tag = regexp.MustCompile(`^[A-Z]{6}\+`)

// tagged gives a font a new mark of being incomplete. Some programs make it from the glyphs that they put in.
func tagged(name Name, number int) Name {
	letters := make([]byte, 6)
	for i := range slices.Backward(letters) {
		letters[i] = byte('A' + number%26)
		number /= 26
	}
	return Name(string(letters)+"+") + untagged(name)
}

func untagged(name Name) Name { return Name(tag.ReplaceAllString(string(name), "")) }

// descriptor returns a new one with what is true of the whole font. For one in the file box is that of its glyphs, and
// everything that can depend on the removed ones has a fixed value.
func (r *run) descriptor(value any, name Name, box *[4]int) Dict {
	old := r.dict(value)
	if old == nil {
		return nil
	}
	d := Dict{"Type": Name("FontDescriptor"), "FontName": name}
	keys := []Name{"ItalicAngle", "FontWeight"}
	if box == nil {
		keys = append(keys, "Flags", "Ascent", "Descent", "Leading", "CapHeight", "XHeight", "StemV", "StemH")
	}
	for _, key := range keys {
		if n, ok := get[float64](r, old[key]); ok {
			d[key] = n
		}
	}
	if box == nil {
		d["FontName"] = untagged(r.name(old["FontName"]))
		if sides, ok := r.numbers(old["FontBBox"], 4); ok {
			d["FontBBox"] = Array{sides[0], sides[1], sides[2], sides[3]}
		}
		return d
	}
	const symbolic, italic = 4, 64
	d["Flags"] = float64(symbolic | int(r.number(old["Flags"], 0))&italic)
	d["Ascent"], d["Descent"], d["CapHeight"], d["StemV"] = float64(lineAbove), float64(lineBelow), 700.0, 80.0
	d["FontBBox"] = Array{float64(box[0]), float64(box[1]), float64(box[2]), float64(box[3])}
	return d
}

func meaningTable(meanings map[string]String) []byte {
	codes := slices.Sorted(maps.Keys(meanings))
	lengths := map[int]bool{}
	for _, code := range codes {
		lengths[len(code)] = true
	}
	var b strings.Builder
	b.WriteString("/CIDInit /ProcSet findresource begin 12 dict begin begincmap\n" +
		"/CIDSystemInfo <</Registry (Adobe) /Ordering (UCS) /Supplement 0>> def\n" +
		"/CMapName /Adobe-Identity-UCS def /CMapType 2 def\n")
	fmt.Fprintf(&b, "%d begincodespacerange\n", len(lengths))
	for length := range 5 {
		if lengths[length] {
			fmt.Fprintf(&b, "<%s> <%s>\n", strings.Repeat("00", length), strings.Repeat("FF", length))
		}
	}
	b.WriteString("endcodespacerange\n")
	for part := range slices.Chunk(codes, 100) {
		fmt.Fprintf(&b, "%d beginbfchar\n", len(part))
		for _, code := range part {
			fmt.Fprintf(&b, "<%X> <%X>\n", code, []byte(meanings[code]))
		}
		b.WriteString("endbfchar\n")
	}
	b.WriteString("endcmap CMapName currentdict /CMap defineresource pop end end\n")
	return []byte(b.String())
}

const (
	space       = " "
	missingName = ".notdef"
)

func (r *run) renumberSingle(f *font, list []*shown, number int, made *renumbered) error {
	order, places := distinct(list)
	subtype := r.name(f.dict["Subtype"])
	embedded := f.program != nil || f.type3 != nil
	if embedded {
		// Two that are different can't both keep their name.
		count := map[string]int{}
		for _, s := range order {
			count[s.name]++
		}
		for _, s := range list {
			if count[s.name] > 1 {
				s.name = ""
			}
		}
		order, places = distinct(list)
	}
	codes := make([]byte, len(order))
	fixed := !embedded && r.usualCodes(f, list)
	if fixed {
		order = slices.SortedFunc(slices.Values(list), func(a, b *shown) int { return cmp.Compare(a.code, b.code) })
		codes = codes[:0]
		for _, s := range order {
			codes = append(codes, s.code[0])
		}
	} else {
		next := 1
		for i, s := range order {
			if s.spaced {
				// Only this code makes the gap between words.
				codes[i] = ' '
				continue
			}
			if next == ' ' {
				next++
			}
			if next > 0xff {
				return stuck{"a font with too many codes"}
			}
			codes[i] = byte(next)
			next++
		}
		made.codes = map[string]string{}
		for code, place := range places {
			made.codes[code] = string(codes[place : place+1])
		}
	}

	d := Dict{"Type": Name("Font"), "Subtype": subtype}
	made.dict = d
	known := 0
	for _, s := range order {
		known += int(one(s.known))
	}
	if known > 0 && known < len(order) {
		return stuck{"a font that lacks a width"}
	}
	first, last := slices.Min(codes), slices.Max(codes)
	if _, listed := get[Array](r, f.dict["Widths"]); listed || known > 0 && standardFace(r.name(f.dict["BaseFont"])) == nil {
		widths := make(Array, int(last-first)+1)
		for i := range widths {
			widths[i] = 0.0
		}
		for i, s := range order {
			widths[codes[i]-first] = s.width
		}
		d["FirstChar"], d["LastChar"], d["Widths"] = float64(first), float64(last), widths
	}
	meanings := map[string]String{}
	for i, s := range order {
		if s.meaning != nil && (embedded || f.meaning != nil) {
			meanings[string(codes[i:i+1])] = s.meaning
		}
	}
	if len(meanings) > 0 {
		d["ToUnicode"] = r.add(packed(Dict{}, meaningTable(meanings)))
	}
	names := make([]string, len(order))
	for i, s := range order {
		if names[i] = s.name; embedded && (s.name == "" || slices.Contains(names[:i], s.name) || s.name == missingName) {
			names[i] = neutralName(i + 1)
		}
	}
	base := untagged(r.name(f.dict["BaseFont"]))
	if embedded && (base != "" || f.program != nil) {
		base = tagged(base, number)
	}
	if base != "" {
		d["BaseFont"] = base
	}
	if !fixed && (f.program == nil || f.program.trueType == nil) {
		d["Encoding"] = Dict{"Type": Name("Encoding"), "Differences": differencesOf(codes, names)}
	}
	switch {
	case f.type3 != nil:
		return f.type3.renumbered(r, d, f.dict, order, names)
	case f.program == nil:
		if base := baseEncoding(r, f); fixed && base != "" {
			d["Encoding"] = base
		}
		if descriptor := r.descriptor(f.dict["FontDescriptor"], "", nil); descriptor != nil {
			d["FontDescriptor"] = descriptor
		}
		return nil
	}
	w := written{name: string(base), codes: codes, names: names, box: r.around(f.program, order)}
	for _, s := range order {
		w.glyphs = append(w.glyphs, s.glyph)
	}
	descriptor := r.descriptor(f.dict["FontDescriptor"], base, &w.box)
	d["FontDescriptor"] = descriptor
	switch {
	case f.program.trueType != nil:
		data := f.program.trueType.with(r, w.glyphs, codes)
		descriptor["FontFile2"] = r.add(packed(Dict{"Length1": float64(len(data))}, data))
		d["Subtype"] = Name("TrueType")
	case f.program.cff != nil:
		if f.program.byCID != nil {
			return stuck{"a simple font with numbered glyphs"}
		}
		descriptor["FontFile3"] = r.add(packed(Dict{"Subtype": Name("Type1C")}, f.program.cff.with(r, w)))
		d["Subtype"] = Name("Type1")
	default:
		data, lengths := f.program.type1.with(r, w)
		descriptor["FontFile"] = r.add(packed(Dict{
			"Length1": float64(lengths[0]), "Length2": float64(lengths[1]), "Length3": float64(lengths[2]),
		}, data))
		d["Subtype"] = Name("Type1")
	}
	return nil
}

func differencesOf(codes []byte, names []string) (list Array) {
	places := map[byte]string{}
	for i, code := range codes {
		places[code] = names[i]
	}
	next := -1
	for _, code := range slices.Sorted(maps.Keys(places)) {
		if int(code) != next {
			list = append(list, float64(code))
		}
		list = append(list, Name(places[code]))
		next = int(code) + 1
	}
	return list
}

func baseEncoding(r *run, f *font) Name {
	switch encoding := r.get(f.dict["Encoding"]).(type) {
	case Name:
		return encoding
	case Dict:
		return r.name(encoding["BaseEncoding"])
	}
	return ""
}

// usualCodes says whether all codes mean what they mean in every font, so that they say nothing themselves.
func (r *run) usualCodes(f *font, list []*shown) bool {
	bare := &font{dict: maps.Clone(f.dict)}
	delete(bare.dict, "Encoding")
	if base := baseEncoding(r, f); base != "" {
		bare.dict["Encoding"] = base
	}
	names, _ := bare.names(r)
	return !slices.ContainsFunc(list, func(s *shown) bool { return names[s.code[0]] != f.glyphNames[s.code[0]] })
}

// checkRenumbered reads the new font and compares every glyph with the old one.
func (r *run) checkRenumbered(old *font, list []*shown, made *renumbered) error {
	reader := newScope(r, nil)
	f := reader.load(made.dict)
	if f.opaque || (f.program == nil) != (old.program == nil) || f.program != nil && f.program.broken {
		return stuck{"a font that can't be written anew"}
	}
	f.readMeaning(r)
	for _, s := range list {
		code := s.code
		if made.codes != nil {
			code = made.codes[code]
		}
		same, err := r.lookUp(f, code, map[string]*Stream{code: s.proc}, &renumbered{})
		if err != nil {
			return err
		}
		if same.look != s.look && old.program != nil || same.width != s.width || same.down != s.down ||
			s.meaning != nil && old.meaning != nil && !bytes.Equal(same.meaning, s.meaning) {
			return stuck{"a font that comes out different"}
		}
	}
	return nil
}
