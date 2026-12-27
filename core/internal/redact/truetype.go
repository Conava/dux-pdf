package redact

import "encoding/binary"

type trueType struct {
	outlines, places, metrics []byte
	long                      bool
	count, measured           int
	unit                      float64
	tables                    map[string][]byte
	sums                      map[int][]byte
}

// corner is a point of an outline.
type corner struct {
	point
	on, last bool // on the curve, and the last one of its line
}

func parseTrueType(data []byte) *program {
	tables := map[string][]byte{}
	for i := range u16(data, 4) {
		entry := data[12+16*i:][:16]
		from, length := u32(entry, 8), u32(entry, 12)
		if from > len(data) {
			continue
		}
		tables[string(entry[:4])] = data[from:min(from+length, len(data))]
	}
	var p *program
	if outlines, ok := tables["CFF "]; ok {
		if p = parseCFF(outlines); p == nil {
			return nil
		}
	} else {
		head := tables["head"]
		t := &trueType{
			outlines: tables["glyf"], places: tables["loca"], metrics: tables["hmtx"],
			long: i16(head, 50) != 0, unit: float64(u16(head, 18)), tables: tables,
		}
		if t.unit == 0 {
			return nil
		}
		t.count = len(t.places)/2 - 1
		if t.long {
			t.count = len(t.places)/4 - 1
		}
		if hhea := tables["hhea"]; len(hhea) >= 36 {
			t.measured = u16(hhea, 34)
		}
		p = &program{outline: t.box, shape: t.shape, trueType: t}
		p.byName = postNames(tables["post"])
	}
	p.maps = codeMaps(tables["cmap"])
	return p
}

func (t *trueType) glyph(index int) []byte {
	if index < 0 || index >= t.count {
		return nil
	}
	from, to := 0, 0
	if t.long {
		from, to = u32(t.places, 4*index), u32(t.places, 4*index+4)
	} else {
		from, to = 2*u16(t.places, 2*index), 2*u16(t.places, 2*index+2)
	}
	if from >= to || from >= len(t.outlines) {
		return nil
	}
	return t.outlines[from:min(to, len(t.outlines))]
}

func (t *trueType) box(r *run, index int) (rect, error) {
	points := nowhere
	t.points(r, index, identity, 0, func(p corner) { points = points.with(p.point) })
	if points.empty() {
		return nowhere, nil
	}
	// Programs move a glyph to where the table of metrics says that it starts, if that isn't where its header says.
	_, bearing := t.measures(index)
	moved := float64(bearing - i16(t.glyph(index), 2))
	points.x0, points.x1 = min(points.x0, points.x0+moved), max(points.x1, points.x1+moved)
	return rect{points.x0 / t.unit, points.y0 / t.unit, points.x1 / t.unit, points.y1 / t.unit}, nil
}

// measures returns the width of a glyph and where it starts. For one that the table lacks, it starts where its header
// says.
func (t *trueType) measures(index int) (width, bearing int) {
	if t.measured > 0 {
		width = u16(t.metrics, 4*min(index, t.measured-1))
	}
	switch {
	case index < t.measured:
		return width, i16(t.metrics, 4*index+2)
	case 4*t.measured+2*(index-t.measured)+2 <= len(t.metrics):
		return width, i16(t.metrics, 4*t.measured+2*(index-t.measured))
	case len(t.glyph(index)) == 0:
		return width, 0
	}
	return width, i16(t.glyph(index), 2)
}

func (t *trueType) shape(r *run, index int, to func(...float64)) error {
	some := false
	t.points(r, index, identity, 0, func(p corner) {
		some = true
		to(p.x/t.unit, p.y/t.unit, one(p.on), one(p.last))
	})
	if some {
		_, bearing := t.measures(index)
		to(float64(bearing-i16(t.glyph(index), 2)) / t.unit)
	}
	return nil
}

func one(yes bool) float64 {
	if yes {
		return 1
	}
	return 0
}

// points calls each for all points of the outline. The header has a box too, but that can be wrong.
func (t *trueType) points(r *run, index int, at matrix, depth int, each func(corner)) {
	data := t.glyph(index)
	if len(data) == 0 {
		return
	}
	r.spend(20)
	contours := i16(data, 0)
	if contours < 0 {
		t.parts(r, data, at, depth, each)
		return
	}
	if contours == 0 {
		return
	}
	last := u16(data, 10+2*(contours-1))
	ends := map[int]bool{}
	for i := range contours {
		ends[u16(data, 10+2*i)] = true
	}
	next := 10 + 2*contours
	next += 2 + u16(data, next)
	r.spend(last)
	flags := make([]byte, 0, last+1)
	for len(flags) <= last {
		flag := data[next]
		next++
		flags = append(flags, flag)
		if flag&8 != 0 {
			for range data[next] {
				flags = append(flags, flag)
			}
			next++
		}
	}
	flags = flags[:last+1]
	coordinates := func(short, same byte) []float64 {
		values, value := make([]float64, len(flags)), 0
		for i, flag := range flags {
			switch {
			case flag&short != 0:
				step := int(data[next])
				next++
				if flag&same == 0 {
					step = -step
				}
				value += step
			case flag&same == 0:
				value += i16(data, next)
				next += 2
			}
			values[i] = float64(value)
		}
		return values
	}
	x := coordinates(2, 16)
	y := coordinates(4, 32)
	for i := range x {
		each(corner{at.apply(point{x[i], y[i]}), flags[i]&1 != 0, ends[i]})
	}
}

