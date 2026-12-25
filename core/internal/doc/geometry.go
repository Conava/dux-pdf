package doc

import "math"

// Geometry converts between PDF user space and page coordinates: points from the top left corner of the
// page as displayed, y down.
type Geometry struct {
	Crop     [4]float64 // left, bottom, right, top in PDF user space
	Rotation int        // quarter turns clockwise, those of the file included
}

func (g Geometry) turns() int { return ((g.Rotation % 4) + 4) % 4 }

func (g Geometry) unrotated() (width, height float64) {
	return g.Crop[2] - g.Crop[0], g.Crop[3] - g.Crop[1]
}

func (g Geometry) ToPage(ux, uy float64) (x, y float64) {
	w, h := g.unrotated()
	x, y = ux-g.Crop[0], g.Crop[3]-uy
	switch g.turns() {
	case 1:
		return h - y, x
	case 2:
		return w - x, h - y
	case 3:
		return y, w - x
	}
	return x, y
}

func (g Geometry) ToUser(x, y float64) (ux, uy float64) {
	w, h := g.unrotated()
	switch g.turns() {
	case 1:
		x, y = y, h-x
	case 2:
		x, y = w-x, h-y
	case 3:
		x, y = w-y, x
	}
	return x + g.Crop[0], g.Crop[3] - y
}

// RectToPage converts left, bottom, right, top to x, y, width, height.
func (g Geometry) RectToPage(r [4]float64) [4]float64 {
	x1, y1 := g.ToPage(r[0], r[1])
	x2, y2 := g.ToPage(r[2], r[3])
	return [4]float64{math.Min(x1, x2), math.Min(y1, y2), math.Abs(x2 - x1), math.Abs(y2 - y1)}
}

func (g Geometry) RectToUser(r [4]float64) [4]float64 {
	x1, y1 := g.ToUser(r[0], r[1])
	x2, y2 := g.ToUser(r[0]+r[2], r[1]+r[3])
	return [4]float64{math.Min(x1, x2), math.Min(y1, y2), math.Max(x1, x2), math.Max(y1, y2)}
}

func (g Geometry) QuadToPage(q [8]float64) [8]float64 { return convertQuad(q, g.ToPage) }

func (g Geometry) QuadToUser(q [8]float64) [8]float64 { return convertQuad(q, g.ToUser) }

func convertQuad(q [8]float64, convert func(x, y float64) (float64, float64)) [8]float64 {
	for i := 0; i < len(q); i += 2 {
		q[i], q[i+1] = convert(q[i], q[i+1])
	}
	return q
}
