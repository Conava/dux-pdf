package redact

import (
	"bytes"
	"cmp"
	"math"
	"slices"
)

// Some programs draw a line under each syllable, or a dot under each letter. Where these start and end tells about the
// letters of a removed word, although the area isn't drawn that far.
const (
	besideLine = 0.4 // how far from an area these are, as a part of its height
	besideMost = 12
	sameSide   = 1.0 // such an end only tells how wide the area is
	sameLine   = 0.6 // a smaller gap can't be seen
	fewest     = 5   // things in a row that are even enough to be a pattern
)

// Words is an area that text was removed from.
type Words struct {
	Area Area
	// Upright is for text that runs up or down on the page.
	Upright bool
}

// drawing is a path that was written near an area. What becomes of it is only known at the end of the content.
type drawing struct {
	at    int // its place in the new content
	path  []subpath
	op    keyword
	needs slots
	ctm   matrix
	uses  []*clipUse
	left  [][]extent // of each part that can be cut, along the line
	cut   bool       // an area had something of it
	style string
	wide  float64
	parts []rect
	plain []bool // straight lines and boxes
	along []bool // those that are looked at with the page turned
	went  bool
}

type extent struct{ from, to float64 }

func (s extent) long() bool { return s.to-s.from > sameSide }

// drawnPath is a path that needs no matrix that only moves it. Such a matrix can have the place of a removed letter.
type drawnPath struct {
	path     []subpath
	op       keyword
	decimals int
}

func (d *drawnPath) by(x, y float64) []byte {
	moved := make([]subpath, len(d.path))
	at := func(p point) point { return point{p.x + x, p.y + y} }
	for i, s := range d.path {
		s.start, s.edges = at(s.start), slices.Clone(s.edges)
		for j := range s.edges {
			for k := range s.edges[j].p {
				s.edges[j].p[k] = at(s.edges[j].p[k])
			}
		}
		moved[i] = s
	}
	return drawnWith(moved, d.op, d.decimals)
}

func (r rect) turned() rect { return rect{r.y0, r.x0, r.y1, r.x1} }

func (r *run) words() []Words {
	var list []Words
	for i, turned := range r.worded {
		list = append(list, Words{r.areas[i], turned})
	}
	slices.SortFunc(list, func(a, b Words) int { return slices.Compare(a.Area[:], b.Area[:]) })
	return list
}

func (a Area) box() rect {
	out := nowhere
	for i := 0; i < len(a); i += 2 {
		out = out.with(point{a[i], a[i+1]})
	}
	return out
}

func besideOf(area rect) float64 { return min(besideLine*(area.y1-area.y0), besideMost) }

// tookText notes the areas that a removed letter is in.
func (w *walker) tookText(gone rect, here matrix) {
	t := here.then(w.st.ctm)
	turned := math.Abs(t[0]) < math.Abs(t[1])
	if small, large := min(math.Abs(t[0]), math.Abs(t[1])), max(math.Abs(t[0]), math.Abs(t[1])); small > 0.02*large {
		return
	}
	w.spend(len(w.areas))
	for i, area := range w.areas {
		if _, known := w.worded[i]; !known && area.box().meets(gone) {
			w.worded[i] = turned
		}
	}
}

// keep notes a path that is shown. When a part of it is above or below an area, that waits for the end.
func (w *walker) keep(path []subpath, op keyword, needs slots, cut bool) {
	if d := w.waits(path, op, needs, cut); d != nil {
		w.waiting = append(w.waiting, d)
		return
	}
	box := w.st.ctm.box(pathBox(path))
	if needs&setsStroke != 0 {
		box = box.grown(cornerReach * w.st.thickness * w.st.ctm.scale())
	}
	w.noteShown(box)
}

func (w *walker) waits(path []subpath, op keyword, needs slots, cut bool) *drawing {
	if len(w.areas) == 0 || len(path) > 10_000 {
		return nil
	}
	d := &drawing{at: len(w.out), path: path, op: op, needs: needs, ctm: w.st.ctm, uses: w.st.uses, cut: cut, style: string(op) + string(w.st.set)}
	if needs&setsFill != 0 {
		d.style += w.st.fill
	}
	if needs&setsStroke != 0 {
		d.wide = w.st.thickness * w.st.ctm.scale()
		d.style += w.st.line + string(appendNumber(nil, d.wide, 2))
	}
	found := false
	for _, s := range path {
		w.spend(1 + len(s.edges) + len(w.areas))
		box := d.ctm.box(pathBox([]subpath{s}))
		flat, plain := box, false
		if needs&setsStroke != 0 {
			if len(s.edges) == 1 && !s.closed && !s.edges[0].curve && op == "S" && (box.x0 == box.x1 || box.y0 == box.y1) {
				plain = true
			}
			flat = box.grown(d.wide / 2)
			if plain && box.x0 == box.x1 {
				flat = rect{flat.x0, box.y0, flat.x1, box.y1}
			} else if plain {
				flat = rect{box.x0, flat.y0, box.x1, flat.y1}
			}
		} else if _, isBox := asBox([]subpath{s}); isBox && d.ctm.upright() {
			plain = true
		}
		d.parts, d.plain = append(d.parts, flat), append(d.plain, plain)
		found = found || slices.ContainsFunc(w.areas, func(a Area) bool {
			area := a.box()
			up, across := besideOf(area), besideOf(area.turned())
			return flat.y0 >= area.y0-up && flat.y1 <= area.y1+up || flat.x0 >= area.x0-across && flat.x1 <= area.x1+across
		})
	}
	if !found {
		return nil
	}
	return d
}

