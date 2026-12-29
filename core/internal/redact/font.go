package redact

import (
	"math"
	"strings"
)

type ink int

const (
	inkNone    ink = iota // nothing is drawn
	inkOther              // the font isn't in the file, so the viewer takes another one
	inkKnown              // box is what is drawn
	inkUnknown            // the font in the file can't be read
)

// glyph is one character code as it is shown. Its measures are in units of the size.
type glyph struct {
	code   string
	length int
	width  float64
	slack  float64 // how much wider it can be
	space  bool    // the word spacing is added
	ink    ink
	box    rect   // around all of inks
	inks   []rect // more than one where programs may take different glyphs
}

func (g glyph) body() rect {
	width := g.width
	if g.ink != inkKnown {
		width = min(max(width, -1.5), 1.5) // no letter is that wide
	}
	if g.ink == inkOther && math.Abs(width) < 0.2 {
		width = 0.9 // and none that narrow, so this is only about where the next one starts
	}
	return rect{min(width, 0), below, max(width, 0), above}
}

// reach is where anything of the glyph can be.
func (g glyph) reach() rect {
	box := g.body()
	switch g.ink {
	case inkKnown:
		box = box.union(g.box)
	case inkUnknown:
		box = rect{box.x0 - 0.5, box.y0 - 0.5, box.x1 + 0.5, box.y1 + 0.5}
	}
	box.x1 = max(box.x1, g.slack)
	return rect{box.x0 - 0.01, box.y0 - 0.01, box.x1 + 0.01, box.y1 + 0.01}
}

// stretches is true for a glyph that is as wide as a word.
func (g glyph) stretches() bool { return g.ink == inkKnown && g.box.x1-g.box.x0 > 3 }

type font struct {
	dict     Dict
	vertical bool
	// Codes of a font of several bytes. Without it each byte is a code.
	encoding *cmap
	opaque   bool // it isn't known where one code ends
	width    func(code int) (float64, bool)
	draw     func(r *run, code int) (ink, []rect)
	glyphs   map[string]glyph
	// What the codes mean, and how long that can be.
	meaning map[int]String
	read    bool
	broken  bool
	type3   *type3
	// What a new font is made from. glyphOf returns the place in the program, and whether all programs take that one.
	program    *program
	glyphNames [256]string
	glyphOf    func(r *run, code int) (index int, certain bool)
	descendant any
	down       func(cid int) [3]float64 // the measures of text from top to bottom
}

func (s *scope) load(value any) *font {
	ref, isRef := value.(Ref)
	if f, ok := s.run.fonts[ref]; ok && isRef {
		return f
	}
	f := &font{dict: s.dict(value), glyphs: map[string]glyph{}}
	f.width = func(int) (float64, bool) { return 0, false }
	f.draw = func(*run, int) (ink, []rect) { return inkOther, nil }
	switch s.name(f.dict["Subtype"]) {
	case "Type0":
		f.composite(s.run)
	case "Type3":
		f.fromContent(s)
	case "Type1", "MMType1", "TrueType":
		f.simple(s.run)
	}
	if isRef {
		s.run.fonts[ref] = f
	}
	return f
}

// next returns the glyph for the first code of text.
func (f *font) next(r *run, text []byte) glyph {
	if f.opaque {
		return glyph{code: string(text), length: len(text), slack: float64(len(text))}
	}
	length, index := 1, int(text[0])
	if f.encoding != nil {
		if length, index = f.encoding.next(r, text); length == 0 {
			unsure("a character code that is cut off")
		}
	}
	key := string(text[:length])
	if g, ok := f.glyphs[key]; ok {
		return g
	}
	g := glyph{code: key, length: length, space: length == 1 && text[0] == ' '}
	known := false
	if g.width, known = f.width(index); !known {
		g.width, g.slack = 0, 1
	}
	if math.Abs(g.width) > 1000 {
		unsure("a character with an impossible width")
	}
	g.ink, g.inks = f.draw(r, index)
	g.box = nowhere
	for _, box := range g.inks {
		g.box = g.box.union(box)
	}
	f.glyphs[key] = g
	return g
}

