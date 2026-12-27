package redact

import (
	"math"
	"slices"
)

const (
	maxClipEdges = 4000
	curveSteps   = 16
	// Things are measured by their outlines, which some programs draw a little larger.
	aroundShown = 1.0
)

// shape is one of the clips in effect, on the page.
type shape struct {
	edges   []edge // only straight ones
	evenOdd bool
	box     rect
	plain   bool // it is the box
	unknown bool
}

// clipUse is a box to clip with that meets an area. How large it is could tell how large something in it was.
type clipUse struct {
	box, seen rect // of the clip and of what is shown in it, in its own coordinates
	back      matrix
	scale     float64
	op        keyword
}

func (m matrix) inverse() (matrix, bool) {
	d := m[0]*m[3] - m[1]*m[2]
	if math.Abs(d) < 1e-12 {
		return m, false
	}
	return matrix{m[3] / d, -m[1] / d, -m[2] / d, m[0] / d, (m[2]*m[5] - m[3]*m[4]) / d, (m[1]*m[4] - m[0]*m[5]) / d}, true
}

func (r rect) holds(o rect) bool { return r.x0 <= o.x0 && r.y0 <= o.y0 && r.x1 >= o.x1 && r.y1 >= o.y1 }

func (r rect) meets(o rect) bool { return r.x0 < o.x1 && o.x0 < r.x1 && r.y0 < o.y1 && o.y0 < r.y1 }

// needed returns the clip as it has to be for what is shown in it, or nil when it cuts nothing off.
func (c *clipUse) needed(raw []byte) []byte {
	if c.seen.empty() || c.box.holds(c.seen) {
		return nil
	}
	left := c.left()
	if left == c.box {
		return raw
	}
	var out []byte
	for _, number := range []float64{left.x0, left.y0, left.x1 - left.x0, left.y1 - left.y0} {
		out = append(appendNumber(out, number, 6), ' ')
	}
	return append(append(append(out, "re "...), c.op...), " n"...)
}

func (c *clipUse) left() rect {
	if c.seen.empty() {
		return rect{c.box.x0, c.box.y0, c.box.x0, c.box.y0}
	}
	return c.box.common(c.seen.grown(aroundShown * c.scale))
}

// noteShown is for everything that stays, with the place on the page that it covers.
func (w *walker) noteShown(box rect) { w.noteShownIn(w.st.uses, box) }

func (w *walker) noteShownIn(uses []*clipUse, box rect) {
	w.spend(len(uses))
	for _, used := range uses {
		if box == all {
			used.seen = all
		} else if !box.empty() {
			used.seen = used.seen.union(used.back.box(box))
		}
	}
}

func (w *walker) clipTo(path []subpath, evenOdd bool) {
	s := &shape{evenOdd: evenOdd, box: nowhere}
	for _, part := range path {
		for _, e := range part.all() {
			steps := 1
			if e.curve {
				steps = curveSteps
			}
			for i := range steps {
				a, b := e.at(float64(i)/float64(steps)), e.at(float64(i+1)/float64(steps))
				a, b = w.st.ctm.apply(a), w.st.ctm.apply(b)
				s.box = s.box.with(a).with(b)
				if !s.unknown {
					s.edges = append(s.edges, line(a, b))
					s.unknown = len(s.edges) > maxClipEdges
				}
			}
		}
	}
	_, isBox := asBox(path)
	s.plain = isBox && w.st.ctm.upright()
	w.addShape(s)
}

func (w *walker) addShape(s *shape) {
	w.spend(1 + len(s.edges))
	if s.plain && s.box.holds(w.st.clip) {
		return
	}
	w.st.shapes = append(slices.Clip(w.st.shapes), s)
	w.st.clip = w.st.clip.common(s.box)
	w.st.reaches = w.reaches(w.st.clip)
}

// reaches tells whether an area meets the clip. What the clip hides there goes as well.
func (w *walker) reaches(clip rect) bool {
	if clip.empty() || !(clip.x0 < clip.x1 && clip.y0 < clip.y1) {
		return false
	}
	w.spend(len(w.marks))
	corners := clip.finite().corners()
	return slices.ContainsFunc(w.marks, func(m mark) bool { return len(m.shrunk(0.5).cut(corners)) > 0 })
}

func (r rect) finite() rect {
	const far = 1e7
	return rect{max(r.x0, -far), max(r.y0, -far), min(r.x1, far), min(r.y1, far)}
}

// useClip notes a box to clip with when it meets an area.
func (w *walker) useClip(box rect, op keyword) *clipUse {
	back, ok := w.st.ctm.inverse()
	if !ok || len(w.marks) == 0 {
		return nil
	}
	w.spend(len(w.marks))
	corners := box.finite().corners()
	if !slices.ContainsFunc(w.marks, func(m mark) bool { return len(m.in(w.st.ctm).cut(corners)) > 0 }) {
		return nil
	}
	used := &clipUse{box: box, seen: nowhere, back: back, scale: back.scale(), op: op}
	w.st.uses = append(slices.Clip(w.st.uses), used)
	return used
}

