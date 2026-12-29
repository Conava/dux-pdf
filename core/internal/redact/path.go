package redact

import (
	"math"
	"slices"
)

// edge is a straight line from its first to its last point, or a Bézier curve.
type edge struct {
	p     [4]point
	curve bool
}

type subpath struct {
	start  point
	edges  []edge
	closed bool
	offset float64 // how far along the original line it begins, for dashes
}

func line(from, to point) edge { return edge{p: [4]point{from, from, to, to}} }

func (e edge) end() point { return e.p[3] }

// blend is the polar form of the curve: with three equal values it is the point at that place.
func (e edge) blend(t1, t2, t3 float64) point {
	mix := func(a, b point, t float64) point { return point{(1-t)*a.x + t*b.x, (1-t)*a.y + t*b.y} }
	if !e.curve {
		return mix(e.p[0], e.p[3], t1)
	}
	a, b, c := mix(e.p[0], e.p[1], t1), mix(e.p[1], e.p[2], t1), mix(e.p[2], e.p[3], t1)
	return mix(mix(a, b, t2), mix(b, c, t2), t3)
}

func (e edge) at(t float64) point { return e.blend(t, t, t) }

func (e edge) part(from, to float64) edge {
	if from == 0 && to == 1 {
		return e
	}
	if !e.curve {
		return line(e.at(from), e.at(to))
	}
	return edge{p: [4]point{e.at(from), e.blend(from, from, to), e.blend(from, to, to), e.at(to)}, curve: true}
}

// crossings adds the places where the edge crosses the plane.
func (e edge) crossings(found []float64, p plane) []float64 {
	if !e.curve {
		from, to := p.at(e.p[0]), p.at(e.p[3])
		if from < 0 != (to < 0) {
			found = append(found, from/(from-to))
		}
		return found
	}
	var search func(d [4]float64, from, to float64)
	search = func(d [4]float64, from, to float64) {
		if min(d[0], d[1], d[2], d[3]) >= 0 || max(d[0], d[1], d[2], d[3]) <= 0 {
			return
		}
		middle := (from + to) / 2
		if to-from < 1e-7 {
			found = append(found, middle)
			return
		}
		a, b, c := (d[0]+d[1])/2, (d[1]+d[2])/2, (d[2]+d[3])/2
		ab, bc := (a+b)/2, (b+c)/2
		half := (ab + bc) / 2
		search([4]float64{d[0], a, ab, half}, from, middle)
		search([4]float64{half, bc, c, d[3]}, middle, to)
	}
	search([4]float64{p.at(e.p[0]), p.at(e.p[1]), p.at(e.p[2]), p.at(e.p[3])}, 0, 1)
	return found
}

func pieces(cuts []float64) []float64 {
	cuts = append(cuts, 0, 1)
	slices.Sort(cuts)
	return slices.Compact(cuts)
}

// inside returns which parts of the edge are in the mark.
func (e edge) inside(m mark) (parts [][2]float64) {
	if m.misses(e.p[:]) && (e.p[0] != e.p[3] || e.curve || !m.has(e.p[0])) {
		return nil
	}
	var cuts []float64
	for _, p := range m {
		cuts = e.crossings(cuts, p)
	}
	cuts = pieces(cuts)
	for i := 1; i < len(cuts); i++ {
		if !m.has(e.at((cuts[i-1] + cuts[i]) / 2)) {
			continue
		}
		if last := len(parts) - 1; last >= 0 && parts[last][1] == cuts[i-1] {
			parts[last][1] = cuts[i]
		} else {
			parts = append(parts, [2]float64{cuts[i-1], cuts[i]})
		}
	}
	return parts
}

// all returns the edges with the one that closes the shape.
func (s subpath) all() []edge {
	from := s.start
	if len(s.edges) > 0 {
		from = s.edges[len(s.edges)-1].end()
	}
	if from == s.start && len(s.edges) > 0 {
		return s.edges
	}
	return append(slices.Clone(s.edges), line(from, s.start))
}

func (s subpath) outline(filled bool) []edge {
	if filled || s.closed {
		return s.all()
	}
	return s.edges
}

