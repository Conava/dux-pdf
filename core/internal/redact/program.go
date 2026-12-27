package redact

import (
	"bytes"
	"encoding/binary"
	"slices"
)

// program is a font in the file. It only tells how far each glyph reaches, in units of the size.
type program struct {
	broken bool
	// outline returns the box around a glyph, and an error when it can't be read.
	outline func(r *run, index int) (rect, error)
	// shape hands on numbers that are the same only for glyphs that look the same, and none for one that is empty.
	shape func(r *run, index int, to func(...float64)) error
	// One of them is what the program was read into.
	trueType *trueType
	cff      *cffFont
	type1    *type1Font

	byName  map[string]int
	names   map[int]string // the other way round, once it is asked for
	byCID   map[int]int    // only for a font whose glyphs have such numbers
	builtIn map[int]int    // the glyphs of the codes, when the font decides
	maps    []codeMap      // of a TrueType font
	boxes   map[int]found
}

type found struct {
	ink ink
	box rect
}

func (r *run) embeds(descriptor any) bool {
	d := r.dict(descriptor)
	return slices.ContainsFunc([]Name{"FontFile", "FontFile2", "FontFile3"}, func(key Name) bool { return r.get(d[key]) != nil })
}

// program returns nil when the file has no font for this.
func (r *run) program(descriptor any) *program {
	d := r.dict(descriptor)
	for _, key := range []Name{"FontFile3", "FontFile2", "FontFile"} {
		if r.get(d[key]) == nil {
			continue
		}
		data, ok := r.unpacked(d[key], maxOther)
		if ok {
			if p := r.parsed(data); p != nil {
				p.boxes = map[int]found{}
				return p
			}
		}
		return &program{broken: true}
	}
	return nil
}

// parsed returns nil for damaged data. What a font is follows from its first bytes, since the file can be wrong.
func (r *run) parsed(data []byte) *program {
	defer r.endsIn(nil)
	r.spend(len(data) / 64)
	switch {
	case bytes.HasPrefix(data, []byte("OTTO")), bytes.HasPrefix(data, []byte("true")), bytes.HasPrefix(data, []byte{0, 1, 0, 0}):
		return parseTrueType(data)
	case len(data) > 4 && data[0] == 1:
		return parseCFF(data)
	case bytes.HasPrefix(data, []byte("%!")), len(data) > 0 && data[0] == 0x80:
		return parseType1(r, data)
	}
	return nil
}

// drawn returns the boxes around these glyphs.
func (p *program) drawn(r *run, glyphs []int) (all ink, boxes []rect) {
	for _, index := range glyphs {
		one, ok := p.boxes[index]
		if !ok {
			box, err := p.box(r, index)
			switch {
			case err != nil:
				one = found{inkUnknown, nowhere}
			case box.empty():
				one = found{inkNone, nowhere}
			default:
				one = found{inkKnown, box}
			}
			p.boxes[index] = one
		}
		if all = max(all, one.ink); one.ink == inkKnown {
			boxes = append(boxes, one.box)
		}
	}
	return all, boxes
}

func (p *program) box(r *run, index int) (box rect, err error) {
	defer r.endsIn(&err)
	return p.outline(r, index)
}

// candidates returns every glyph that a program could take for a code of a simple font, or only the one for unknown
// characters.
func (p *program) candidates(r *run, code int, name string, own, trueType bool) (glyphs []int) {
	add := func(index int, ok bool) {
		if ok && index != 0 && !slices.Contains(glyphs, index) {
			glyphs = append(glyphs, index)
		}
	}
	if name != "" {
		index, ok := p.byName[name]
		add(index, ok)
	}
	if own && name == "" || trueType {
		index, ok := p.builtIn[code]
		add(index, ok)
	}
	if len(p.maps) > 0 {
		character := unicodeOf(name)
		if name == "" {
			character = unicodeOf(standard().win[code])
		}
		for _, m := range p.maps {
			var tries []int
			switch {
			case m.symbols():
				tries = []int{code, 0xf000 + code, 0xf100 + code, 0xf200 + code}
			case m.platform == 1:
				tries = []int{code}
				if name != "" {
					tries = append(tries, macCode(name))
				}
			default:
				tries = []int{character}
			}
			for _, try := range tries {
				if try > 0 {
					index := m.glyph(r, try)
					add(index, index != 0)
				}
			}
		}
	} else if trueType && len(glyphs) == 0 {
		add(code, true)
	}
	if len(glyphs) == 0 {
		return []int{0}
	}
	return glyphs
}

type damagedFont struct{}

func (damagedFont) Error() string { return "a damaged font" }

// endsIn turns an access outside of damaged data into an error.
func (r *run) endsIn(err *error) {
	switch problem := recover().(type) {
	case nil:
	case failure, fatal:
		panic(problem)
	default:
		if err != nil {
			*err = damagedFont{}
		}
	}
}

func damaged() { panic(damagedFont{}) }

func u16(data []byte, at int) int { return int(binary.BigEndian.Uint16(data[at:])) }
func i16(data []byte, at int) int { return int(int16(binary.BigEndian.Uint16(data[at:]))) }
func u32(data []byte, at int) int { return int(binary.BigEndian.Uint32(data[at:])) }