func (s *shape) has(p point) bool {
	if s.plain {
		return p.x >= s.box.x0 && p.x <= s.box.x1 && p.y >= s.box.y0 && p.y <= s.box.y1
	}
	turns := 0
	for _, e := range s.edges {
		a, b := e.p[0], e.p[3]
		if a.y <= p.y != (b.y <= p.y) && a.x+(p.y-a.y)/(b.y-a.y)*(b.x-a.x) > p.x {
			if a.y < b.y {
				turns++
			} else {
				turns--
			}
		}
	}
	return turns != 0 && (!s.evenOdd || turns%2 != 0)
}

func (s *shape) crosses(m mark) bool {
	return slices.ContainsFunc(s.edges, func(e edge) bool {
		ends := []point{e.p[0], e.p[3]}
		return !m.misses(ends) && len(m.cut(ends)) > 0
	})
}

func sidesOf(r rect) (edges []edge) {
	corners := r.corners()
	for i, p := range corners {
		edges = append(edges, line(p, corners[(i+1)%4]))
	}
	return edges
}

func boxMark(r rect) mark {
	return mark{{1, 0, -r.x0}, {-1, 0, r.x1}, {0, 1, -r.y0}, {0, -1, r.y1}}
}

func (r rect) middle() point { return point{(r.x0 + r.x1) / 2, (r.y0 + r.y1) / 2} }

// hidden tells whether the clips leave nothing of a box on the page.
func (w *walker) hidden(box rect) bool {
	if box == all || box.empty() {
		return false
	}
	const exact = 0.02
	inner := box.grown(-min(exact, (box.x1-box.x0)/4, (box.y1-box.y0)/4))
	if box = inner.grown(1e-9); !box.meets(w.st.clip) {
		return true
	}
	return slices.ContainsFunc(w.st.shapes, func(s *shape) bool {
		if s.plain || s.unknown {
			return false
		}
		w.spend(len(s.edges))
		return !s.crosses(boxMark(box)) && !s.has(box.middle())
	})
}

// goesUnseen tells whether something is hidden by a clip or by the edge of the page right at an area. It would stay in
// the file without anybody knowing.
func (w *walker) goesUnseen(box rect) bool {
	if !w.st.reaches || w.st.clip.holds(box) && !slices.ContainsFunc(w.st.shapes, func(s *shape) bool { return !s.plain }) || !w.hidden(box) {
		return false
	}
	size := func(r rect) float64 { return (r.x1 - r.x0) * (r.y1 - r.y0) }
	if size(w.st.clip.finite()) < size(w.page.finite())/4 {
		return true
	}
	// A large clip has other things too, so only what continues the area counts.
	beside, over := box.x1 <= w.st.clip.x0 || box.x0 >= w.st.clip.x1, box.y1 <= w.st.clip.y0 || box.y0 >= w.st.clip.y1
	const most = 0.25
	w.spend(len(w.marks))
	return slices.ContainsFunc(w.marks, func(m mark) bool {
		area := bounds(m.cut(w.st.clip.finite().corners()))
		if area.empty() {
			return false
		}
		across := min(box.x1, area.x1)-max(box.x0, area.x0) > most*(box.x1-box.x0)
		along := min(box.y1, area.y1)-max(box.y0, area.y0) > most*(box.y1-box.y0)
		return across && along || beside && along || over && across
	})
}

// beyond returns the outer sides of the clips as areas for a drawing that an area cuts. Its hidden rest goes too.
func (w *walker) beyond(box rect, margin float64) (marks []mark) {
	outside := func(p plane) {
		p = p.other()
		p.c -= margin
		if !slices.ContainsFunc(marks, func(m mark) bool { return m[0] == p }) {
			marks = append(marks, mark{p})
		}
	}
	if !w.st.clip.finite().holds(box) {
		for _, p := range boxMark(w.st.clip.finite()) {
			outside(p)
		}
	}
	for _, s := range w.st.shapes {
		if s.plain {
			continue
		}
		w.spend(len(s.edges))
		if s.unknown {
			unsure("a drawing with an unusual clip in an area")
		}
		if !s.crosses(boxMark(box)) {
			continue
		}
		planes, ok := s.sides()
		if !ok {
			unsure("a drawing with an unusual clip in an area")
		}
		for _, p := range planes {
			outside(p)
		}
	}
	return marks
}