// crosses tells whether something of the outline is only known from what is in the mark: an end, a corner or a bend. A
// straight line that goes through says nothing, since both of its sides stay visible. A shape around the whole mark
// doesn't either.
func (s subpath) crosses(m mark, filled bool) bool {
	return slices.ContainsFunc(s.outline(filled), func(e edge) bool {
		if !e.curve {
			return m.has(e.p[0]) || m.has(e.p[3])
		}
		return len(e.inside(m)) > 0
	})
}

// beside cuts a closed shape at a line. What is on the other side is replaced by the way along the line, so it still
// covers the same places on this side the same number of times.
func beside(shape []edge, p plane) (out []edge) {
	add := func(e edge) {
		if len(out) > 0 && out[len(out)-1].end() != e.p[0] {
			out = append(out, line(out[len(out)-1].end(), e.p[0]))
		}
		out = append(out, e)
	}
	for _, e := range shape {
		cuts := pieces(e.crossings(nil, p))
		for i := 1; i < len(cuts); i++ {
			if p.at(e.at((cuts[i-1]+cuts[i])/2)) >= 0 {
				add(e.part(cuts[i-1], cuts[i]))
			}
		}
	}
	if len(out) > 0 && out[len(out)-1].end() != out[0].p[0] {
		out = append(out, line(out[len(out)-1].end(), out[0].p[0]))
	}
	return out
}

// filledOutside returns what is left of a filled path without the marks. Each place is in one piece only, which keeps
// both ways to fill right.
func (w *walker) filledOutside(path []subpath, marks []mark) []subpath {
	for _, m := range marks {
		var left []subpath
		for _, s := range path {
			w.spend(len(s.edges) + 1)
			if !s.crosses(m.shrunk(touch), true) {
				left = append(left, s)
				continue
			}
			rest := s.all()
			for _, e := range rest {
				if e.curve && slices.ContainsFunc(m, func(p plane) bool { return len(e.crossings(nil, p)) > 0 }) {
					w.redrawn(e, 0)
				}
			}
			for _, p := range m {
				w.spend(4 * len(rest))
				if part := beside(rest, p.other()); len(part) > 0 {
					left = append(left, subpath{start: part[0].p[0], edges: part, closed: true})
				}
				rest = beside(rest, p)
			}
		}
		path = left
	}
	return path
}

// strokedOutside returns what is left of a line without the marks.
func (w *walker) strokedOutside(path []subpath, marks []mark, dashed bool) (left []subpath) {
	for _, s := range path {
		edges := s.outline(false)
		if len(edges) == 0 {
			continue
		}
		var parts []subpath
		cut, far, open := false, 0.0, false
		for _, e := range edges {
			w.spend(1 + 4*len(marks))
			cuts := []float64{}
			var gone [][2]float64
			for _, m := range marks {
				gone = append(gone, e.inside(m)...)
			}
			for _, part := range gone {
				cuts = append(cuts, part[0], part[1])
			}
			cuts = pieces(cuts)
			for i := 1; i < len(cuts); i++ {
				from, to := cuts[i-1], cuts[i]
				middle := (from + to) / 2
				if slices.ContainsFunc(gone, func(part [2]float64) bool { return part[0] < middle && middle < part[1] }) {
					cut, open = true, false
					if e.curve {
						w.redrawn(e, w.st.thickness/2)
					} else {
						w.redrawn(e.part(from, to), w.st.thickness/2)
					}
					continue
				}
				piece := e.part(from, to)
				if !open {
					parts = append(parts, subpath{start: piece.p[0], offset: far + e.length(0, from)})
					open = true
				}
				last := &parts[len(parts)-1]
				last.edges = append(last.edges, piece)
			}
			far += e.length(0, 1)
		}
		if !cut {
			left = append(left, s)
			continue
		}
		// The corner where a closed line starts stays a corner.
		if count := len(parts); s.closed && open && count > 1 && parts[0].start == s.start && !dashed {
			parts[count-1].edges = append(parts[count-1].edges, parts[0].edges...)
			parts = parts[1:]
		}
		left = append(left, parts...)
	}
	return left
}

