package redact

import (
	"math"
	"slices"
)

type (
	point struct{ x, y float64 }
	rect  struct{ x0, y0, x1, y1 float64 }
	// matrix is in the order of the operator cm.
	matrix [6]float64
	// plane is a line with a side. For a point it gives the distance on the page, positive on the inner side.
	plane struct{ a, b, c float64 }
	// mark is an area as the inner sides of its edges.
	mark []plane
)

var (
	identity = matrix{1, 0, 0, 1, 0, 0}
	nowhere  = rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	all      = rect{math.Inf(-1), math.Inf(-1), math.Inf(1), math.Inf(1)}
)

// What an area only touches isn't in it.
const touch = 0.01

// then returns the matrix that does m first.
func (m matrix) then(n matrix) matrix {
	out := matrix{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
	for _, v := range out {
		if math.IsNaN(v) || math.Abs(v) > 1e15 {
			unsure("coordinates out of range")
		}
	}
	return out
}

func (m matrix) apply(p point) point {
	return point{m[0]*p.x + m[2]*p.y + m[4], m[1]*p.x + m[3]*p.y + m[5]}
}

func (m matrix) scale() float64 {
	return max(math.Hypot(m[0], m[1]), math.Hypot(m[2], m[3]))
}

func (m matrix) box(r rect) rect {
	out := nowhere
	for _, p := range r.corners() {
		out = out.with(m.apply(p))
	}
	return out
}

func (r rect) sorted() rect {
	return rect{min(r.x0, r.x1), min(r.y0, r.y1), max(r.x0, r.x1), max(r.y0, r.y1)}
}

func (r rect) corners() []point {
	return []point{{r.x0, r.y0}, {r.x1, r.y0}, {r.x1, r.y1}, {r.x0, r.y1}}
}

func (r rect) with(p point) rect {
	return rect{min(r.x0, p.x), min(r.y0, p.y), max(r.x1, p.x), max(r.y1, p.y)}
}

func (r rect) union(o rect) rect {
	return rect{min(r.x0, o.x0), min(r.y0, o.y0), max(r.x1, o.x1), max(r.y1, o.y1)}
}

func (r rect) common(o rect) rect {
	return rect{max(r.x0, o.x0), max(r.y0, o.y0), min(r.x1, o.x1), min(r.y1, o.y1)}
}

func (r rect) grown(by float64) rect { return rect{r.x0 - by, r.y0 - by, r.x1 + by, r.y1 + by} }

func (r rect) empty() bool { return !(r.x0 <= r.x1 && r.y0 <= r.y1) }

func cross(o, a, b point) float64 { return (a.x-o.x)*(b.y-o.y) - (a.y-o.y)*(b.x-o.x) }

// newMark takes the hull of the points, so their order doesn't matter. ok is false when it has no inside.
func newMark(area Area) (m mark, ok bool) {
	points := make([]point, 0, 4)
	for i := 0; i < len(area); i += 2 {
		if math.IsNaN(area[i]+area[i+1]) || math.Abs(area[i]) > largest || math.Abs(area[i+1]) > largest {
			return nil, false
		}
		points = append(points, point{area[i], area[i+1]})
	}
	slices.SortFunc(points, func(a, b point) int {
		if a.x != b.x {
			return int(math.Copysign(1, a.x-b.x))
		}
		return int(math.Copysign(1, a.y-b.y))
	})
	points = slices.Compact(points)
	half := func() (chain []point) {
		for _, p := range points {
			for len(chain) > 1 && cross(chain[len(chain)-2], chain[len(chain)-1], p) <= 1e-9 {
				chain = chain[:len(chain)-1]
			}
			chain = append(chain, p)
		}
		return chain[:len(chain)-1]
	}
	hull := half()
	slices.Reverse(points)
	hull = append(hull, half()...)
	if len(hull) < 3 {
		return nil, false
	}
	for i, p := range hull {
		q := hull[(i+1)%len(hull)]
		length := math.Hypot(q.x-p.x, q.y-p.y)
		a, b := (p.y-q.y)/length, (q.x-p.x)/length
		m = append(m, plane{a, b, -a*p.x - b*p.y})
	}
	return m, polygonArea(m.cut(hull)) > 0
}

// in returns the mark for coordinates that t leads to the page from. This also works when t can't be inverted.
func (m mark) in(t matrix) mark {
	out := make(mark, len(m))
	for i, p := range m {
		out[i] = p.in(t)
	}
	return out
}

func (p plane) in(t matrix) plane {
	return plane{p.a*t[0] + p.b*t[1], p.a*t[2] + p.b*t[3], p.a*t[4] + p.b*t[5] + p.c}
}

func (m mark) shrunk(by float64) mark {
	out := slices.Clone(m)
	for i := range out {
		out[i].c -= by
	}
	return out
}

func (p plane) at(q point) float64 { return p.a*q.x + p.b*q.y + p.c }

func (p plane) other() plane { return plane{-p.a, -p.b, -p.c} }

// misses is a quick test. When it is false, the shape can still be outside.
func (m mark) misses(points []point) bool {
	for _, p := range m {
		if !slices.ContainsFunc(points, func(q point) bool { return p.at(q) > 0 }) {
			return true
		}
	}
	return false
}

func (m mark) has(q point) bool {
	return !slices.ContainsFunc(m, func(p plane) bool { return !(p.at(q) >= 0) })
}

// cut returns the part of a convex shape that is in the mark.
func (m mark) cut(shape []point) []point {
	for _, p := range m {
		var kept []point
		for i, q := range shape {
			before := shape[(i+len(shape)-1)%len(shape)]
			from, to := p.at(before), p.at(q)
			if from < 0 != (to < 0) {
				t := from / (from - to)
				kept = append(kept, point{before.x + t*(q.x-before.x), before.y + t*(q.y-before.y)})
			}
			if to >= 0 {
				kept = append(kept, q)
			}
		}
		shape = kept
	}
	return shape
}

func polygonArea(shape []point) float64 {
	sum := 0.0
	for i := 1; i+1 < len(shape); i++ {
		sum += cross(shape[0], shape[i], shape[i+1])
	}
	return math.Abs(sum) / 2
}

func bounds(shape []point) rect {
	out := nowhere
	for _, p := range shape {
		out = out.with(p)
	}
	return out
}

// near tells whether something in this box on the page can be in an area.
func (r *run) near(box rect) bool {
	if box.empty() {
		return false
	}
	corners := []point{
		{max(box.x0, -1e15), max(box.y0, -1e15)}, {min(box.x1, 1e15), max(box.y0, -1e15)},
		{min(box.x1, 1e15), min(box.y1, 1e15)}, {max(box.x0, -1e15), min(box.y1, 1e15)},
	}
	r.spend(len(r.marks))
	return slices.ContainsFunc(r.marks, func(m mark) bool { return !m.misses(corners) })
}
