package redact

import (
	"math"
	"slices"
	"unicode"
	"unicode/utf16"
)

// A space behind a removed word is placed where the word ended. It tells how wide the word was, so it goes too, and the
// move to it with it.

// spot is where a letter is on the page.
type spot struct {
	at, along    point // its middle, and the direction of its line
	height       float64
	kind         spotKind
	rtl          bool // a letter of a script that is read from right to left
	number, part int  // among all letters, and among the moves to a place
}

type spotKind byte

const (
	shownSpot  spotKind = iota // it stays
	blankSpot                  // a space that stays
	takenSpot                  // it was in an area
	unseenSpot                 // removed, since nobody could see it
)

// note remembers a letter. here and x are where it starts.
func (w *walker) note(number int, here matrix, x float64, use *fontUse, g glyph, kind spotKind) {
	across := w.st.size * w.st.stretch
	t := matrix{across, 0, 0, w.st.size, x, w.st.rise}.then(here).then(w.st.ctm)
	s := spot{height: math.Hypot(t[2], t[3]), kind: kind, number: number, part: w.parts}
	if length := math.Hypot(t[0], t[1]); length > 0 && s.height > 0 {
		s.at, s.along = t.apply(point{g.width / 2, 0.25}), point{t[0] / length, t[1] / length}
	}
	if kind == takenSpot {
		use.readMeaning(w.run)
		s.rtl = slices.ContainsFunc(utf16Runes(use.meaning[codeNumber(g.code)]), func(r rune) bool {
			return unicode.In(r, unicode.Hebrew, unicode.Arabic, unicode.Syriac, unicode.Thaana, unicode.Nko)
		})
	}
	if kind == shownSpot && w.blank(use, g) {
		s.kind = blankSpot
	}
	w.spots = append(w.spots, s)
}

// blank tells whether a glyph is a space that draws nothing.
func (w *walker) blank(use *fontUse, g glyph) bool {
	if use.type3 != nil || g.ink != inkNone && g.ink != inkOther {
		return false
	}
	named := g.length == 1 && (use.glyphNames[g.code[0]] == "space" || use.glyphNames[g.code[0]] == "nbspace")
	// Another font can stand in for one that isn't in the file, and it draws what the name says.
	if g.ink == inkOther && use.descendant == nil && !named {
		return false
	}
	use.readMeaning(w.run)
	text, known := use.meaning[codeNumber(g.code)]
	if !known {
		return named
	}
	runes := utf16Runes(text)
	return len(runes) > 0 && !slices.ContainsFunc(runes, func(r rune) bool { return !unicode.IsSpace(r) })
}

// utf16Runes reads what a table of meanings says.
func utf16Runes(text String) []rune {
	units := make([]uint16, len(text)/2)
	for i := range units {
		units[i] = uint16(text[2*i])<<8 | uint16(text[2*i+1])
	}
	return utf16.Decode(units)
}

// beside says how far b is from a, along the line of a and across it.
func (a spot) beside(b spot) (along, across float64) {
	x, y := b.at.x-a.at.x, b.at.y-a.at.y
	return x*a.along.x + y*a.along.y, y*a.along.x - x*a.along.y
}

// past is how far b is behind a removed letter a in the direction of reading, and whether it is on its line.
func (a spot) past(b spot) (float64, bool) {
	along, across := a.beside(b)
	if a.rtl {
		along = -along
	}
	return along, math.Abs(across) < 0.4*max(a.height, b.height)
}

// trailing returns the spaces that follow a removed letter on their line with nothing to see in between, and by whose
// width nothing that stays is placed.
func (r *run) trailing() map[int]bool {
	var taken []int
	for i, s := range r.spots {
		if s.kind == takenSpot {
			taken = append(taken, i)
		}
	}
	if len(taken) == 0 || r.unplaced {
		return nil
	}
	visible := map[int]float64{} // behind the removed letter, how far the next one to see is
	goes, far := map[int]bool{}, map[int]bool{}
	for _, s := range r.spots {
		if s.kind != blankSpot {
			continue
		}
		r.spend(1 + len(taken)/16)
		last, nearest := -1, math.Inf(1)
		for _, i := range taken {
			t := r.spots[i]
			if d, on := t.past(s); on && d > 0 && d < nearest && t.along.x*s.along.x+t.along.y*s.along.y > 0.999 {
				last, nearest = i, d
			}
		}
		if last < 0 {
			continue
		}
		next, known := visible[last]
		if !known {
			r.spend(1 + len(r.spots)/64)
			next = math.Inf(1)
			for _, v := range r.spots {
				if d, on := r.spots[last].past(v); v.kind == shownSpot && on && d > 0 {
					next = min(next, d)
				}
			}
			visible[last] = next
		}
		if next > nearest {
			goes[s.number] = true
			far[s.number] = next-nearest > 1.5*s.height
		}
	}
	// What is shown behind a space without a move of its own stands where the width of the space puts it.
	held := map[int]bool{}
	for i := len(r.spots) - 1; i >= 0; i-- {
		s := r.spots[i]
		if s.kind == blankSpot && held[s.part] && !far[s.number] {
			delete(goes, s.number)
		}
		if s.kind == shownSpot || s.kind == blankSpot && !goes[s.number] {
			held[s.part] = true
		}
	}
	return goes
}