// besidePart is one of a row of drawings, with the line of the text along x.
type besidePart struct {
	d     *drawing
	i     int
	box   rect
	flat  bool // or as high as the area at least
	order int
}

func (p besidePart) spans() []extent { return p.d.left[p.i] }

// kind is 1 for a line that can be cut.
func (p besidePart) kind() int {
	if p.flat && p.d.plain[p.i] {
		return 1
	}
	return 0
}

func (p besidePart) sameRow(o besidePart) bool {
	return p.kind() == o.kind() && p.d.style == o.d.style && level(p.box.y0) == level(o.box.y0) && level(p.box.y1) == level(o.box.y1)
}

func level(y float64) float64 { return math.Round(5 * y) }

// besideText cuts what is right above and below the removed text.
func (w *walker) besideText() {
	if len(w.waiting) == 0 {
		return
	}
	for _, words := range w.words() {
		w.besideWords(newWordsArea(w.run, words), words.Upright)
	}
	for _, d := range w.waiting {
		w.settle(d)
	}
	w.waiting = nil
}

// wordsArea is an area with the line of the text along x.
type wordsArea struct {
	rect
	sides []float64 // of the areas next to it
}

func newWordsArea(r *run, words Words) wordsArea {
	b := wordsArea{rect: words.Area.box()}
	if words.Upright {
		b.rect = b.turned()
	}
	r.spend(len(r.areas))
	for _, other := range r.areas {
		box := other.box()
		if words.Upright {
			box = box.turned()
		}
		if box.meets(b.grown(besideOf(b.rect))) {
			b.sides = append(b.sides, box.x0, box.x1)
		}
	}
	return b
}

func (w *walker) besideWords(area wordsArea, upright bool) {
	far := besideOf(area.rect)
	var row []besidePart
	for order, d := range w.waiting {
		w.spend(1 + len(d.parts))
		for i, box := range d.parts {
			if upright {
				box = box.turned()
			}
			if !(box.y0 >= area.y0-far && box.y1 <= area.y1+far) || box.y0 > area.y0 && box.y1 < area.y1 {
				continue
			}
			if d.left == nil {
				d.left, d.along = make([][]extent, len(d.parts)), make([]bool, len(d.parts))
			}
			if d.left[i] == nil {
				d.left[i], d.along[i] = []extent{{box.x0, box.x1}}, upright
			} else if d.along[i] != upright || len(d.left[i]) == 0 {
				continue
			}
			through := box.y0 <= area.y0 && box.y1 >= area.y1
			row = append(row, besidePart{d, i, box, through || box.x1-box.x0 >= 2*(box.y1-box.y0), order})
		}
	}
	slices.SortStableFunc(row, func(a, b besidePart) int {
		return cmp.Or(cmp.Compare(b.kind(), a.kind()), cmp.Compare(a.d.style, b.d.style), cmp.Compare(level(a.box.y0), level(b.box.y0)),
			cmp.Compare(level(a.box.y1), level(b.box.y1)), cmp.Compare(a.spans()[0].from, b.spans()[0].from))
	})
	for len(row) > 0 {
		first := row[0]
		n := slices.IndexFunc(row, func(p besidePart) bool {
			return !p.sameRow(first)
		})
		if n < 0 {
			n = len(row)
		}
		w.spend(4 * n)
		if first.kind() == 1 {
			w.linesBeside(row[:n], area)
		} else {
			w.dotsBeside(row[:n], area)
		}
		row = row[n:]
	}
}

// inner tells whether an end at x is known from the letters only.
func (b wordsArea) inner(x float64) bool {
	return x > b.x0+sameSide && x < b.x1-sameSide && !slices.ContainsFunc(b.sides, func(side float64) bool { return math.Abs(side-x) < sameSide/2 })
}

// even tells whether these are the parts of a longer dotted or dashed line, which know nothing about the text.
func even(row []besidePart, area wordsArea) bool {
	if len(row) < fewest || row[0].box.x0 >= area.x0 || row[len(row)-1].box.x1 <= area.x1 {
		return false
	}
	step, wide := row[1].box.x0-row[0].box.x0, row[0].box.x1-row[0].box.x0
	for i, p := range row[1:] {
		if math.Abs(p.box.x0-row[i].box.x0-step) > 0.05 || math.Abs(p.box.x1-p.box.x0-wide) > 0.05 && i+2 < len(row) {
			return false
		}
	}
	return step > 0
}