// boxesOutside does the same for boxes that stand upright, like the background of a table. Programs draw one such box
// with sharp edges and anything else with soft ones, so it stays a box.
//
// A mark that has an end of the box takes the thin rest above or below too. Such a box is often the background of a few
// words and as wide as they are. thin is that height, and rims are those that went.
func boxesOutside(box rect, marks []mark, thin float64) (left, rims []rect) {
	left = []rect{box}
	for _, m := range marks {
		hole := bounds(m.cut(box.corners()))
		over := hole.x0 <= box.x0 || hole.x1 >= box.x1
		beside := hole.y0 <= box.y0 || hole.y1 >= box.y1
		var next []rect
		for _, b := range left {
			hole := b.common(hole)
			if !(hole.x0 < hole.x1 && hole.y0 < hole.y1) {
				next = append(next, b)
				continue
			}
			for _, part := range []rect{
				{b.x0, b.y0, hole.x0, b.y1}, {hole.x1, b.y0, b.x1, b.y1}, {hole.x0, b.y0, hole.x1, hole.y0}, {hole.x0, hole.y1, hole.x1, b.y1},
			} {
				if !(part.x0 < part.x1 && part.y0 < part.y1) {
					continue
				}
				if over && part.y1-part.y0 < thin && (part.y1 <= hole.y0 || part.y0 >= hole.y1) ||
					beside && part.x1-part.x0 < thin && (part.x1 <= hole.x0 || part.x0 >= hole.x1) {
					rims = append(rims, part)
					continue
				}
				next = append(next, part)
			}
		}
		left = next
	}
	return left, rims
}

// redrawn notes a place outside of the areas that can look different: a thick line reaches out of them, and a curve in
// two parts is drawn with other steps.
func (w *walker) redrawn(e edge, by float64) {
	box := nowhere
	for _, p := range e.p {
		box = box.with(w.st.ctm.apply(p))
	}
	w.took(box.grown(by*w.st.ctm.scale() + 0.5))
}

func (m matrix) upright() bool { return m[1] == 0 && m[2] == 0 || m[0] == 0 && m[3] == 0 }

func (m mark) upright() bool {
	return !slices.ContainsFunc(m, func(p plane) bool { return math.Abs(p.a) > 1e-9 && math.Abs(p.b) > 1e-9 })
}

// asBox returns the box that a path is, if it is only one.
func asBox(path []subpath) (rect, bool) {
	if len(path) != 1 || len(path[0].all()) != 4 {
		return rect{}, false
	}
	for _, e := range path[0].all() {
		if e.curve || e.p[0].x != e.p[3].x && e.p[0].y != e.p[3].y {
			return rect{}, false
		}
	}
	return pathBox(path), true
}

func (e edge) length(from, to float64) float64 {
	steps := 1
	if e.curve {
		steps = 32
	}
	sum, before := 0.0, e.at(from)
	for i := range steps {
		next := e.at(from + (to-from)*float64(i+1)/float64(steps))
		sum += math.Hypot(next.x-before.x, next.y-before.y)
		before = next
	}
	return sum
}

type pathState struct {
	parts []subpath
	raw   []byte
	clip  keyword
}

func (p *pathState) last() *subpath { return &p.parts[len(p.parts)-1] }

func (p *pathState) current() point {
	if len(p.parts) == 0 {
		unsure("a drawing without a start")
	}
	last := p.last()
	if last.closed || len(last.edges) == 0 {
		return last.start
	}
	return last.edges[len(last.edges)-1].end()
}

func (p *pathState) add(e edge) {
	if p.last().closed {
		p.parts = append(p.parts, subpath{start: e.p[0]})
	}
	p.last().edges = append(p.last().edges, e)
}

