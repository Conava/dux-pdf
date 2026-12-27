package appearance

import (
	"math"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

const (
	// Black text stays easy to read on the darker colors.
	highlightStrength = 0.6
	noteSide          = 20.0
	defaultLineWidth  = 1.0
	cornerCosine      = 0.5 // turns by more than 60 degrees stay sharp
	// How far the control points of a curve are from its ends to draw a quarter circle of radius 1.
	quarterCircle = 0.5523
)

// With Multiply, dark text stays dark. The strength isn't mixed into the color, because apps read an annotation's
// color from its drawing.
func highlight(a *doc.Annot, ink rgb) Form {
	form := line(a, ink, 0, 1)
	form.Blend, form.Opacity = "Multiply", highlightStrength
	form.Content = append([]byte("/"+form.Blend+" gs\n"), form.Content...)
	return form
}

// from and to are parts of a quad's height, counted from the top.
func line(a *doc.Annot, ink rgb, from, to float64) Form {
	c := &content{}
	c.op("rg", ink[:]...)
	bounds := noBounds()
	// Quads that overlap are filled as one area, since inOrder makes all go around the same way.
	for _, quad := range markupQuads(a) {
		q := inOrder(quad)
		bounds.add(q[:]...)
		between := func(corner int, share float64) (x, y float64) {
			return q[corner] + (q[corner+4]-q[corner])*share, q[corner+1] + (q[corner+5]-q[corner+1])*share
		}
		x1, y1 := between(0, from)
		x2, y2 := between(2, from)
		x3, y3 := between(2, to)
		x4, y4 := between(0, to)
		c.op("m", x1, y1)
		c.op("l", x2, y2)
		c.op("l", x3, y3)
		c.op("l", x4, y4)
		c.op("h")
	}
	c.op("f")
	return Form{BBox: bounds.rect(a), Content: c.code}
}

// redaction outlines each area inside of it, so that it shows no more than what goes.
func redaction(a *doc.Annot, ink rgb) Form {
	const width = 1.5
	c := &content{}
	c.code = append(c.code, "/Normal gs\n"...)
	c.op("rg", ink[:]...)
	c.op("RG", ink[:]...)
	bounds := noBounds()
	for _, quad := range markupQuads(a) {
		box := noBounds()
		box.add(quad[:]...)
		bounds.add(quad[:]...)
		r := box.rect(a)
		w, h := r[2]-r[0], r[3]-r[1]
		thin := min(width, w/2, h/2)
		c.op("w", thin)
		c.op("re", r[0], r[1], w, h)
		c.op("f")
		c.op("re", r[0]+thin/2, r[1]+thin/2, w-thin, h-thin)
		c.op("S")
	}
	return Form{BBox: bounds.rect(a), Content: c.code, Blend: "Normal", Opacity: 0.1}
}

func markupQuads(a *doc.Annot) [][8]float64 {
	if len(a.Quads) > 0 {
		return a.Quads
	}
	m, w, h := upright(a.Rect, a.Rotation)
	var q [8]float64
	q[0], q[1] = m.apply(0, 0)
	q[2], q[3] = m.apply(w, 0)
	q[4], q[5] = m.apply(0, -h)
	q[6], q[7] = m.apply(w, -h)
	return [][8]float64{q}
}

// inOrder returns top left, top right, bottom left, bottom right, as nearly every app writes quads. The standard asks
// for counterclockwise from the bottom left, and some start with the bottom.
func inOrder(q [8]float64) [8]float64 {
	if (q[2]-q[0])*(q[6]-q[4])+(q[3]-q[1])*(q[7]-q[5]) < 0 {
		q = [8]float64{q[6], q[7], q[4], q[5], q[0], q[1], q[2], q[3]}
	}
	if (q[2]-q[0])*(q[5]-q[1])-(q[3]-q[1])*(q[4]-q[0]) > 0 { // mirrored
		q = [8]float64{q[4], q[5], q[6], q[7], q[0], q[1], q[2], q[3]}
	}
	return q
}

func note(a *doc.Annot, ink rgb) Form {
	m, w, h := upright(a.Rect, a.Rotation)
	side := min(w, h)
	if side < 1 {
		side = noteSide
	}
	scale := side / noteSide
	c := &content{}
	c.op("cm", m[:]...)
	c.op("cm", scale, 0, 0, scale, 0, 0)
	c.op("rg", ink[:]...)
	border := ink.mix(0, 0.4)
	c.op("RG", border[:]...)
	c.op("w", 1)
	const low, high, radius, curve = 0.5, noteSide - 0.5, 4.0, 4 * quarterCircle
	c.op("m", low, -high)
	c.op("l", low, -low-radius)
	c.op("c", low, -low-radius+curve, low+radius-curve, -low, low+radius, -low)
	c.op("l", high-radius, -low)
	c.op("c", high-radius+curve, -low, high, -low-radius+curve, high, -low-radius)
	c.op("l", high, -high+radius)
	c.op("c", high, -high+radius-curve, high-radius+curve, -high, high-radius, -high)
	c.op("b")
	text := rgb{0.12, 0.12, 0.12}
	if ink.dark() {
		text = rgb{1, 1, 1}
	}
	c.op("RG", text[:]...)
	c.op("w", 1.5)
	c.op("J", 1)
	for _, l := range [][2]float64{{6, 15}, {10, 15}, {14, 11}} {
		c.op("m", 5, -l[0])
		c.op("l", l[1], -l[0])
	}
	c.op("S")
	return Form{BBox: m.box(0, -max(h, side), max(w, side), 0), Content: c.code}
}

func drawing(a *doc.Annot, ink rgb) Form {
	width := a.Width
	if width <= 0 {
		width = defaultLineWidth
	}
	c := &content{}
	c.op("RG", ink[:]...)
	c.op("w", width)
	c.op("J", 1)
	c.op("j", 1)
	bounds := noBounds()
	for _, stroke := range a.Strokes {
		if points := distinct(stroke); len(points) > 0 {
			c.curve(points, &bounds)
		}
	}
	c.op("S")
	r := bounds.rect(a)
	return Form{BBox: [4]float64{r[0] - width/2, r[1] - width/2, r[2] + width/2, r[3] + width/2}, Content: c.code}
}

type point [2]float64

// A point at the place of the one before has no direction.
func distinct(stroke []float64) []point {
	points := make([]point, 0, len(stroke)/2)
	for i := 0; i+1 < len(stroke); i += 2 {
		p := point{stroke[i], stroke[i+1]}
		if n := len(points); n == 0 || math.Hypot(p[0]-points[n-1][0], p[1]-points[n-1][1]) >= 0.01 {
			points = append(points, p)
		}
	}
	return points
}

// curve passes through every point in the direction from the one before to the one after, except at corners. The
// control points reach a third of the way to the next point, so uneven distances make no loops.
func (c *content) curve(points []point, bounds *bounds) {
	control := func(i int, reach float64) (x, y float64) {
		at, before, after := points[i], points[max(i-1, 0)], points[min(i+1, len(points)-1)]
		inX, inY, outX, outY := at[0]-before[0], at[1]-before[1], after[0]-at[0], after[1]-at[1]
		corner := i > 0 && i < len(points)-1 &&
			inX*outX+inY*outY < cornerCosine*math.Hypot(inX, inY)*math.Hypot(outX, outY)
		dx, dy := after[0]-before[0], after[1]-before[1]
		if d := math.Hypot(dx, dy); corner || d == 0 {
			reach = 0
		} else {
			reach /= d
		}
		return at[0] + dx*reach, at[1] + dy*reach
	}
	x, y := points[0][0], points[0][1]
	bounds.add(x, y)
	c.op("m", x, y)
	if len(points) == 1 {
		c.op("l", x, y)
	}
	for i, to := range points[1:] {
		third := math.Hypot(to[0]-points[i][0], to[1]-points[i][1]) / 3
		x1, y1 := control(i, third)
		x2, y2 := control(i+1, -third)
		bounds.add(x1, y1, x2, y2, to[0], to[1])
		c.op("c", x1, y1, x2, y2, to[0], to[1])
	}
}

// Left, bottom, right, top.
type bounds [4]float64

func noBounds() bounds {
	return bounds{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
}

func (b *bounds) add(points ...float64) {
	for i := 0; i+1 < len(points); i += 2 {
		b[0], b[1] = min(b[0], points[i]), min(b[1], points[i+1])
		b[2], b[3] = max(b[2], points[i]), max(b[3], points[i+1])
	}
}

func (b *bounds) rect(a *doc.Annot) [4]float64 {
	if b[0] > b[2] {
		return a.Rect
	}
	return *b
}
