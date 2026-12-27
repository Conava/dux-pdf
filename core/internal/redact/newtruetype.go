package redact

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"maps"
	"slices"
)

// sum tells a glyph from all others, down to what a viewer makes of small sizes. The numbers of its parts don't count.
func (t *trueType) sum(r *run, index, depth int) []byte {
	if known, ok := t.sums[index]; ok {
		return known
	}
	data := t.glyph(index)
	h := sha256.New()
	width, bearing := t.measures(index)
	h.Write(binary.BigEndian.AppendUint32(nil, uint32(width)<<16|uint32(uint16(bearing))))
	copied := false
	t.eachPart(r, data, func(at, part int) {
		if depth > 6 {
			damaged()
		}
		if !copied {
			r.spend(len(data) / hashedAtOnce)
			data, copied = bytes.Clone(data), true
		}
		binary.BigEndian.PutUint16(data[at:], 0)
		h.Write(t.sum(r, part, depth+1))
	})
	r.hashed(h, bytes.TrimRight(data, "\x00")) // which can be there to fill a gap
	if t.sums == nil {
		t.sums = map[int][]byte{}
	}
	t.sums[index] = h.Sum(nil)
	return t.sums[index]
}

const hashedAtOnce = 64 // bytes for one step of work

// hashed adds data to a sum. A long one takes a while, so it counts as work and can be stopped.
func (r *run) hashed(h hash.Hash, data []byte) {
	for part := range slices.Chunk(data, 1<<16) {
		r.spend(1 + len(part)/hashedAtOnce)
		h.Write(part)
	}
}

// eachPart calls do with the places where a glyph has the numbers of others.
func (t *trueType) eachPart(r *run, data []byte, do func(at, index int)) {
	if len(data) == 0 || i16(data, 0) >= 0 {
		return
	}
	for next := 10; ; {
		r.spend(1)
		flags, index := u16(data, next), u16(data, next+2)
		do(next+2, index)
		next += 6
		if flags&1 != 0 {
			next += 2
		}
		switch {
		case flags&8 != 0:
			next += 2
		case flags&0x40 != 0:
			next += 4
		case flags&0x80 != 0:
			next += 8
		}
		if flags&0x20 == 0 {
			return
		}
	}
}

// with returns a font whose glyphs from 1 on are the given ones, in this order. The parts that they are made of follow.
// Glyph 0 is empty, since every code that is used has another one.
// codes are for a font of single bytes, and nil otherwise.
func (t *trueType) with(r *run, glyphs []int, codes []byte) []byte {
	const none = -1
	order := append([]int{none}, glyphs...)
	places := map[int]int{}
	for i, index := range glyphs {
		if _, known := places[index]; !known {
			places[index] = i + 1
		}
	}
	var parts []int
	for todo := slices.Clone(order); len(todo) > 0; {
		data := t.glyph(todo[0])
		todo = todo[1:]
		t.eachPart(r, data, func(_, part int) {
			if _, known := places[part]; !known {
				places[part] = none
				parts, todo = append(parts, part), append(todo, part)
			}
		})
	}
	sums := map[int][]byte{}
	for _, part := range parts {
		sums[part] = t.sum(r, part, 0)
	}
	slices.SortFunc(parts, func(a, b int) int { return bytes.Compare(sums[a], sums[b]) })
	for _, part := range parts {
		places[part] = len(order)
		order = append(order, part)
	}
	if len(order) > 0xffff {
		damaged()
	}

	var outlines, starts, metrics []byte
	most := &most{left: 1 << 15, right: 1 << 15, extent: -1 << 15}
	for _, index := range order {
		starts = binary.BigEndian.AppendUint32(starts, uint32(len(outlines)))
		r.spend(1 + len(t.glyph(index))/hashedAtOnce)
		if len(outlines)+len(t.glyph(index)) > maxOther {
			damaged() // glyphs that share their data can come to far more than the file has
		}
		data := bytes.Clone(t.glyph(index))
		t.eachPart(r, data, func(at, part int) { binary.BigEndian.PutUint16(data[at:], uint16(places[part])) })
		outlines = append(outlines, data...)
		for len(outlines)%4 > 0 {
			outlines = append(outlines, 0)
		}
		width, bearing := 0, 0
		if index != none {
			width, bearing = t.measures(index)
		}
		metrics = binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(metrics, uint16(width)), uint16(bearing))
		most.see(r, t, index, width, bearing)
	}
	starts = binary.BigEndian.AppendUint32(starts, uint32(len(outlines)))
	if len(outlines) == 0 {
		outlines = make([]byte, 4) // some programs refuse a font without any
	}
	tables := map[string][]byte{"glyf": outlines, "loca": starts, "hmtx": metrics}
	for _, name := range []string{"cvt ", "fpgm", "prep"} {
		if data := t.tables[name]; len(data) > 0 {
			tables[name] = data
		}
	}
	tables["head"], tables["hhea"], tables["maxp"] = most.tables(t, len(order))
	if codes != nil {
		tables["cmap"] = codeTable(codes)
	}
	return joinTables(tables)
}

// most has the largest measures of all glyphs. The ones in the old file would tell about those that are gone.
type most struct {
	box                                  [4]int
	some                                 bool
	width, left, right, extent           int
	points, lines, partPoints, partLines int
	parts, depth, program                int
}