func (t *trueType) parts(r *run, data []byte, at matrix, depth int, each func(corner)) {
	if depth > 6 {
		damaged()
	}
	scale := func(at int) float64 { return float64(int16(binary.BigEndian.Uint16(data[at:]))) / (1 << 14) }
	for next := 10; ; {
		flags, index := u16(data, next), u16(data, next+2)
		next += 4
		move := identity
		if flags&1 != 0 {
			move[4], move[5] = float64(i16(data, next)), float64(i16(data, next+2))
			next += 4
		} else {
			move[4], move[5] = float64(int8(data[next])), float64(int8(data[next+1]))
			next += 2
		}
		if flags&2 == 0 {
			// The place is given by two points that have to meet.
			damaged()
		}
		switch {
		case flags&8 != 0:
			move[0], move[3] = scale(next), scale(next)
			next += 2
		case flags&0x40 != 0:
			move[0], move[3] = scale(next), scale(next+2)
			next += 4
		case flags&0x80 != 0:
			move[0], move[1], move[2], move[3] = scale(next), scale(next+2), scale(next+4), scale(next+6)
			next += 8
		}
		t.points(r, index, move.then(at), depth+1, each)
		if flags&0x20 == 0 {
			return
		}
	}
}

// codeMap is a table that leads from characters to glyphs.
type codeMap struct {
	platform, encoding int
	data               []byte
}

func (m codeMap) symbols() bool { return m.platform == 3 && m.encoding == 0 }

func codeMaps(data []byte) (maps []codeMap) {
	if len(data) < 4 {
		return nil
	}
	for i := range min(u16(data, 2), 50) {
		if len(data) < 12+8*i {
			break
		}
		entry := data[4+8*i:]
		if from := u32(entry, 4); from < len(data) {
			maps = append(maps, codeMap{u16(entry, 0), u16(entry, 2), data[from:]})
		}
	}
	return maps
}

func (m codeMap) glyph(r *run, code int) (index int) {
	var err error
	defer func() {
		if err != nil {
			index = 0
		}
	}()
	defer r.endsIn(&err)
	switch u16(m.data, 0) {
	case 0:
		if code < 256 {
			return int(m.data[6+code])
		}
	case 4:
		if code > 0xffff {
			return 0
		}
		count := u16(m.data, 6) / 2
		ends, starts := m.data[14:], m.data[16+2*count:]
		steps, ranges := m.data[16+4*count:], m.data[16+6*count:]
		r.spend(1 + count/4)
		for i := range count {
			start := u16(starts, 2*i)
			if code > u16(ends, 2*i) || code < start {
				continue
			}
			index := code
			if offset := u16(ranges, 2*i); offset != 0 {
				if index = u16(ranges, 2*i+offset+2*(code-start)); index == 0 {
					return 0
				}
			}
			return (index + u16(steps, 2*i)) & 0xffff
		}
	case 6:
		if i := code - u16(m.data, 6); i >= 0 && i < u16(m.data, 8) {
			return u16(m.data, 10+2*i)
		}
	case 12:
		r.spend(1 + min(u32(m.data, 12), len(m.data)/12)/4)
		for i := range u32(m.data, 12) {
			group := m.data[16+12*i:]
			if first := u32(group, 0); code >= first && code <= u32(group, 4) {
				return u32(group, 8) + code - first
			}
		}
	}
	return 0
}

// postNames reads the names of the glyphs that aren't among those every Macintosh font has.
func postNames(data []byte) map[string]int {
	if len(data) < 34 || u32(data, 0) != 0x20000 {
		return nil
	}
	count := u16(data, 32)
	names, at := []string{}, 34+2*count
	for at < len(data) {
		end := at + 1 + int(data[at])
		if end > len(data) {
			break
		}
		names = append(names, string(data[at+1:end]))
		at = end
	}
	byName := map[string]int{}
	for i := range count {
		if 36+2*i > len(data) {
			break
		}
		if own := u16(data, 34+2*i) - 258; own >= 0 && own < len(names) {
			byName[names[own]] = i
		}
	}
	return byName
}