func (f *font) simple(r *run) {
	names, embedded := f.names(r)
	f.width, f.glyphNames = f.simpleWidths(r, names), names
	program := r.program(f.dict["FontDescriptor"])
	f.program = program
	if program == nil {
		return
	}
	if program.broken {
		f.draw = func(*run, int) (ink, []rect) { return inkUnknown, nil }
		return
	}
	trueType := r.name(f.dict["Subtype"]) == "TrueType"
	f.draw = func(r *run, code int) (ink, []rect) {
		return program.drawn(r, program.candidates(r, code, names[code], embedded, trueType))
	}
	f.glyphOf = func(r *run, code int) (int, bool) {
		all := program.candidates(r, code, names[code], embedded, trueType)
		if len(all) == 1 {
			return all[0], true
		}
		return f.likely(r, code, all), false
	}
}

// likely picks one of the glyphs that programs may take for a code, in the way that most of them do.
func (f *font) likely(r *run, code int, all []int) int {
	p, name := f.program, f.glyphNames[code]
	flags := int(r.number(r.dict(f.dict["FontDescriptor"])["Flags"], 0))
	base := baseEncoding(r, f)
	_, changed := r.get(f.dict["Encoding"]).(Dict)
	byKind := func(platform, encoding int) *codeMap {
		for i := range p.maps {
			if p.maps[i].platform == platform && p.maps[i].encoding == encoding {
				return &p.maps[i]
			}
		}
		return nil
	}
	try := func(m *codeMap, codes ...int) int {
		for _, c := range codes {
			if m != nil && c > 0 {
				if index := m.glyph(r, c); index != 0 {
					return index
				}
			}
		}
		return 0
	}
	const nonsymbolic = 32
	symbols := []int{code, 0xf000 + code, 0xf100 + code, 0xf200 + code}
	if flags&nonsymbolic != 0 || (base == "WinAnsiEncoding" || base == "MacRomanEncoding") && !changed {
		unicode, mac := byKind(3, 1), byKind(1, 0)
		index := 0
		switch {
		case unicode != nil:
			index = try(unicode, unicodeOf(name))
		case mac != nil && name != "":
			index = try(mac, macCode(name))
		default:
			index = try(byKind(3, 0), symbols...)
		}
		if index == 0 {
			index = p.byName[name]
		}
		if index != 0 {
			return index
		}
		return all[0]
	}
	if index := try(byKind(3, 0), symbols...); index != 0 {
		return index
	}
	if index := try(byKind(1, 0), code); index != 0 {
		return index
	}
	return all[0]
}

// names returns the name of the glyph for each code. own is true when the font in the file decides about those that
// have none.
func (f *font) names(r *run) (names [256]string, own bool) {
	base := Name("")
	var differences Array
	switch encoding := r.get(f.dict["Encoding"]).(type) {
	case Name:
		base = encoding
	case Dict:
		base = r.name(encoding["BaseEncoding"])
		differences, _ = get[Array](r, encoding["Differences"])
	}
	known := standard()
	switch base {
	case "WinAnsiEncoding":
		names = known.win
	case "MacRomanEncoding":
		names = known.mac
	case "StandardEncoding":
		names = known.std
	default:
		own = true
		if !r.embeds(f.dict["FontDescriptor"]) {
			names = known.std
			if face := standardFace(r.name(f.dict["BaseFont"])); face != nil && face.codes != nil {
				names = *face.codes
			}
		}
	}
	code := 0
	for _, entry := range differences {
		switch entry := r.get(entry).(type) {
		case float64:
			code = int(entry)
		case Name:
			if code >= 0 && code < len(names) {
				names[code] = string(entry)
			}
			code++
		}
	}
	return names, own
}

