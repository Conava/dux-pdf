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
	split      bool    // something else was in between, so the next glyph needs a place of its own
	clips      bool    // some letters are for a clip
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
		w.parts++
	case "ET":
		if !t.on {
			unsure("an end of text without a start")
		}
		if t.clips {
			w.st.shapes = append(slices.Clip(w.st.shapes), &shape{unknown: true, box: all})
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
		w.parts++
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
		w.show(Array{args[0]}, raw)
		return true
	case "TJ":
		w.show(args[0].(Array), raw)
		return true
	case "'":
		move(0, -w.st.leading)
		w.parts++
		w.nextLine(args[0])
		return true
	case `"`:
		w.st.wordSpacing, w.st.spacing = n[0], n[1]
		move(0, -w.st.leading)
		w.parts++
		w.step(piece{raw: append(appendNumber(nil, n[0], 6), " Tw"...), kind: isSetting, needs: setsWords})
		w.step(piece{raw: append(appendNumber(nil, n[1], 6), " Tc"...), kind: isSetting, needs: setsSpacing})
		w.nextLine(args[2])
		return true
	}
	return false
}

func (w *walker) nextLine(text any) {
	w.step(piece{raw: []byte("T*"), kind: isMove})
	w.show(Array{text}, append(appendValue(nil, text), " Tj"...))
}

// show goes through the glyphs of one operator. Those in an area are left out, and the next one is moved to where it
// was.
func (w *walker) show(parts Array, raw []byte) {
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
		first   float64
		x       float64
		removed = false
		gone    = nowhere
		start   float64 // of the first glyph that stays
		before  bool    // something in front of it is removed
		shown   = nowhere
	)
	put := func(code []byte) {
		if len(out) == 0 {
			start, first, before, gap = x, gap, removed, 0
		} else if gap != 0 {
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
				number := w.glyphs
				w.glyphs++
				in := w.covers(place, x, t.slack, use, g)
				noted := func(kind spotKind) {
					if len(w.marks) > 0 {
						w.unplaced = w.unplaced || g.slack > 0 || t.slack > 0
						w.note(number, t.here, x, use, g, kind)
					}
				}
				for _, m := range w.marked {
					m.glyphs++
				}
				code := part[:g.length]
				part = part[g.length:]
				box := all
				if !in && (w.st.reaches || len(w.st.uses) > 0) {
					box = w.onPage(t.here, x, g)
				}
				if !in && w.drop[number] && w.st.mode < 4 && !use.unnamed {
					removed, use.cut = true, true
					gap += advance
				} else if !in && w.st.reaches && w.st.mode < 4 && !use.unnamed && w.goesUnseen(box) {
					noted(unseenSpot)
					w.unseen = withPlace(w.unseen, box)
					removed, use.cut = true, true
					gap += advance
				} else if in {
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
					noted(takenSpot)
					removed, use.cut = true, true
					gap += advance
					gone = gone.union(w.onPage(t.here, x, g))
				} else {
					noted(shownSpot)
					put(code)
					shown = shown.union(w.around(use, box, g))
					use.codes[string(code)] = true
				}
				x += advance
				t.slack += g.slack * math.Abs(across)
			}
		default:
			unsure("text with the wrong operands")
		}
	}
	here := matrix{1, 0, 0, 1, start, 0}.then(t.here)
	moved := first != 0 || gap != 0 || t.split
	t.here = matrix{1, 0, 0, 1, x, 0}.then(t.here)
	t.gap = gap
	if removed {
		w.took(gone)
		w.tookText(gone, t.here)
	}
	if before || removed && len(out) == 0 {
		w.touched()
	}
	if len(out) == 0 {
		w.step(piece{raw: raw, kind: isEmpty})
		return
	}
	needs := needsText
	switch math.Mod(w.st.mode, 4) {
	case 0:
		needs |= setsFill
	case 1:
		needs |= needsStroke
	case 2:
		needs |= setsFill | needsStroke
	}
	if use.type3 != nil {
		needs |= setsFill | needsStroke
	}
	if w.st.mode >= 4 {
		t.clips = true
	}
	w.noteShown(shown)
	p := piece{raw: raw, kind: isWritten, needs: needs}
	if removed || moved {
		p.more = &shownText{parts: out, gap: first, across: across, here: here}
	}
	w.step(p)
	if removed {
		w.touched()
	}
}

// around returns where a glyph can have something of its outline.
func (w *walker) around(use *fontUse, box rect, g glyph) rect {
	switch {
	case box == all:
		return all
	case g.ink == inkUnknown || use.type3 != nil && g.ink != inkKnown || g.slack > 0 || w.text.slack > 0:
		return all
	case g.ink == inkKnown:
		return box
	}
	return box.grown(0.6 * max(box.x1-box.x0, box.y1-box.y0))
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