// linesBeside makes one line of those that touch each other, so that it looks the same as before. Otherwise all goes
// that is as far along as the area.
func (w *walker) linesBeside(row []besidePart, area wordsArea) {
	ends, reach := false, area.x0+sameSide
	for _, p := range row {
		for _, s := range p.spans() {
			ends = ends || area.inner(s.from) || area.inner(s.to)
			if s.from <= reach+sameLine {
				reach = max(reach, s.to)
			}
		}
	}
	covered := reach >= area.x1-sameSide
	// A line above the area can be that of the line of text above it.
	if above := row[0].box.y0 >= area.y1; !ends || even(row, area) || above && !covered && !row[0].d.cut {
		return
	}
	first, hull := -1, extent{}
	for i, p := range row {
		for _, s := range p.spans() {
			if s.to <= area.x0 || s.from >= area.x1 {
				continue
			}
			if first < 0 {
				first, hull = i, s
			}
			hull = extent{min(hull.from, s.from), max(hull.to, s.to)}
			if p.order < row[first].order {
				first = i
			}
		}
	}
	for i, p := range row {
		var left []extent
		for _, s := range p.spans() {
			if s.to <= area.x0 || s.from >= area.x1 {
				left = append(left, s)
				continue
			}
			p.d.went = true
			if covered {
				continue
			}
			for _, part := range []extent{{s.from, area.x0}, {area.x1, s.to}} {
				if part.long() {
					left = append(left, part)
				}
			}
		}
		if covered && i == first {
			left = append(left, hull)
		}
		p.d.left[p.i] = left
		if left == nil {
			p.d.left[p.i] = []extent{}
		}
	}
}

// dotsBeside removes small things when there are several, which are the marks of single letters.
func (w *walker) dotsBeside(row []besidePart, area wordsArea) {
	within := func(p besidePart) bool {
		small := p.box.y1-p.box.y0 < 2*(p.box.x1-p.box.x0) // a mark of a scale is no dot
		return small && len(p.spans()) > 0 && p.box.x0 > area.x0-sameSide && p.box.x1 < area.x1+sameSide
	}
	count := 0
	for _, p := range row {
		if within(p) {
			count++
		}
	}
	if count < 2 || even(row, area) {
		return
	}
	for _, p := range row {
		if within(p) {
			p.d.left[p.i], p.d.went = []extent{}, true
		}
	}
}

// settle writes what is left of a drawing.
func (w *walker) settle(d *drawing) {
	shown := d.ctm.box(pathBox(d.path)).grown(cornerReach * d.wide)
	if !d.went {
		w.noteShownIn(d.uses, shown)
		return
	}
	w.changed, w.hit, w.removed = true, true, true
	back, ok := d.ctm.inverse()
	if !ok {
		unsure("a drawing without a size below an area")
	}
	var path []subpath
	shown = nowhere
	for i, s := range d.path {
		w.spend(1)
		box := d.parts[i]
		if d.left == nil || d.left[i] == nil {
			path = append(path, s)
			shown = shown.union(box)
			continue
		}
		turned := d.along[i]
		if turned {
			box = box.turned()
		}
		w.tookBeside(box, turned)
		for _, part := range d.left[i] {
			b := rect{part.from, box.y0, part.to, box.y1}
			if part == (extent{box.x0, box.x1}) {
				path = append(path, s)
			} else if d.op == "S" {
				b.y0 = (b.y0 + b.y1) / 2
				b.y1 = b.y0
				if turned {
					b = b.turned()
				}
				from, to := back.apply(point{b.x0, b.y0}), back.apply(point{b.x1, b.y1})
				path = append(path, subpath{start: from, edges: []edge{line(from, to)}})
			} else {
				if turned {
					b = b.turned()
				}
				path = append(path, boxPath(back.box(b)))
			}
			b = rect{part.from, box.y0, part.to, box.y1}
			if turned {
				b = b.turned()
			}
			w.tookBeside(b, false)
			shown = shown.union(b)
		}
	}
	if len(path) == 0 {
		w.out[d.at] = piece{kind: isGone}
		return
	}
	w.noteShownIn(d.uses, shown.grown(cornerReach*d.wide))
	w.out[d.at] = pieceOf(path, d.op, d.needs, d.ctm)
}

func (w *walker) tookBeside(box rect, turned bool) {
	if turned {
		box = box.turned()
	}
	w.tookDrawing(box, box.grown(1))
}

func boxPath(b rect) subpath {
	corners := b.corners()
	s := subpath{start: corners[0], closed: true}
	for i := range 3 {
		s.edges = append(s.edges, line(corners[i], corners[i+1]))
	}
	return s
}

func pieceOf(path []subpath, op keyword, needs slots, ctm matrix) piece {
	d := &drawnPath{path, op, decimalsFor(ctm)}
	return piece{raw: bytes.Clone(d.by(0, 0)), kind: isShown, needs: needs, more: d}
}
