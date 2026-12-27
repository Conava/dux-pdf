package redact

import (
	"fmt"
	"math"
	"slices"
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
	f.width = f.simpleWidths(r, names)
	program := r.program(f.dict["FontDescriptor"])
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
	f.compositeInk(r, d, varies)
}

func (f *font) compositeInk(r *run, d Dict, varies bool) {
	unknown := func(*run, int) (ink, []rect) { return inkUnknown, nil }
	program := r.program(d["FontDescriptor"])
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
	f.draw = func(r *run, cid int) (ink, []rect) {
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
	f.broken = !ok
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
	codes := make([]string, 0, len(use.codes))
	lengths := map[int]bool{}
	for code := range use.codes {
		if _, ok := use.meaning[codeNumber(code)]; ok {
			codes = append(codes, code)
			lengths[len(code)] = true
		}
	}
	slices.Sort(codes)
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
			fmt.Fprintf(&b, "<%X> <%X>\n", code, []byte(use.meaning[codeNumber(code)]))
		}
		b.WriteString("endbfchar\n")
	}
	b.WriteString("endcmap CMapName currentdict /CMap defineresource pop end end\n")
	d["ToUnicode"] = s.add(packed(Dict{}, []byte(b.String())))
	return d
}
