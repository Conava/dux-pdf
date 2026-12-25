package text

import (
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/Conava/dux-pdf/core/internal/engine"
)

// hyphenMark is what PDFium reads for a hyphen at the end of a line. It adds no line break after it.
const hyphenMark = 0x02

// box is left, bottom, right, top in the frame of one writing direction, in which lines run to the right
// with their top upwards.
type box [4]float64

// u and v are in the frame of text written turns quarter turns clockwise.
func toFrame(turns uint8, x, y float64) (u, v float64) {
	switch turns {
	case 1:
		return -y, x
	case 2:
		return -x, -y
	case 3:
		return y, -x
	}
	return x, y
}

func fromFrame(turns uint8, u, v float64) (x, y float64) {
	switch turns {
	case 1:
		return v, -u
	case 2:
		return -u, -v
	case 3:
		return -v, u
	}
	return u, v
}

// The break behind a line belongs to it.
type line struct {
	start, end int
	turns      uint8
	box        box
	boxed      bool
}

type pageIndex struct {
	runes []rune
	boxes []box // each in its line's frame, all zero for a character without one
	lines []line
}

func newPageIndex(t engine.PageText) *pageIndex {
	p := &pageIndex{runes: t.Runes, boxes: make([]box, len(t.Runes))}
	current := line{}
	var last box
	finish := func(end int) {
		if end > current.start {
			current.end = end
			p.lines = append(p.lines, current)
		}
		current = line{start: end}
	}
	for i, r := range t.Runes {
		if b := t.Boxes[i]; b[2] > b[0] && b[3] > b[1] {
			turns := t.Turns[i]
			framed := frameBox(turns, b)
			if current.boxed && (turns != current.turns || leavesLine(current.box, last, framed)) {
				finish(i)
			}
			if !current.boxed {
				current.turns, current.box, current.boxed = turns, framed, true
			}
			current.box = union(current.box, framed)
			p.boxes[i], last = framed, framed
		}
		if r == '\n' || r == hyphenMark {
			finish(i + 1)
		}
	}
	finish(len(t.Runes))
	return p
}

// The character is above or below the line, or it went far back.
func leavesLine(of, last, next box) bool {
	middle, lineMiddle := (next[1]+next[3])/2, (of[1]+of[3])/2
	if (middle < of[1] || middle > of[3]) && (lineMiddle < next[1] || lineMiddle > next[3]) {
		return true
	}
	return next[2] < last[0]-2*(of[3]-of[1])
}

func frameBox(turns uint8, b [4]float64) box {
	u1, v1 := toFrame(turns, b[0], b[1])
	u2, v2 := toFrame(turns, b[2], b[3])
	return box{math.Min(u1, u2), math.Min(v1, v2), math.Max(u1, u2), math.Max(v1, v2)}
}

func union(a, b box) box {
	return box{math.Min(a[0], b[0]), math.Min(a[1], b[1]), math.Max(a[2], b[2]), math.Max(a[3], b[3])}
}

// The nearest line counts if none is at the point. A page without text gives -1.
func (p *pageIndex) lineAt(x, y float64) int {
	best, bestScore := -1, math.Inf(1)
	for i, l := range p.lines {
		if !l.boxed {
			continue
		}
		u, v := toFrame(l.turns, x, y)
		beside := math.Max(0, math.Max(l.box[0]-u, u-l.box[2]))
		away := math.Max(0, math.Max(l.box[1]-v, v-l.box[3]))
		// The line at the pointer's height wins over a nearer one above or below it.
		if score := beside + 40*away; score < bestScore {
			best, bestScore = i, score
		}
	}
	return best
}

func (p *pageIndex) nearest(l line, x, y float64) (index int, past bool) {
	u, _ := toFrame(l.turns, x, y)
	index, distance := l.start, math.Inf(1)
	for i := l.start; i < l.end; i++ {
		b := p.boxes[i]
		if b == (box{}) {
			continue
		}
		if d := math.Abs(u - (b[0]+b[2])/2); d < distance {
			index, distance = i, d
		}
	}
	past = u > (p.boxes[index][0]+p.boxes[index][2])/2
	if rightToLeft(p.runes[index]) {
		past = !past
	}
	return index, past
}

func rightToLeft(r rune) bool {
	return unicode.In(r, unicode.Hebrew, unicode.Arabic, unicode.Syriac, unicode.Thaana, unicode.Nko)
}

