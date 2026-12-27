package redact

import (
	"bytes"
	"errors"
	"slices"
)

var errOutline = errors.New("a font with a glyph that isn't shown")

// onlyHas fails when a program has the outline of another glyph than these and their parts, or something else that
// could be from one. codes are those of a simple font, in the order of the glyphs.
func (p *program) onlyHas(r *run, glyphs map[int]bool, codes []byte) (err error) {
	defer r.endsIn(&err)
	switch {
	case p.trueType != nil:
		return p.trueType.onlyHas(r, glyphs, codes)
	case p.cff != nil:
		return p.cff.onlyHas(r, glyphs, p.byCID == nil)
	}
	return p.type1.onlyHas(r, glyphs)
}

func (t *trueType) onlyHas(r *run, glyphs map[int]bool, codes []byte) error {
	for name := range t.tables {
		if !slices.Contains([]string{"cmap", "cvt ", "fpgm", "glyf", "head", "hhea", "hmtx", "loca", "maxp", "prep"}, name) {
			return errors.New("a font with a table that no page needs")
		}
	}
	parts := map[int]bool{}
	var add func(index int)
	add = func(index int) {
		t.eachPart(r, t.glyph(index), func(_, part int) {
			if !glyphs[part] && !parts[part] {
				parts[part] = true
				add(part)
			}
		})
	}
	for index := range glyphs {
		add(index)
	}
	size, before := 0, []byte(nil)
	for index := range t.count {
		data := t.glyph(index)
		size += len(data)
		switch {
		case parts[index]:
			sum := t.sum(r, index, 0)
			if bytes.Compare(before, sum) > 0 {
				return errors.New("a font whose parts of glyphs have an order")
			}
			before = sum
		case !glyphs[index] && len(data) > 0:
			return errOutline
		}
	}
	if len(t.outlines) > size+4 || t.count > len(glyphs)+len(parts)+1 {
		return errOutline
	}
	if codes == nil && t.tables["cmap"] != nil || codes != nil && !bytes.Equal(t.tables["cmap"], codeTable(codes)) {
		return errors.New("a font with a table of other codes")
	}
	return nil
}

func (f *cffFont) onlyHas(r *run, glyphs map[int]bool, named bool) error {
	accents := map[int]bool{}
	if named {
		for index := range glyphs {
			for _, part := range f.partsOf(r, index) {
				accents[part] = true
			}
		}
	}
	for index := range f.glyphs {
		if !glyphs[index] && !accents[index] && !bytes.Equal(f.glyphs[index], []byte{endChar}) {
			return errOutline
		}
	}
	if len(f.global) > 0 || slices.ContainsFunc(f.local, func(list [][]byte) bool { return len(list) > 0 }) {
		return errors.New("a font with programs that glyphs share")
	}
	return nil
}

func (f *cffFont) partsOf(r *run, index int) (parts []int) {
	o := &outliner{run: r}
	if err := o.draw(f.plain(r, index), nil, nil); err != nil {
		damaged()
	}
	if o.accents != nil {
		for _, code := range o.accents[2:4] {
			if part, ok := accentOf(f.names, int(code)); ok {
				parts = append(parts, part)
			}
		}
	}
	return parts
}

func (f *type1Font) onlyHas(r *run, glyphs map[int]bool) error {
	allowed := map[int]bool{f.names[".notdef"]: true}
	needed := map[string]bool{}
	for index := range glyphs {
		o := &outliner{run: r, type1: true}
		if err := o.draw(f.glyphs[index], f.subrs, nil); err != nil {
			damaged()
		}
		if o.accents != nil {
			for _, code := range o.accents[2:4] {
				if part, ok := accentOf(f.names, int(code)); ok {
					allowed[part] = true
				}
			}
		}
	}
	for index := range f.glyphs {
		if !glyphs[index] && !allowed[index] {
			return errOutline
		}
		for _, s := range f.steps(r, index) {
			if s.hint != nil {
				needed[string(s.hint)] = true
			}
		}
	}
	for i, program := range f.subrs {
		if i >= sharedPrograms && !needed[string(program)] {
			return errors.New("a font with a program that no glyph needs")
		}
	}
	if len(f.steps(r, f.names[".notdef"])) > 4 {
		return errOutline
	}
	return nil
}
