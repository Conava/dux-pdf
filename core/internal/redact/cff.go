package redact

import (
	"math"
	"strconv"

	"github.com/go-text/typesetting/font/cff"
	"github.com/go-text/typesetting/font/opentype"
)

// cffFont holds what the charstrings of a Compact Font Format program need.
type cffFont struct {
	data   []byte
	glyphs [][]byte
	global [][]byte
	local  [][][]byte // for each of the fonts that a font with numbered glyphs is made of
	scale  []float64
	choice func(index int) int
	names  map[string]int
	top    []entry
	kinds  [][]byte       // see kindOf, for each of these fonts
	flat   map[int][]byte // see plain
}

const (
	cffCharset    = 15
	cffEncoding   = 16
	cffGlyphs     = 17
	cffPrivate    = 18
	cffSubrs      = 19
	cffMatrix     = 12<<8 | 7
	cffNumbered   = 12<<8 | 30
	cffFonts      = 12<<8 | 36
	cffChoice     = 12<<8 | 37
	cffTypicalDot = 0.001
)

func parseCFF(data []byte) *program {
	f := &cffFont{data: data}
	_, at := cffIndex(data, int(data[2]))
	tops, at := cffIndex(data, at)
	_, at = cffIndex(data, at)
	f.global, _ = cffIndex(data, at)
	if len(tops) != 1 {
		return nil
	}
	top := cffDict(tops[0])
	f.top = rawDict(tops[0])
	f.glyphs, _ = cffIndex(data, cffOffset(top, cffGlyphs))
	if len(f.glyphs) == 0 {
		return nil
	}
	p := &program{outline: f.box, shape: f.shape, cff: f}
	if _, ok := top[cffNumbered]; ok {
		f.parts(top)
		p.byCID = map[int]int{0: 0}
		f.charset(cffOffset(top, cffCharset), func(index, number int) { p.byCID[number] = index })
		return p
	}
	f.local = [][][]byte{f.private(top)}
	f.kinds = [][]byte{f.kindOf(tops[0])}
	f.scale = []float64{cffScale(top, cffTypicalDot)}
	f.choice = func(int) int { return 0 }
	parsed, err := cff.Parse(data)
	if err != nil {
		return nil
	}
	p.byName = map[string]int{}
	for index := len(f.glyphs) - 1; index >= 0; index-- {
		p.byName[parsed.GlyphName(opentype.GID(index))] = index
	}
	f.names = p.byName
	p.builtIn = f.encoding(cffOffset(top, cffEncoding), p.byName)
	return p
}

func (f *cffFont) parts(top map[int][]float64) {
	fonts, _ := cffIndex(f.data, cffOffset(top, cffFonts))
	for _, data := range fonts {
		d := cffDict(data)
		f.local = append(f.local, f.private(d))
		f.kinds = append(f.kinds, f.kindOf(data, cffMatrix))
		scale := cffScale(d, 0)
		switch {
		case scale == 0:
			scale = cffScale(top, cffTypicalDot)
		case top[cffMatrix] != nil:
			scale *= cffScale(top, 1)
		}
		f.scale = append(f.scale, scale)
	}
	choice := f.data[cffOffset(top, cffChoice):]
	switch choice[0] {
	case 0:
		f.choice = func(index int) int { return int(choice[1+index]) }
	case 3:
		f.choice = func(index int) int {
			for i := range u16(choice, 1) {
				if entry := choice[3+3*i:]; index >= u16(entry, 0) && index < u16(entry, 3) {
					return int(entry[2])
				}
			}
			damaged()
			return 0
		}
	default:
		damaged()
	}
}

func cffScale(d map[int][]float64, otherwise float64) float64 {
	if m := d[cffMatrix]; len(m) == 6 {
		return max(math.Abs(m[0]), math.Abs(m[3]))
	}
	return otherwise
}

func (f *cffFont) private(d map[int][]float64) [][]byte {
	place := d[cffPrivate]
	if len(place) != 2 {
		return nil
	}
	from := int(place[1])
	private := cffDict(f.data[from : from+int(place[0])])
	if _, ok := private[cffSubrs]; !ok {
		return nil
	}
	subrs, _ := cffIndex(f.data, from+cffOffset(private, cffSubrs))
	return subrs
}

func cffOffset(d map[int][]float64, key int) int {
	if values := d[key]; len(values) == 1 && values[0] >= 0 {
		return int(values[0])
	}
	return 0
}

// cffIndex returns the entries and where the list ends.
func cffIndex(data []byte, at int) ([][]byte, int) {
	count := u16(data, at)
	if count == 0 {
		return nil, at + 2
	}
	size := int(data[at+2])
	offset := func(i int) int {
		value := 0
		for _, c := range data[at+3+i*size:][:size] {
			value = value<<8 | int(c)
		}
		return value
	}
	base := at + 2 + (count+1)*size
	entries := make([][]byte, count)
	for i := range entries {
		entries[i] = data[base+offset(i) : base+offset(i+1)]
	}
	return entries, base + offset(count)
}

// cffDict reads operators, those of two bytes as 12<<8 and the second one.
func cffDict(data []byte) map[int][]float64 {
	d := map[int][]float64{}
	var values []float64
	for at := 0; at < len(data); {
		c := int(data[at])
		at++
		switch {
		case c == 12:
			d[12<<8|int(data[at])] = values
			at++
			values = nil
		case c <= 21:
			d[c] = values
			values = nil
		case c == 28:
			values = append(values, float64(i16(data, at)))
			at += 2
		case c == 29:
			values = append(values, float64(int32(u32(data, at))))
			at += 4
		case c == 30:
			var text []byte
			for end := false; !end; at++ {
				for _, half := range []byte{data[at] >> 4, data[at] & 15} {
					if end = half == 15; end {
						break
					}
					text = append(text, []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", ".", "E", "E-", "", "-"}[half]...)
				}
			}
			value, _ := strconv.ParseFloat(string(text), 64)
			values = append(values, value)
		case c >= 32 && c <= 246:
			values = append(values, float64(c-139))
		case c >= 247 && c <= 250:
			values = append(values, float64((c-247)*256+int(data[at])+108))
			at++
		case c >= 251 && c <= 254:
			values = append(values, float64(-(c-251)*256-int(data[at])-108))
			at++
		}
	}
	return d
}

// charset calls each with the number of every glyph but the first one.
func (f *cffFont) charset(at int, each func(index, number int)) {
	if at <= 2 {
		for index := range f.glyphs {
			each(index, index)
		}
		return
	}
	format := f.data[at]
	at++
	for index := 1; index < len(f.glyphs); {
		first, more := u16(f.data, at), 0
		at += 2
		switch format {
		case 0:
		case 1:
			more = int(f.data[at])
			at++
		case 2:
			more = u16(f.data, at)
			at += 2
		default:
			damaged()
		}
		for i := 0; i <= more && index < len(f.glyphs); i++ {
			each(index, first+i)
			index++
		}
	}
}

func (f *cffFont) encoding(at int, names map[string]int) map[int]int {
	codes := map[int]int{}
	if at <= 1 {
		for code, name := range standard().std {
			if index, ok := names[name]; ok && name != "" {
				codes[code] = index
			}
		}
		return codes
	}
	format, count := f.data[at], int(f.data[at+1])
	index := 1
	for i := range count {
		if format&0x7f == 0 {
			codes[int(f.data[at+2+i])] = index
			index++
			continue
		}
		first, more := int(f.data[at+2+2*i]), int(f.data[at+3+2*i])
		for code := first; code <= first+more; code++ {
			codes[code] = index
			index++
		}
	}
	return codes
}