func (p *pathState) build(op keyword, n []float64) {
	at := func(i int) point { return point{n[i], n[i+1]} }
	switch op {
	case "m":
		p.parts = append(p.parts, subpath{start: at(0)})
	case "l":
		p.add(line(p.current(), at(0)))
	case "c":
		p.add(edge{p: [4]point{p.current(), at(0), at(2), at(4)}, curve: true})
	case "v":
		p.add(edge{p: [4]point{p.current(), p.current(), at(0), at(2)}, curve: true})
	case "y":
		p.add(edge{p: [4]point{p.current(), at(0), at(2), at(2)}, curve: true})
	case "h":
		p.current()
		p.last().closed = true
	case "re":
		a, b, c, d := at(0), point{n[0] + n[2], n[1]}, point{n[0] + n[2], n[1] + n[3]}, point{n[0], n[1] + n[3]}
		p.parts = append(p.parts, subpath{start: a, edges: []edge{line(a, b), line(b, c), line(c, d)}, closed: true})
	}
}

func pathBox(path []subpath) rect {
	out := nowhere
	for _, s := range path {
		out = out.with(s.start)
		for _, e := range s.edges {
			for _, p := range e.p {
				out = out.with(p)
			}
		}
	}
	return out
}

const cornerReach = 5 // times the thickness of a line, how far a corner can be from it

// paint ends the path. One that has its outline in an area is written again without the part in it.
func (w *walker) paint(op keyword) {
	path := w.path
	w.path = pathState{}
	if op == "n" && path.clip == "" {
		return
	}
	fill, stroke := false, false
	fillOp := keyword("f")
	switch op {
	case "f", "F":
		fill = true
	case "f*":
		fill, fillOp = true, op
	case "S":
		stroke = true
	case "s":
		stroke = true
	case "B", "b":
		fill, stroke = true, true
	case "B*", "b*":
		fill, stroke, fillOp = true, true, "f*"
	}
	if (op == "s" || op == "b" || op == "b*") && len(path.parts) > 0 {
		path.last().closed = true
	}
	if len(path.parts) == 0 {
		// Some programs would clip everything away here, others nothing.
		if path.clip != "" {
			unsure("clipping without a shape")
		}
		return
	}
	box := pathBox(path.parts)
	var marks []mark
	w.spend(len(w.marks))
	for _, m := range w.marks {
		if m = m.in(w.st.ctm); !m.misses(box.corners()) {
			marks = append(marks, m)
		}
	}
	if len(marks) > 0 && (fill && w.st.fillOdd || stroke && w.st.strokeOdd) {
		unsure("a pattern in an area")
	}
	crossed := func(filled bool) bool {
		for _, m := range marks {
			m = m.shrunk(touch)
			for _, s := range path.parts {
				w.spend(len(s.edges) + 1)
				if s.crosses(m, filled) {
					return true
				}
			}
		}
		return false
	}
	fillCut, strokeCut := fill && (crossed(true) || w.ends(path.parts, marks)), stroke && crossed(false)
	needs := slots(0)
	if fill {
		needs |= setsFill
	}
	if stroke {
		needs |= needsStroke
	}
	margin := 0.0
	if stroke {
		margin = w.st.thickness * w.st.ctm.scale()
	}
	shown := w.st.ctm.box(box).grown(cornerReach * margin)
	switch {
	case op == "n":
	case w.goesUnseen(shown):
		w.dropped()
	case !fillCut && !strokeCut:
		w.keep(path.parts, op, needs, false)
		w.step(piece{raw: slices.Concat(path.raw, []byte(op)), kind: isShown, needs: needs})
	default:
		w.touched()
		w.tookDrawing(shown, nowhere)
		for _, m := range w.beyond(w.st.ctm.box(box), 1+margin) {
			marks = append(marks, m.in(w.st.ctm))
		}
		if fill {
			w.fill(path.parts, marks, fillOp)
		}
		if stroke {
			w.stroke(w.strokedOutside(path.parts, marks, len(w.st.dash) > 0))
		}
	}
	if path.clip == "" {
		return
	}
	clip := piece{raw: slices.Concat(path.raw, []byte(path.clip+" n")), kind: isClip}
	if _, isBox := asBox(path.parts); isBox {
		if used := w.useClip(box, path.clip); used != nil {
			clip.more = used
		}
	} else if crossed(true) {
		w.touched()
		w.tookDrawing(w.st.ctm.box(box), nowhere) // the background ends at the area now, so the black box does too
		left := w.filledOutside(path.parts, marks)
		if len(left) == 0 {
			left = []subpath{{start: point{}, edges: []edge{line(point{}, point{})}, closed: true}}
		}
		clip.raw = w.drawn(left, path.clip+" n")
	}
	w.step(clip)
	w.clipTo(path.parts, path.clip == "W*")
}

