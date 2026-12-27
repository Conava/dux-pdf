package appearance

import (
	"math"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

const (
	endingSize = 6.0 // times the width of the line, as other viewers do
	maxCloud   = 2.0
	maxArcs    = 200 // on a side
	leastPart  = 0.5 // a knee closer than this to the tip or to the box is none
)

// callout draws the line from the tip over its knee to the side of the box that faces it, with what is at its end. It
// returns the points of the line, nil when the tip is under the box. m turns the upright drawing into user space.
func (c *content) callout(a *doc.Annot, ink rgb, m matrix, box bounds, drawn *bounds) ([]float64, error) {
	tipX, tipY := m.undo(a.Tip[0], a.Tip[1])
	endX, endY, ok := nearestSide(tipX, tipY, box)
	if !ok {
		return nil, nil
	}
	points := [][2]float64{{tipX, tipY}}
	extras := a.Extra()
	if extras.Knee != nil {
		x, y := m.undo(extras.Knee[0], extras.Knee[1])
		sideX, sideY, outside := nearestSide(x, y, box)
		if outside && math.Hypot(x-tipX, y-tipY) > leastPart && math.Hypot(x-sideX, y-sideY) > leastPart {
			points, endX, endY = append(points, [2]float64{x, y}), sideX, sideY
		}
	}
	points = append(points, [2]float64{endX, endY})

	thick := a.Border
	if thick <= 0 {
		thick = calloutWidth
	}
	if err := c.stroke(a.BorderColor, ink, thick); err != nil {
		return nil, err
	}
	var fill *rgb
	if extras.EndingFill != "" {
		color, err := parseColor(&doc.Annot{Color: extras.EndingFill})
		if err != nil {
			return nil, err
		}
		fill = &color
	}
	toX, toY := points[1][0]-tipX, points[1][1]-tipY
	length := math.Hypot(toX, toY)
	if length == 0 {
		return nil, nil
	}
	size := min(endingSize*thick, length/2)
	shape, short := endingShape(extras.Ending, size)
	// ux, uy point along the line from the tip, and -uy, ux across it.
	ux, uy := toX/length, toY/length
	c.dash(nil)
	c.op("m", tipX+ux*short, tipY+uy*short)
	for _, p := range points[1:] {
		c.op("l", p[0], p[1])
	}
	c.op("S")
	if len(shape.parts) > 0 {
		// Round joins, since the point of an arrow would reach far past the tip.
		c.code = append(c.code, "q 1 j\n"...)
		operator := "S"
		if shape.closed && fill != nil {
			c.op("rg", fill[:]...)
			operator = "B"
		}
		for i, part := range shape.parts {
			placed := make([]float64, len(part))
			for j := 0; j+1 < len(part); j += 2 {
				placed[j], placed[j+1] = tipX+ux*part[j]-uy*part[j+1], tipY+uy*part[j]+ux*part[j+1]
			}
			switch {
			case i == 0:
				c.op("m", placed...)
			case len(placed) == 6:
				c.op("c", placed...)
			default:
				c.op("l", placed...)
			}
		}
		if shape.closed {
			c.op("h")
		}
		c.op(operator)
		c.op("Q")
	}
	reach := thick / 2
	for _, p := range points {
		drawn.add(p[0]-reach, p[1]-reach, p[0]+reach, p[1]+reach)
	}
	if len(shape.parts) > 0 {
		far := size*1.2 + thick
		drawn.add(tipX-far, tipY-far, tipX+far, tipY+far)
	}
	line := make([]float64, 0, 2*len(points))
	for _, p := range points {
		x, y := m.apply(p[0], p[1])
		line = append(line, x, y)
	}
	return line, nil
}

// path is in points along the line from the tip and across it. Each part is a point, or the three of a curve.
type path struct {
	parts  [][]float64
	closed bool
}

// endingShape draws nothing for a name that isn't one of the specification. short is how much of the line it takes.
func endingShape(name string, size float64) (shape path, short float64) {
	half := size / 2
	line := func(points ...[]float64) path { return path{parts: points} }
	closed := func(points ...[]float64) path { return path{parts: points, closed: true} }
	switch name {
	case "Square":
		return closed([]float64{-half, -half}, []float64{half, -half}, []float64{half, half}, []float64{-half, half}), half
	case "Circle":
		h := half * quarterCircle
		return closed([]float64{half, 0}, []float64{half, h, h, half, 0, half}, []float64{-h, half, -half, h, -half, 0},
			[]float64{-half, -h, -h, -half, 0, -half}, []float64{h, -half, half, -h, half, 0}), half
	case "Diamond":
		return closed([]float64{half, 0}, []float64{0, half}, []float64{-half, 0}, []float64{0, -half}), half
	case "OpenArrow":
		return line([]float64{size, half}, []float64{0, 0}, []float64{size, -half}), 0
	case "ClosedArrow":
		return closed([]float64{size, half}, []float64{0, 0}, []float64{size, -half}), size
	case "Butt":
		return line([]float64{0, -half}, []float64{0, half}), 0
	case "ROpenArrow":
		return line([]float64{0, half}, []float64{size, 0}, []float64{0, -half}), 0
	case "RClosedArrow":
		return closed([]float64{0, half}, []float64{size, 0}, []float64{0, -half}), size
	case "Slash":
		// 30 degrees clockwise from across the line
		x, y := half*0.5, half*math.Sqrt(3)/2
		return line([]float64{-x, -y}, []float64{x, y}), 0
	}
	return path{}, 0
}

// cloud is a closed path of arcs that bulge out of the box, and reach is how far they do.
func (c *content) cloud(x, y, width, height, intensity, line float64) (reach float64) {
	const bulge = 0.4 // of an arc's chord
	chord := 4 + 5*min(intensity, maxCloud) + line
	corners := [4][2]float64{{x, y}, {x + width, y}, {x + width, y + height}, {x, y + height}}
	c.op("m", x, y)
	for i, from := range corners {
		to := corners[(i+1)%4]
		dx, dy := to[0]-from[0], to[1]-from[1]
		length := math.Hypot(dx, dy)
		arcs := int(max(min(math.Round(length/chord), maxArcs), 1))
		reach = max(reach, bulge*length/float64(arcs))
		// out of the box, which the sides go around counterclockwise
		outX, outY := dy*bulge*4/3/float64(arcs), -dx*bulge*4/3/float64(arcs)
		for n := range arcs {
			x0, y0 := from[0]+dx*float64(n)/float64(arcs), from[1]+dy*float64(n)/float64(arcs)
			x1, y1 := from[0]+dx*float64(n+1)/float64(arcs), from[1]+dy*float64(n+1)/float64(arcs)
			c.op("c", x0+outX, y0+outY, x1+outX, y1+outY, x1, y1)
		}
	}
	c.op("h")
	return reach
}
