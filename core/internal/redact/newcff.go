package redact

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

// entry is an operator of a dictionary with its operands, as the font has them.
type entry struct {
	key int
	raw []byte
}

// rawDict is cffDict without reading the numbers, so that they stay what they are.
func rawDict(data []byte) (list []entry) {
	start := 0
	for at := 0; at < len(data); {
		c := data[at]
		at++
		switch {
		case c <= 21:
			key, end := int(c), at-1
			if c == 12 {
				key = 12<<8 | int(data[at])
				at++
			}
			list = append(list, entry{key, data[start:end]})
			start = at
		case c == 28:
			at += 2
		case c == 29:
			at += 4
		case c == 30:
			for data[at]&15 != 15 && data[at]>>4 != 15 {
				at++
			}
			at++
		case c >= 247 && c <= 254:
			at++
		}
	}
	return list
}

func dictOf(entries []entry) (out []byte) {
	for _, e := range entries {
		out = append(out, e.raw...)
		if e.key > 0xff {
			out = append(out, 12)
		}
		out = append(out, byte(e.key))
	}
	return out
}

// wide writes a number in five bytes, whatever it is, so that places can be put in later.
func wide(numbers ...int) (out []byte) {
	for _, n := range numbers {
		out = binary.BigEndian.AppendUint32(append(out, 29), uint32(int32(n)))
	}
	return out
}

func indexOf(entries [][]byte) []byte {
	out := binary.BigEndian.AppendUint16(nil, uint16(len(entries)))
	if len(entries) == 0 {
		return out
	}
	out = append(out, 4)
	at := uint32(1)
	out = binary.BigEndian.AppendUint32(out, at)
	for _, data := range entries {
		at += uint32(len(data))
		out = binary.BigEndian.AppendUint32(out, at)
	}
	return append(out, bytes.Join(entries, nil)...)
}

const (
	cffBox       = 5
	cffKind      = 12<<8 | 6
	cffPaint     = 12<<8 | 5
	cffStroke    = 12<<8 | 8
	cffCount     = 12<<8 | 34
	firstOwnName = 391 // of the strings that a font can have itself
)

// sum tells a glyph from all others, also by the part of the font that it is in.
func (f *cffFont) sum(r *run, index int) []byte {
	return slices.Concat(f.kinds[f.choice(index)], f.plain(r, index))
}

// plain returns the program of a glyph without calls to others, since what these share tells about glyphs that are gone.
func (f *cffFont) plain(r *run, index int) []byte {
	if index < 0 || index >= len(f.glyphs) {
		return []byte{endChar}
	}
	if known, ok := f.flat[index]; ok {
		return known
	}
	u := unfolder{run: r, local: f.local[f.choice(index)], global: f.global}
	u.unfold(f.glyphs[index], 0)
	if !u.ended {
		u.out = append(u.out, endChar)
	}
	if f.flat == nil {
		f.flat = map[int][]byte{}
	}
	f.flat[index] = u.out
	return u.out
}

const endChar = 14

// unfolder writes a program with everything that it calls in the place of the calls.
type unfolder struct {
	*run
	local, global [][]byte
	out           []byte
	numbers       []int // where those stand that no operator took yet
	stems         int
	ended         bool
}

func (u *unfolder) unfold(data []byte, depth int) {
	if depth > 10 {
		damaged()
	}
	for at := 0; at < len(data) && !u.ended; {
		u.spend(1)
		start := at
		c := data[at]
		at++
		switch {
		case c == 28:
			at += 2
		case c >= 32 && c < 247:
		case c >= 247 && c < 255:
			at++
		case c == 255:
			at += 4
		case c == 10, c == 29:
			from := u.local
			if c == 29 {
				from = u.global
			}
			called := u.called() + bias(len(from))
			if called < 0 || called >= len(from) {
				damaged()
			}
			u.unfold(from[called], depth+1)
			continue
		case c == 11:
			return
		default:
			count := len(u.numbers)
			switch c {
			case 1, 3, 18, 23:
				u.stems += count / 2
			case 19, 20:
				u.stems += count / 2
				at += (u.stems + 7) / 8
			case 12:
				if at++; data[at-1] != 0 && (data[at-1] < 34 || data[at-1] > 37) {
					damaged() // it calculates
				}
			case endChar:
				u.ended = true
			}
			u.numbers = u.numbers[:0]
			u.out = append(u.out, data[start:at]...)
			continue
		}
		if len(u.numbers) > 512 {
			damaged()
		}
		u.numbers = append(u.numbers, len(u.out))
		u.out = append(u.out, data[start:at]...)
	}
}

