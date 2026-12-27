package redact

import (
	"math"
	"slices"
)

// textState is what BT starts anew.
type textState struct {
	on         bool
	line, here matrix
	gap        float64 // how far the next glyph has to be moved, for removed ones before it
	slack      float64 // how much further the next glyph may be, since a width isn't known
	lost       bool    // programs disagree about the place
}

const (
	// A glyph goes when more than this part of it is in an area. The first is for its outline, the second for its space,
	// which has a margin on both sides and overlaps with the one of a letter that is moved closer.
	mostCovered = 0.2
	mostSpace   = 0.25
	// An area for one line reaches a little into the next ones. What is only covered from above or below up to here can
	// still be read, so it says nothing about what was marked.
	edge0, edge1 = 0.25, 0.75
	mostEdges    = 0.3

	below, above = -0.2, 0.75 // of the letters of most fonts, in units of the size
)

func (w *walker) textOperator(op keyword, args []any, n []float64, raw []byte) (emitted bool) {
	t := &w.text
	move := func(x, y float64) {
		t.line = matrix{1, 0, 0, 1, x, y}.then(t.line)
		t.here, t.gap, t.slack = t.line, 0, 0
	}
	switch op {
	case "BT":
		if t.on {
			unsure("text inside of text")
		}
		*t = textState{on: true, line: identity, here: identity}
	case "ET":
		if !t.on {
			unsure("an end of text without a start")
		}
		*t = textState{}
	case "Tf":
		w.st.font, w.st.size = w.scope.font(args[0].(Name)), n[0]
	case "Tc":
		w.st.spacing = n[0]
	case "Tw":
		w.st.wordSpacing = n[0]
	case "Tz":
		w.st.stretch = n[0] / 100
	case "TL":
		w.st.leading = n[0]
	case "Ts":
		w.st.rise = n[0]
	case "Tr":
		w.st.mode = n[0]
	case "Td", "TD", "Tm", "T*":
		if !t.on {
			unsure("a place for text outside of text")
		}
		switch op {
		case "TD":
			w.st.leading = -n[1]
			move(n[0], n[1])
		case "Td":
			move(n[0], n[1])
		case "T*":
			move(0, -w.st.leading)
		case "Tm":
			t.line, t.here, t.gap, t.slack, t.lost = matrix(n), matrix(n), 0, 0, false
		}
	case "Tj":
		return w.show(Array{args[0]}, nil, raw)
	case "TJ":
		return w.show(args[0].(Array), nil, raw)
	case "'":
		move(0, -w.st.leading)
		return w.show(Array{args[0]}, []byte("T*"), raw)
	case `"`:
		w.st.wordSpacing, w.st.spacing = n[0], n[1]
		move(0, -w.st.leading)
		first := append(appendNumber(nil, n[0], 6), " Tw "...)
		first = append(appendNumber(first, n[1], 6), " Tc T*"...)
		return w.show(Array{args[2]}, first, raw)
	}
	return false
}

// show goes through the glyphs of one operator. Those in an area are left out, and the next one is moved to where it
// was. first is what the operator does besides showing text.
func (w *walker) show(parts Array, first, raw []byte) (emitted bool) {
	t, use := &w.text, w.st.font
	if !t.on || use == nil {
		unsure("text without a place or a font")
	}
	if t.lost {
		unsure("text whose place depends on the program")
	}
	if use.vertical {
		unsure("text from top to bottom")
	}
	across := w.st.size * w.st.stretch
	place := w.placed(t.here)
	var (
		out     Array
		gap     = t.gap
		x       float64
		removed = false
		gone    = nowhere
	)
	put := func(code []byte) {
		if gap != 0 {
			if across == 0 {
				unsure("removed text in front of text without a size")
			}
			out = append(out, -gap*1000/across)
			gap = 0
		}
		if last := len(out) - 1; last >= 0 {
			if text, ok := out[last].(String); ok {
				out[last] = append(text, code...)
				return
			}
		}
		out = append(out, append(String{}, code...))
	}
	for _, part := range parts {
		switch part := part.(type) {
		case float64:
			x -= part / 1000 * across
			gap -= part / 1000 * across
		case String:
			w.spend(len(part) + 1)
			for len(part) > 0 {
				g := use.next(w.run, part)
				advance := g.width*across + w.st.spacing*w.st.stretch
				if g.space {
					advance += w.st.wordSpacing * w.st.stretch
				}
				in := w.covers(place, x, t.slack, use, g)
				for _, m := range w.marked {
					m.glyphs++
				}
				code := part[:g.length]
				part = part[g.length:]
				if in {
					if g.stretches() || use.letters(w.run, g) > 3 && g.box.x1-g.box.x0 > 1.5 {
						unsure("one glyph for a whole word in an area")
					}
					if w.st.mode >= 4 {
						unsure("letters that clip in an area")
					}
					if w.st.fillOdd || w.st.strokeOdd {
						unsure("text with a pattern in an area")
					}
					if use.unnamed {
						unsure("text in an area with a font that has no name")
					}
					if use.letters(w.run, g) > 3 {
						// Nothing else may keep the table with the word.
						w.replace(use.dict["ToUnicode"])
					}
					removed, use.cut = true, true
					gap += advance
					gone = gone.union(w.onPage(t.here, x, g))
				} else {
					put(code)
					use.codes[string(code)] = true
				}
				x += advance
				t.slack += g.slack * math.Abs(across)
			}
		default:
			unsure("text with the wrong operands")
		}
	}
	moved := t.gap != 0
	t.here = matrix{1, 0, 0, 1, x, 0}.then(t.here)
	if removed {
		w.touched()
		w.took(gone)
	}
	if !removed && (!moved || len(out) == 0) {
		// A gap that is still open stays for the next glyph.
		if first == nil && moved {
			t.gap = gap
			return true
		}
		return false
	}
	if first != nil {
		w.emit(first)
	}
	t.gap = gap
	if len(out) > 0 {
		w.emit(append(appendValue(nil, out), " TJ"...))
	}
	return true
}

