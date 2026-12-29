package redact

import (
	"bytes"
	"errors"
	"slices"
)

// cmap tells how the codes of a composite font are split and which glyph they stand for.
type cmap struct {
	identity bool // two bytes that are the glyph
	vertical bool
	spaces   []codeRange
	ranges   []codeRange
}

type codeRange struct {
	length     int
	from, to   int
	glyph      int
	low, upper [4]byte
}

var errMap = errors.New("a damaged character map")

// next returns a length of 0 when no code fits.
func (c *cmap) next(r *run, text []byte) (length, glyph int) {
	if c.identity {
		if len(text) < 2 {
			return 0, 0
		}
		return 2, int(text[0])<<8 | int(text[1])
	}
	code := 0
	for length = 1; length <= min(4, len(text)); length++ {
		code = code<<8 | int(text[length-1])
		r.spend(1)
		fits := slices.ContainsFunc(c.spaces, func(s codeRange) bool {
			if s.length != length {
				return false
			}
			for i := range length {
				if text[i] < s.low[i] || text[i] > s.upper[i] {
					return false
				}
			}
			return true
		})
		if !fits {
			continue
		}
		r.spend(len(c.ranges))
		// A later entry replaces an earlier one.
		for _, found := range slices.Backward(c.ranges) {
			if found.length == length && code >= found.from && code <= found.to {
				return length, found.glyph + code - found.from
			}
		}
		return length, 0
	}
	return 0, 0
}

// ambiguous says whether two codes can have the same number, such as <20> and <0020>.
func (c *cmap) ambiguous() bool {
	var lengths [5]bool
	for _, s := range c.spaces {
		lengths[s.length] = true
	}
	return slices.ContainsFunc(c.spaces, func(s codeRange) bool {
		return slices.ContainsFunc([]int{1, 2, 3}, func(n int) bool { return lengths[n] && n < s.length && s.from < 1<<(8*n) })
	})
}

// sections calls each with the operands of every section of a map, such as those from beginbfchar to endbfchar.
func (r *run) sections(data []byte, each func(kind keyword, list []any) error) error {
	l := &lexer{src: data}
	var list []any
	for {
		start := l.at
		value, ok, err := l.next(0)
		if err != nil {
			if l.at = start; !l.definitions() {
				return errMap
			}
			continue
		}
		if !ok {
			return nil
		}
		r.spend(1)
		op, isOperator := value.(keyword)
		if !isOperator {
			list = append(list, value)
			continue
		}
		if err := each(op, list); err != nil {
			return err
		}
		list = list[:0]
	}
}

// definitions goes over << /Registry (Adobe) def /Supplement 0 def >>, which Acrobat writes in place of a dictionary.
// Nothing else may be in there, since a def holds for the whole map.
func (l *lexer) definitions() bool {
	l.skipSpace()
	if !bytes.HasPrefix(l.src[l.at:], []byte("<<")) {
		return false
	}
	l.at += 2
	for {
		if l.skipSpace(); bytes.HasPrefix(l.src[l.at:], []byte(">>")) {
			l.at += 2
			return true
		}
		var entry [3]any
		for i := range entry {
			var err error
			if entry[i], _, err = l.next(1); err != nil {
				return false
			}
		}
		allowed := false
		switch entry[0] {
		case Name("Registry"), Name("Ordering"):
			_, allowed = entry[1].(String)
		case Name("Supplement"):
			_, allowed = entry[1].(float64)
		}
		if !allowed || entry[2] != keyword("def") {
			return false
		}
	}
}

func newRange(from, to any) (codeRange, bool) {
	a, ok := from.(String)
	b, okTo := to.(String)
	if !ok || !okTo || len(a) != len(b) || len(a) == 0 || len(a) > 4 {
		return codeRange{}, false
	}
	found := codeRange{length: len(a), from: codeNumber(string(a)), to: codeNumber(string(b))}
	copy(found.low[:], a)
	copy(found.upper[:], b)
	return found, found.from <= found.to
}

func (r *run) characterMap(value any, depth int) (*cmap, error) {
	stream, ok := get[*Stream](r, value)
	if !ok || depth > 3 {
		return nil, errMap
	}
	data, ok := r.unpacked(value, maxOther)
	if !ok {
		return nil, errMap
	}
	c := &cmap{vertical: r.number(stream.Dict["WMode"], 0) != 0}
	if base := r.get(stream.Dict["UseCMap"]); base != nil {
		if _, named := base.(Name); named {
			return nil, errMap
		}
		inner, err := r.characterMap(stream.Dict["UseCMap"], depth+1)
		if err != nil {
			return nil, err
		}
		c.spaces, c.ranges = slices.Clone(inner.spaces), slices.Clone(inner.ranges)
	}
	err := r.sections(data, func(kind keyword, list []any) error {
		step := 3
		switch kind {
		case "endcodespacerange", "endcidchar":
			step = 2
		case "endcidrange":
		case "usecmap":
			if r.get(stream.Dict["UseCMap"]) == nil {
				return errMap
			}
			return nil
		case "def":
			if len(list) == 2 && list[0] == Name("WMode") {
				c.vertical = list[1] != 0.0
			}
			return nil
		default:
			return nil
		}
		if len(list)%step != 0 {
			return errMap
		}
		for entry := range slices.Chunk(list, step) {
			end := entry[1]
			if kind == "endcidchar" {
				end = entry[0]
			}
			found, ok := newRange(entry[0], end)
			if !ok {
				return errMap
			}
			if kind == "endcodespacerange" {
				c.spaces = append(c.spaces, found)
				continue
			}
			glyph, ok := entry[step-1].(float64)
			if !ok || glyph < 0 || glyph > 65535 {
				return errMap
			}
			found.glyph = int(glyph)
			c.ranges = append(c.ranges, found)
		}
		return nil
	})
	if err != nil || len(c.spaces) == 0 {
		return nil, errMap
	}
	return c, nil
}

// meanings reads a ToUnicode map.
func (r *run) meanings(data []byte) (map[int]String, bool) {
	found := map[int]String{}
	err := r.sections(data, func(kind keyword, list []any) error {
		if kind != "endbfchar" && kind != "endbfrange" {
			if kind == "usecmap" {
				return errMap
			}
			return nil
		}
		step := 2
		if kind == "endbfrange" {
			step = 3
		}
		if len(list)%step != 0 {
			return errMap
		}
		for entry := range slices.Chunk(list, step) {
			codes, ok := newRange(entry[0], entry[step-2])
			if !ok || codes.to-codes.from > 65535 {
				return errMap
			}
			if r.spend(8 * (codes.to - codes.from)); len(found) > 300_000 {
				return errMap
			}
			switch to := entry[step-1].(type) {
			case String:
				if len(to) == 0 {
					continue
				}
				for i := range codes.to - codes.from + 1 {
					next := bytes.Clone(to)
					for at, carry := len(next)-1, i; at >= 0 && carry > 0; at-- {
						carry += int(next[at])
						next[at] = byte(carry)
						carry >>= 8
					}
					found[codes.from+i] = next
				}
			case Array:
				for i, text := range to {
					if text, ok := text.(String); ok && codes.from+i <= codes.to {
						found[codes.from+i] = text
					}
				}
			default:
				return errMap
			}
		}
		return nil
	})
	return found, err == nil
}