func (f *font) simpleWidths(r *run, names [256]string) func(int) (float64, bool) {
	list, ok := get[Array](r, f.dict["Widths"])
	if !ok {
		face := standardFace(r.name(f.dict["BaseFont"]))
		return func(code int) (float64, bool) {
			if face == nil {
				return 0, false
			}
			width, ok := face.width(names[code])
			return width / 1000, ok
		}
	}
	first := int(r.number(f.dict["FirstChar"], 0))
	missing, hasMissing := get[float64](r, r.dict(f.dict["FontDescriptor"])["MissingWidth"])
	return func(code int) (float64, bool) {
		if i := code - first; i >= 0 && i < len(list) {
			if width, ok := get[float64](r, list[i]); ok {
				return width / 1000, true
			}
		}
		// Without that entry some programs take 0 and others what the font itself says.
		return missing / 1000, hasMissing
	}
}

func (f *font) composite(r *run) {
	f.opaque = true
	inner, _ := get[Array](r, f.dict["DescendantFonts"])
	if len(inner) != 1 {
		return
	}
	d := r.dict(inner[0])
	f.descendant = inner[0]
	varies := false
	switch encoding := r.get(f.dict["Encoding"]).(type) {
	case Name:
		f.vertical = strings.HasSuffix(string(encoding), "V")
		switch {
		case encoding == "Identity-H":
			f.encoding = &cmap{identity: true}
		case strings.HasSuffix(string(encoding), "-UCS2-H"):
			// What the codes lead to is in tables that aren't in the file.
			f.encoding, varies = &cmap{identity: true}, true
		default:
			return
		}
	case *Stream:
		var err error
		if f.encoding, err = r.characterMap(f.dict["Encoding"], 0); err != nil {
			return
		}
		f.vertical = f.encoding.vertical
	default:
		return
	}
	widths, ok := r.cidWidths(d["W"])
	if !ok {
		return
	}
	f.opaque = false
	usual := r.number(d["DW"], 1000)
	f.width = func(cid int) (float64, bool) {
		if width, ok := widths[cid]; ok && !varies {
			return width / 1000, true
		}
		return usual / 1000, !varies || len(widths) == 0
	}
	if f.vertical {
		if f.down, ok = r.cidHeights(d, func(cid int) float64 {
			width, _ := f.width(cid)
			return width * 1000
		}); !ok {
			f.opaque = true
			return
		}
	}
	f.compositeInk(r, d, varies)
}

// cidHeights reads how far each character goes down, and where its two starts are apart.
func (r *run) cidHeights(d Dict, width func(cid int) float64) (func(cid int) [3]float64, bool) {
	usual, ok := r.numbers(d["DW2"], 2)
	if !ok {
		usual = []float64{880, -1000}
	}
	found := map[int][3]float64{}
	list, _ := get[Array](r, d["W2"])
	for i := 0; i < len(list); {
		first := int(r.number(list[i], -1))
		if i+1 == len(list) || first < 0 || first > 0xffff {
			return nil, false
		}
		if values, ok := get[Array](r, list[i+1]); ok {
			r.spend(len(values))
			for j := 0; j+2 < len(values); j += 3 {
				three, ok := r.numbers(values[j:j+3], 3)
				if !ok {
					return nil, false
				}
				found[first+j/3] = [3]float64(three)
			}
			i += 2
			continue
		}
		if i+4 >= len(list) {
			return nil, false
		}
		last := int(r.number(list[i+1], -1))
		three, ok := r.numbers(list[i+2:i+5], 3)
		if !ok || last < first || last > 0xffff {
			return nil, false
		}
		r.spend(last - first)
		for cid := first; cid <= last; cid++ {
			found[cid] = [3]float64(three)
		}
		i += 5
	}
	return func(cid int) [3]float64 {
		if three, ok := found[cid]; ok {
			return three
		}
		return [3]float64{usual[1], width(cid) / 2, usual[0]}
	}, true
}