// placed returns the areas as they are for the text, where the next glyph starts at the origin.
func (w *walker) placed(here matrix) []mark {
	t := matrix{1, 0, 0, 1, 0, w.st.rise}.then(here).then(w.st.ctm)
	marks := make([]mark, len(w.marks))
	w.spend(len(marks))
	for i, m := range w.marks {
		marks[i] = m.in(t)
	}
	return marks
}

func (w *walker) onPage(here matrix, x float64, g glyph) rect {
	size, across := w.st.size, w.st.size*w.st.stretch
	t := matrix{across, 0, 0, size, x, w.st.rise}.then(here).then(w.st.ctm)
	box := t.box(g.body())
	if g.ink == inkKnown {
		box = box.union(t.box(g.box))
	}
	return box
}

// covers decides about one glyph. It looks at the space of the letter as well as at its real outline, since the one
// can lie about the other.
func (w *walker) covers(marks []mark, x, slack float64, use *fontUse, g glyph) bool {
	size, across := w.st.size, w.st.size*w.st.stretch
	w.spend(len(marks))
	letters := 0.0
	var bodyIn coverage
	inkIn := make([]coverage, len(g.inks))
	for _, m := range marks {
		// In units of the size of the font, the letter starts at the origin.
		m = m.in(matrix{across, 0, 0, size, x, 0})
		far := g.reach()
		if slack > 0 || g.slack > 0 {
			// The unknown widths before it can push the glyph on.
			reach := far
			if across != 0 {
				reach.x1 += slack / math.Abs(across)
			}
			if !m.shrunk(touch).misses(reach.corners()) && len(m.shrunk(touch).cut(reach.corners())) > 0 {
				unsure("text near an area with an unknown width")
			}
			continue
		}
		if m.misses(far.corners()) {
			continue
		}
		if letters == 0 {
			letters = float64(max(use.letters(w.run, g), 1))
			if g.stretches() {
				letters = math.Inf(1)
			}
		}
		bodyIn.add(m, g.body())
		switch {
		case g.ink == inkKnown:
			for i, box := range g.inks {
				inkIn[i].add(m, box)
			}
		case g.ink == inkUnknown && !bodyIn.enough(mostSpace/letters) && len(m.shrunk(touch).cut(far.corners())) > 0:
			unsure("text near an area with a font that can't be read")
		}
	}
	return letters > 0 && (bodyIn.enough(mostSpace/letters) ||
		slices.ContainsFunc(inkIn, func(c coverage) bool { return c.enough(mostCovered / letters) }))
}

// coverage adds up how much of a box the areas cover.
type coverage struct {
	edges, inner float64
	middle       bool
}

func (c *coverage) add(m mark, box rect) {
	// A dash and a dot have no height or width to measure.
	if box.x1-box.x0 < 0.02 {
		box.x0, box.x1 = box.x0-0.01, box.x1+0.01
	}
	if box.y1-box.y0 < 0.02 {
		box.y0, box.y1 = box.y0-0.01, box.y1+0.01
	}
	shape := m.cut(box.corners())
	part := polygonArea(shape) / ((box.x1 - box.x0) * (box.y1 - box.y0))
	if part <= 0 {
		return
	}
	c.middle = c.middle || m.has(point{(box.x0 + box.x1) / 2, (box.y0 + box.y1) / 2})
	covered := bounds(shape)
	height := box.y1 - box.y0
	if covered.y1 <= box.y0+edge0*height || covered.y0 >= box.y0+edge1*height {
		c.edges += part
	} else {
		c.inner += part
	}
}

func (c coverage) enough(limit float64) bool {
	return c.middle || c.inner > limit || c.inner+c.edges > max(limit, mostEdges)
}