// sides returns the inner sides of a shape without a dent.
func (s *shape) sides() (planes []plane, ok bool) {
	corners := make([]point, 0, len(s.edges))
	for _, e := range s.edges {
		if e.p[0] != e.p[3] {
			corners = append(corners, e.p[0])
		}
	}
	if len(corners) < 3 || len(corners) > 100 {
		return nil, false
	}
	side := 0.0
	turned := 0.0
	for i, p := range corners {
		q, r := corners[(i+1)%len(corners)], corners[(i+2)%len(corners)]
		c := cross(p, q, r)
		if side*c < 0 {
			return nil, false
		}
		if c != 0 {
			side = c
		}
		turned += math.Atan2(c, (q.x-p.x)*(r.x-q.x)+(q.y-p.y)*(r.y-q.y))
	}
	if side == 0 || math.Abs(math.Abs(turned)-2*math.Pi) > 0.1 {
		return nil, false
	}
	for i, p := range corners {
		q := corners[(i+1)%len(corners)]
		length := math.Hypot(q.x-p.x, q.y-p.y)
		if side < 0 {
			length = -length
		}
		a, b := (p.y-q.y)/length, (q.x-p.x)/length
		planes = append(planes, plane{a, b, -a*p.x - b*p.y})
	}
	return planes, true
}

type stretch struct{ from, to int }

// visible returns the pixels of each row of an image that can be seen a little. t leads from the pixels to the page.
func (w *walker) visible(width, height int, t matrix) (rows [][]stretch, whole bool) {
	back, ok := t.inverse()
	if !ok {
		unsure("an image without a size in an area")
	}
	whole = true
	rows = make([][]stretch, height)
	for y := range rows {
		rows[y] = []stretch{{0, width}}
	}
	shapes := w.st.shapes
	if w.page != all {
		shapes = append(slices.Clip(shapes), &shape{box: w.page, edges: sidesOf(w.page)})
	}
	image := rect{0, 0, float64(width), float64(height)}
	for _, s := range shapes {
		if s.unknown {
			unsure("an image with an unusual clip in an area")
		}
		inner := &shape{evenOdd: s.evenOdd, box: nowhere}
		for _, e := range s.edges {
			inner.edges = append(inner.edges, line(back.apply(e.p[0]), back.apply(e.p[3])))
		}
		const exact = 1e-3
		if !inner.crosses(boxMark(image.grown(-exact))) && inner.has(image.middle()) {
			continue
		}
		whole = false
		w.spend(height * len(inner.edges) / 4)
		for y := range rows {
			rows[y] = common(rows[y], inner.row(y, width))
		}
	}
	return rows, whole
}

// row returns the pixels of a row that have a part of the shape.
func (s *shape) row(y, width int) (spans []stretch) {
	top, middle := float64(y), float64(y)+0.5
	type step struct {
		x    float64
		turn int
	}
	var steps []step
	add := func(from, to float64) {
		const exact = 1e-6
		a, b := math.Floor(min(max(from+exact, 0), float64(width))), math.Ceil(min(max(to-exact, 0), float64(width)))
		if from < to && a < b {
			spans = append(spans, stretch{int(a), int(b)})
		}
	}
	for _, e := range s.edges {
		a, b := e.p[0], e.p[3]
		if max(a.y, b.y) <= top || min(a.y, b.y) >= top+1 {
			continue
		}
		at := func(y float64) float64 {
			if a.y == b.y {
				return a.x
			}
			return a.x + min(max((y-a.y)/(b.y-a.y), 0), 1)*(b.x-a.x)
		}
		if a.y == b.y {
			add(min(a.x, b.x), max(a.x, b.x))
		} else {
			add(min(at(top), at(top+1)), max(at(top), at(top+1)))
		}
		if a.y <= middle != (b.y <= middle) {
			turn := 1
			if a.y > b.y {
				turn = -1
			}
			steps = append(steps, step{at(middle), turn})
		}
	}
	slices.SortFunc(steps, func(a, b step) int {
		switch {
		case a.x < b.x:
			return -1
		case a.x > b.x:
			return 1
		}
		return 0
	})
	turns := 0
	for i, s2 := range steps {
		turns += s2.turn
		if i+1 < len(steps) && turns != 0 && (!s.evenOdd || turns%2 != 0) {
			add(s2.x, steps[i+1].x)
		}
	}
	return joined(spans)
}

func joined(spans []stretch) []stretch {
	slices.SortFunc(spans, func(a, b stretch) int { return a.from - b.from })
	out := spans[:0]
	for _, s := range spans {
		if last := len(out) - 1; last >= 0 && s.from <= out[last].to {
			out[last].to = max(out[last].to, s.to)
			continue
		}
		out = append(out, s)
	}
	return out
}

func common(a, b []stretch) (out []stretch) {
	for i, j := 0, 0; i < len(a) && j < len(b); {
		if s := (stretch{max(a[i].from, b[j].from), min(a[i].to, b[j].to)}); s.from < s.to {
			out = append(out, s)
		}
		if a[i].to < b[j].to {
			i++
		} else {
			j++
		}
	}
	return out
}

// shows tells whether the clips leave all of a shape with four corners on the page.
func (s *shape) shows(corners []point) bool {
	const edge = 0.5 // a clip is often drawn a little inside
	area := Area{}
	for i, p := range corners {
		area[2*i], area[2*i+1] = p.x, p.y
	}
	m, ok := newMark(area)
	if !ok || s.unknown {
		return false
	}
	m = m.shrunk(edge)
	inner := m.cut(corners)
	return len(inner) > 0 && !s.crosses(m) && s.has(bounds(inner).middle())
}