// For characters the span is empty and only gives the place.
func (p *pageIndex) span(x, y float64, unit Unit) (start, end int) {
	at := p.lineAt(x, y)
	if at < 0 {
		return 0, 0
	}
	l := p.lines[at]
	if unit == Line {
		end = l.end
		for end > l.start && (p.runes[end-1] == '\n' || p.runes[end-1] == '\r') {
			end--
		}
		// The rest of a broken word is on the next line, so the mark itself ends this one.
		return l.start, end
	}
	i, past := p.nearest(l, x, y)
	if unit == Word {
		return p.word(i)
	}
	if past {
		i++
	}
	return i, i
}

func (p *pageIndex) word(i int) (start, end int) {
	if !p.inWord(i) {
		return i, i + 1
	}
	start, end = i, i+1
	if unspaced(p.runes[i]) {
		return start, end
	}
	for start > 0 && p.inWord(start-1) && !unspaced(p.runes[start-1]) {
		start--
	}
	for end < len(p.runes) && p.inWord(end) && !unspaced(p.runes[end]) {
		end++
	}
	return start, end
}

func (p *pageIndex) inWord(i int) bool {
	switch r := p.runes[i]; r {
	case hyphenMark, '\u00ad', '_':
		return true
	case '\'', '’':
		return i > 0 && i+1 < len(p.runes) && unicode.IsLetter(p.runes[i-1]) && unicode.IsLetter(p.runes[i+1])
	default:
		return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
	}
}

// These scripts put no spaces between words, so each character counts as one.
func unspaced(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai)
}

func (p *pageIndex) quads(start, end int) [][8]float64 {
	var quads [][8]float64
	first, _ := slices.BinarySearchFunc(p.lines, start+1, func(l line, at int) int { return l.end - at })
	for _, l := range p.lines[first:] {
		if l.start >= end {
			break
		}
		var area box
		found := false
		for i := max(start, l.start); i < min(end, l.end); i++ {
			switch {
			case p.boxes[i] == (box{}):
			case !found:
				area, found = p.boxes[i], true
			default:
				area = union(area, p.boxes[i])
			}
		}
		if !found {
			continue
		}
		var quad [8]float64
		for corner, at := range [4][2]float64{{area[0], area[3]}, {area[2], area[3]}, {area[0], area[1]}, {area[2], area[1]}} {
			quad[2*corner], quad[2*corner+1] = fromFrame(l.turns, at[0], at[1])
		}
		quads = append(quads, quad)
	}
	return quads
}

// What stands around runes[from:to] still decides how a line end is read. keepHyphens takes every hyphen at a line end
// for a real one.
func readable(runes []rune, from, to int, keepHyphens bool, emit func(r rune, at int)) {
	for i := from; i < to; i++ {
		switch r := runes[i]; {
		case r == hyphenMark:
			if keepHyphens || realHyphen(shown(runes, i, -1), shown(runes, i, 1)) {
				emit('-', i)
			}
		case unicode.IsSpace(r):
			first, end := i, i
			for first > 0 && unicode.IsSpace(runes[first-1]) {
				first--
			}
			wraps := false
			for ; end < len(runes) && unicode.IsSpace(runes[end]); end++ {
				wraps = wraps || runes[end] == '\n' || runes[end] == '\r'
			}
			// Chinese and Japanese put no space where a line wraps.
			if !wraps || !joinsUnspaced(shown(runes, first, -1), shown(runes, end-1, 1)) {
				for j := i; j < min(end, to); j++ {
					emit(runes[j], j)
				}
			}
			i = end - 1
		case !skipped(r):
			emit(r, i)
		}
	}
}

// shown is the next rune from i in the direction of step that isn't an empty place, or 0.
func shown(runes []rune, i, step int) rune {
	for i += step; i >= 0 && i < len(runes); i += step {
		if runes[i] != 0 {
			return runes[i]
		}
	}
	return 0
}

// PDFium marks "Baden-" before "Württemberg" and a broken word alike. A lowercase compound such as "well-known" is
// still joined.
func realHyphen(before, after rune) bool {
	return unicode.IsLower(before) && unicode.IsUpper(after)
}

func joinsUnspaced(before, after rune) bool {
	wraps := func(r rune) bool { return r == 'ー' || unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) }
	return wraps(before) && wraps(after)
}

func plain(runes []rune, from, to int) string {
	var b strings.Builder
	readable(runes, from, to, false, func(r rune, _ int) {
		if r == '\n' || r == '\t' || !skipped(r) {
			b.WriteRune(r)
		}
	})
	return b.String()
}

// Controls, soft hyphens and what stands for an unreadable character never show.
func skipped(r rune) bool {
	return unicode.IsControl(r) || r == '\u00ad' || r == '\ufffe' || r == '\uffff'
}