// called takes back the last number, which says what is called.
func (u *unfolder) called() int {
	if len(u.numbers) == 0 {
		damaged()
	}
	last := len(u.numbers) - 1
	data := u.out[u.numbers[last]:]
	u.out, u.numbers = u.out[:u.numbers[last]], u.numbers[:last]
	switch c := int(data[0]); {
	case c == 28:
		return i16(data, 1)
	case c < 247:
		return c - 139
	case c < 251:
		return (c-247)*256 + int(data[1]) + 108
	case c < 255:
		return -(c-251)*256 - int(data[1]) - 108
	}
	return i16(data, 1)
}

func bias(count int) int {
	switch {
	case count < 1240:
		return 107
	case count < 33900:
		return 1131
	}
	return 32768
}

// written is what a new font of this kind is made of.
type written struct {
	name   string
	glyphs []int
	// Either numbers or both of the others are set, for the glyphs in their order.
	numbers []int
	codes   []byte
	names   []string
	box     [4]int
}

// with returns a font with the given glyphs from 1 on.
func (f *cffFont) with(r *run, w written) []byte {
	const none = -1
	glyphs := append([]int{none}, w.glyphs...)
	names := w.names
	if w.numbers == nil {
		glyphs, names = f.withAccents(r, glyphs, slices.Clone(names))
	}
	if len(glyphs) > 0xffff {
		damaged()
	}
	programs := make([][]byte, len(glyphs))
	for i, index := range glyphs {
		programs[i] = f.plain(r, index)
	}

	top := keptEntries(f.top, cffMatrix, cffPaint, cffStroke, cffKind)
	top = append(top, entry{cffBox, wide(w.box[:]...)})
	var own [][]byte // the strings
	if w.numbers != nil {
		own = [][]byte{[]byte("Adobe"), []byte("Identity")}
		most := 0
		for _, number := range w.numbers {
			most = max(most, number)
		}
		top = slices.Concat([]entry{{cffNumbered, wide(firstOwnName, firstOwnName+1, 0)}}, top, []entry{{cffCount, wide(most + 1)}})
	}

	charset := []byte{0}
	for i := range glyphs[1:] {
		number := 0
		if w.numbers != nil {
			number = w.numbers[i]
		} else if number = standardString(names[i]); number < 0 {
			at := slices.IndexFunc(own, func(s []byte) bool { return string(s) == names[i] })
			if at < 0 {
				at, own = len(own), append(own, []byte(names[i]))
			}
			number = firstOwnName + at
		}
		charset = binary.BigEndian.AppendUint16(charset, uint16(number))
	}
	list := indexOf(programs)

	// The top dictionary has the places of what follows it, and is as long with all of them.
	build := func(charsetAt, extraAt, glyphsAt, partAt, partSize int) []byte {
		d := slices.Clone(top)
		d = append(d, entry{cffCharset, wide(charsetAt)}, entry{cffGlyphs, wide(glyphsAt)})
		if w.numbers != nil {
			d = append(d, entry{cffChoice, wide(extraAt)}, entry{cffFonts, wide(partAt)})
		} else {
			d = append(d, entry{cffEncoding, wide(extraAt)}, entry{cffPrivate, wide(partSize, partAt)})
		}
		return slices.Concat([]byte{1, 0, 4, 4}, indexOf([][]byte{[]byte(w.name)}), indexOf([][]byte{dictOf(d)}), indexOf(own), indexOf(nil))
	}
	charsetAt := len(build(0, 0, 0, 0, 0))
	extraAt := charsetAt + len(charset)
	if w.numbers == nil {
		if len(w.codes) > 0xff {
			damaged()
		}
		encoding := append([]byte{0, byte(len(w.codes))}, w.codes...)
		private := f.kinds[0][f.matrixSize(0):]
		glyphsAt := extraAt + len(encoding)
		return slices.Concat(build(charsetAt, extraAt, glyphsAt, glyphsAt+len(list), len(private)), charset, encoding, list, private)
	}
	// Only the parts that are still used stay, in an order that says nothing.
	var kinds [][]byte
	for _, index := range glyphs[1:] {
		kinds = append(kinds, f.kinds[f.choice(index)])
	}
	slices.SortFunc(kinds, bytes.Compare)
	kinds = slices.CompactFunc(kinds, bytes.Equal)
	choice := []byte{0, 0}
	for _, index := range glyphs[1:] {
		part, _ := slices.BinarySearchFunc(kinds, f.kinds[f.choice(index)], bytes.Compare)
		choice = append(choice, byte(part))
	}
	glyphsAt := extraAt + len(choice)
	privateAt := glyphsAt + len(list)
	var privates []byte
	fonts := make([][]byte, len(kinds))
	for i, kind := range kinds {
		index := slices.IndexFunc(f.kinds, func(k []byte) bool { return bytes.Equal(k, kind) })
		matrix := f.matrixSize(index)
		private := kind[matrix:]
		fonts[i] = slices.Concat(kind[2:matrix], dictOf([]entry{{cffPrivate, wide(len(private), privateAt+len(privates))}}))
		privates = append(privates, private...)
	}
	return slices.Concat(build(charsetAt, extraAt, glyphsAt, privateAt+len(privates), 0), charset, choice, list, privates, indexOf(fonts))
}