func (f *font) compositeInk(r *run, d Dict, varies bool) {
	unknown := func(*run, int) (ink, []rect) { return inkUnknown, nil }
	program := r.program(d["FontDescriptor"])
	f.program = program
	if program == nil {
		return
	}
	f.draw = unknown
	if program.broken || varies {
		return
	}
	var toGlyph []byte
	if stream, ok := get[*Stream](r, d["CIDToGIDMap"]); ok && stream != nil {
		if toGlyph, ok = r.unpacked(d["CIDToGIDMap"], maxOther); !ok {
			return
		}
	}
	f.glyphOf = func(_ *run, cid int) (int, bool) {
		index := cid
		switch {
		case program.byCID != nil:
			var ok bool
			if index, ok = program.byCID[cid]; !ok {
				index = 0
			}
		case toGlyph != nil:
			if index = 0; 2*cid+1 < len(toGlyph) {
				index = int(toGlyph[2*cid])<<8 | int(toGlyph[2*cid+1])
			}
		}
		return index, true
	}
	f.draw = func(r *run, cid int) (ink, []rect) {
		index, _ := f.glyphOf(r, cid)
		return program.drawn(r, []int{index})
	}
}

// cidWidths reads the array W.
func (r *run) cidWidths(value any) (map[int]float64, bool) {
	found := map[int]float64{}
	list, ok := get[Array](r, value)
	if !ok {
		return found, r.get(value) == nil
	}
	number := func(value any) float64 { return r.number(value, math.NaN()) }
	for i := 0; i < len(list); {
		if i+1 == len(list) {
			return nil, false
		}
		first := number(list[i])
		if !(first >= 0 && first <= 65535) {
			return nil, false
		}
		if widths, ok := get[Array](r, list[i+1]); ok {
			r.spend(len(widths))
			for j, width := range widths {
				if found[int(first)+j] = number(width); math.IsNaN(number(width)) {
					return nil, false
				}
			}
			i += 2
			continue
		}
		if i+2 >= len(list) {
			return nil, false
		}
		last, width := number(list[i+1]), number(list[i+2])
		if !(last >= first && last <= 65535) || math.IsNaN(width) {
			return nil, false
		}
		r.spend(int(last - first))
		for cid := int(first); cid <= int(last); cid++ {
			found[cid] = width
		}
		i += 3
	}
	return found, true
}

func codeNumber(code string) int {
	number := 0
	for i := range len(code) {
		number = number<<8 | int(code[i])
	}
	return number
}

func (f *font) readMeaning(r *run) {
	if f.read {
		return
	}
	f.read = true
	if stream, ok := get[*Stream](r, f.dict["ToUnicode"]); !ok || stream == nil {
		return
	}
	data, ok := r.unpacked(f.dict["ToUnicode"], maxOther)
	if ok {
		f.meaning, ok = r.meanings(data)
	}
	// Meanings are kept by the number of a code.
	f.broken = !ok || len(f.meaning) > 0 && f.encoding != nil && f.encoding.ambiguous()
}

// letters is how many characters the glyph stands for.
func (f *font) letters(r *run, g glyph) int {
	f.readMeaning(r)
	return textLength(append(String{0xfe, 0xff}, f.meaning[codeNumber(g.code)]...))
}

// withoutRemoved returns the font without what it says about codes that are no longer used. One of them could stand
// for a whole word.
func (s *scope) withoutRemoved(use *fontUse) any {
	d := Dict{}
	for key, value := range use.dict {
		d[key] = value
	}
	if use.type3 != nil {
		d["CharProcs"] = use.type3.only(use.codes)
	}
	use.readMeaning(s.run)
	if use.broken {
		unsure("a font with removed text and a damaged table of characters")
	}
	if use.meaning == nil {
		return d
	}
	left := map[string]String{}
	for code := range use.codes {
		if text, ok := use.meaning[codeNumber(code)]; ok {
			left[code] = text
		}
	}
	d["ToUnicode"] = s.add(packed(Dict{}, meaningTable(left)))
	return d
}