func (m *most) see(r *run, t *trueType, index, width, bearing int) {
	m.width = max(m.width, width)
	data := t.glyph(index)
	if len(data) == 0 {
		return
	}
	box := [4]int{i16(data, 2), i16(data, 4), i16(data, 6), i16(data, 8)}
	if !m.some {
		m.box = box
	}
	m.some = true
	m.box = [4]int{min(m.box[0], box[0]), min(m.box[1], box[1]), max(m.box[2], box[2]), max(m.box[3], box[3])}
	m.left = min(m.left, bearing)
	m.right = min(m.right, width-bearing-(box[2]-box[0]))
	m.extent = max(m.extent, bearing+box[2]-box[0])
	points, lines := 0, 0
	t.points(r, index, identity, 0, func(p corner) {
		points++
		lines += int(one(p.last))
	})
	if i16(data, 0) >= 0 {
		m.points, m.lines = max(m.points, points), max(m.lines, lines)
		m.program = max(m.program, programSize(data, 10+2*i16(data, 0)))
		return
	}
	m.partPoints, m.partLines = max(m.partPoints, points), max(m.partLines, lines)
	parts, last := 0, 0
	t.eachPart(r, data, func(at, _ int) { parts, last = parts+1, at })
	m.parts, m.depth = max(m.parts, parts), max(m.depth, t.levels(r, data, 0))
	if flags := u16(data, last-2); flags&0x100 != 0 {
		// The program stands behind the last part.
		end := last + 4 + 2*(flags&1)
		switch {
		case flags&8 != 0:
			end += 2
		case flags&0x40 != 0:
			end += 4
		case flags&0x80 != 0:
			end += 8
		}
		m.program = max(m.program, programSize(data, end))
	}
}

// programSize is 0 when the program was cut off, which some subsets do without a sign of it.
func programSize(data []byte, at int) int {
	if at+2 > len(data) {
		return 0
	}
	return u16(data, at)
}

func (t *trueType) levels(r *run, data []byte, depth int) (deepest int) {
	if depth > 6 {
		damaged()
	}
	t.eachPart(r, data, func(_, part int) { deepest = max(deepest, 1+t.levels(r, t.glyph(part), depth+1)) })
	return deepest
}

func (m *most) tables(t *trueType, count int) (head, hhea, maxp []byte) {
	put := func(data []byte, at int, values ...int) {
		for i, value := range values {
			binary.BigEndian.PutUint16(data[at+2*i:], uint16(int16(min(max(value, -1<<15), 1<<16-1))))
		}
	}
	head = bytes.Clone(t.tables["head"][:54])
	put(head, 36, m.box[:]...)
	put(head, 50, 1)
	hhea = make([]byte, 36)
	copy(hhea, t.tables["hhea"][:min(36, len(t.tables["hhea"]))])
	if m.extent < m.left {
		m.left, m.right, m.extent = 0, 0, 0
	}
	put(hhea, 10, m.width, m.left, m.right, m.extent)
	put(hhea, 34, count)
	maxp = make([]byte, 32)
	copy(maxp, []byte{0, 1, 0, 0})
	copy(maxp[14:], []byte{0, 2})
	if old := t.tables["maxp"]; len(old) >= 32 {
		copy(maxp[14:], old[14:32])
	}
	put(maxp, 4, count, m.points, m.lines, m.partPoints, m.partLines)
	put(maxp, 26, m.program, m.parts, m.depth)
	return head, hhea, maxp
}

// codeTable leads from codes to the glyphs from 1 on, once for symbols and once for a Macintosh, since programs look
// for the one or the other.
func codeTable(codes []byte) []byte {
	var out []byte
	words := func(values ...int) {
		for _, v := range values {
			out = binary.BigEndian.AppendUint16(out, uint16(v))
		}
	}
	const single = 262
	words(0, 2, 1, 0, 0, 20, 3, 0, 0, 20+single)
	words(0, single, 0)
	table := make([]byte, 256)
	for i, code := range codes {
		table[code] = byte(i + 1)
	}
	out = append(out, table...)
	const private, last = 0xf000, 0xffff
	places := map[byte]int{}
	for i, code := range codes {
		places[code] = i + 1
	}
	sorted := slices.Sorted(maps.Keys(places))
	count := len(sorted) + 1
	power, step := 1, 0
	for power*2 <= count {
		power, step = power*2, step+1
	}
	words(4, 16+8*count, 0, 2*count, 2*power, step, 2*(count-power))
	for _, code := range sorted {
		words(private + int(code))
	}
	words(last, 0)
	for _, code := range sorted {
		words(private + int(code))
	}
	words(last)
	for _, code := range sorted {
		words(places[code] - private - int(code))
	}
	words(1)
	for range count {
		words(0)
	}
	return out
}

func joinTables(tables map[string][]byte) []byte {
	names := slices.Sorted(maps.Keys(tables))
	const entry = 16
	power, step := 1, 0
	for power*2 <= len(names) {
		power, step = power*2, step+1
	}
	out := []byte{0, 1, 0, 0}
	for _, v := range []int{len(names), power * entry, step, (len(names) - power) * entry} {
		out = binary.BigEndian.AppendUint16(out, uint16(v))
	}
	at := len(out) + entry*len(names)
	var body []byte
	head := 0
	for _, name := range names {
		data := tables[name]
		if name == "head" {
			head = at + len(body)
			binary.BigEndian.PutUint32(data[8:], 0)
		}
		out = append(out, name...)
		for _, v := range []uint32{sumOf(data), uint32(at + len(body)), uint32(len(data))} {
			out = binary.BigEndian.AppendUint32(out, v)
		}
		body = append(body, data...)
		for len(body)%4 > 0 {
			body = append(body, 0)
		}
	}
	out = append(out, body...)
	binary.BigEndian.PutUint32(out[head+8:], 0xb1b0afba-sumOf(out))
	return out
}

func sumOf(data []byte) (total uint32) {
	for ; len(data) > 0; data = data[min(4, len(data)):] {
		var word [4]byte
		copy(word[:], data)
		total += binary.BigEndian.Uint32(word[:])
	}
	return total
}