// matrixSize is how long the first half of a kind is.
func (f *cffFont) matrixSize(kind int) int { return 2 + u16(f.kinds[kind], 0) }

// kindOf is what one of the parts of a font has: its matrix with the length of that before it, and what all its glyphs
// share, without the programs that they call.
func (f *cffFont) kindOf(d []byte, matrixes ...int) []byte {
	matrix := dictOf(keptEntries(rawDict(d), matrixes...))
	out := append(binary.BigEndian.AppendUint16(nil, uint16(len(matrix))), matrix...)
	if place := cffDict(d)[cffPrivate]; len(place) == 2 {
		from := int(place[1])
		private := slices.DeleteFunc(rawDict(f.data[from:from+int(place[0])]), func(e entry) bool { return e.key == cffSubrs })
		out = append(out, dictOf(private)...)
	}
	return out
}

func keptEntries(list []entry, keys ...int) (left []entry) {
	for _, e := range list {
		if slices.Contains(keys, e.key) {
			left = append(left, e)
		}
	}
	return left
}

// withAccents adds the glyphs that others are made of.
func (f *cffFont) withAccents(r *run, glyphs []int, names []string) ([]int, []string) {
	for i := 1; i < len(glyphs); i++ {
		o := &outliner{run: r}
		if err := o.draw(f.plain(r, glyphs[i]), nil, nil); err != nil {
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
			} else if glyphs[at+1] != index {
				damaged()
			}
		}
	}
	return glyphs, names
}

// standardString returns the number of a name of StandardEncoding, or -1. They are numbered in the order of their codes.
func standardString(name string) int {
	number := 0
	for _, known := range standard().std {
		if known != "" {
			if number++; known == name {
				return number
			}
		}
	}
	return -1
}

func boxOf(b rect) (box [4]int) {
	if b.empty() {
		return box
	}
	for i, n := range []float64{math.Floor(b.x0), math.Floor(b.y0), math.Ceil(b.x1), math.Ceil(b.y1)} {
		box[i] = int(min(max(n, -32768), 32767))
	}
	return box
}

func neutralName(number int) string { return fmt.Sprintf("g%d", number) }