func (w *walker) thin() float64 { return 3 / max(w.st.ctm.scale(), 1e-9) }

// ends tells whether an area has an end of a box, except for a thin rest beside it.
func (w *walker) ends(path []subpath, marks []mark) bool {
	box, isBox := asBox(path)
	return isBox && slices.ContainsFunc(marks, func(m mark) bool {
		hole := bounds(m.cut(box.corners()))
		over, beside := hole.x0 <= box.x0 || hole.x1 >= box.x1, hole.y0 <= box.y0 || hole.y1 >= box.y1
		return !hole.empty() && (over && box.y1-hole.y1 < w.thin() && hole.y0-box.y0 < w.thin() ||
			beside && box.x1-hole.x1 < w.thin() && hole.x0-box.x0 < w.thin())
	})
}

func (w *walker) fill(path []subpath, marks []mark, op keyword) {
	box, isBox := asBox(path)
	if isBox && w.st.opacity == 1 && w.st.ctm.upright() && !slices.ContainsFunc(marks, func(m mark) bool { return !m.upright() }) {
		w.spend(len(marks) * len(marks))
		left, rims := boxesOutside(box, marks, w.thin())
		for _, rim := range rims {
			w.took(w.st.ctm.box(rim).grown(0.5))
		}
		for _, b := range left {
			corners := b.corners()
			part := subpath{start: corners[0], closed: true}
			for i := range 3 {
				part.edges = append(part.edges, line(corners[i], corners[i+1]))
			}
			w.draw([]subpath{part}, op, setsFill)
		}
		return
	}
	if left := w.filledOutside(path, marks); len(left) > 0 {
		w.draw(left, op, setsFill)
	}
}

func (w *walker) stroke(left []subpath) {
	if len(left) == 0 {
		return
	}
	if len(w.st.dash) == 0 {
		w.draw(left, "S", needsStroke)
		return
	}
	set := func(phase float64) []byte {
		return append(appendNumber(append(appendValue(nil, w.st.dash), ' '), phase, 4), " d"...)
	}
	// Dashes start anew with each piece.
	for _, s := range left {
		w.step(piece{raw: set(w.st.phase + s.offset), kind: isSetting, needs: setsDash})
		w.draw([]subpath{s}, "S", needsStroke)
	}
	w.step(piece{raw: set(w.st.phase), kind: isSetting, needs: setsDash})
}

func (w *walker) draw(path []subpath, op keyword, needs slots) {
	w.spend(len(path))
	w.keep(path, op, needs, true)
	w.step(pieceOf(path, op, needs, w.st.ctm))
}

// decimalsFor is how exact coordinates have to be.
func decimalsFor(ctm matrix) int {
	if scale := ctm.scale(); scale > 0 {
		return min(max(4+int(math.Ceil(math.Log10(scale))), 2), 12)
	}
	return 4
}

func (w *walker) drawn(path []subpath, op keyword) []byte {
	for _, s := range path {
		w.spend(len(s.edges))
	}
	return drawnWith(path, op, decimalsFor(w.st.ctm))
}

func drawnWith(path []subpath, op keyword, decimals int) []byte {
	var out []byte
	put := func(op string, points ...point) {
		for _, p := range points {
			out = append(appendNumber(out, p.x, decimals), ' ')
			out = append(appendNumber(out, p.y, decimals), ' ')
		}
		out = append(append(out, op...), '\n')
	}
	for _, s := range path {
		put("m", s.start)
		for _, e := range s.edges {
			if e.curve {
				put("c", e.p[1], e.p[2], e.p[3])
			} else {
				put("l", e.p[3])
			}
		}
		if s.closed {
			put("h")
		}
	}
	return append(out, op...)
}
