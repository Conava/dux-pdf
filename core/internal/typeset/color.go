package typeset

import (
	"bytes"
	"cmp"
	"image"
	"image/png"
	"math"
	"slices"

	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
	"golang.org/x/image/vector"
)

// A color font stores a glyph as a graph of paint, which can lead back to itself or multiply without end.
const (
	colorPixels   = 160 // per font size
	maxPaintSteps = 10_000
	maxPaintDepth = 64
	// Pixels and points that one glyph, and all glyphs painted for one box, may go through.
	maxPaintWork  = 1 << 25
	maxLayoutWork = 1 << 29
	// What a point of an outline counts, compared to a pixel.
	pointWork = 16
	// Coordinates further out would take the rasterizer very long.
	maxCoordinate = 8 * maxPictureSide
)

// colorPicture draws a glyph of the COLR table with the first palette. The extents are those of the picture, in font
// units. work counts what it took, also for a glyph that has no picture. costs is what checkGlyphs found. Variations of
// the paint are left out.
func colorPicture(face *font.Face, id font.GID, costs []uint32) (data []byte, extents font.GlyphExtents, work int, ok bool) {
	if face.COLR == nil || len(face.CPAL) == 0 {
		return
	}
	root, found := face.COLR.Search(tables.GlyphID(id))
	if !found {
		return
	}
	p := &painter{face: face, costs: costs, outlines: map[font.GID][]opentype.Segment{}}
	defer func() {
		work = p.work
		if recover() != nil {
			data, ok = nil, false
		}
	}()

	box, clipped := p.clipBox(id)
	if !clipped {
		p.bounds = nothing()
		p.paint(root, identity, clip{}, nil, 0)
		box, p.steps = p.bounds, 0
	}
	dx, dy := box[2]-box[0], box[3]-box[1]
	if p.bad || !(dx > 0 && dy > 0) {
		return
	}
	scale := min(colorPixels/float64(face.Upem()), maxPictureSide/max(dx, dy))
	w := min(maxPictureSide, int(math.Ceil(dx*scale-1e-6)))
	h := min(maxPictureSide, int(math.Ceil(dy*scale-1e-6)))
	// The picture itself and its PNG.
	if !p.spend(4 * w * h) {
		return
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	p.paint(root, matrix{scale, 0, 0, -scale, -box[0] * scale, box[3] * scale}, clip{rect: img.Rect}, img, 0)
	if p.bad {
		return
	}
	var out bytes.Buffer
	if png.Encode(&out, img) != nil || out.Len() > maxPictureBytes {
		return
	}
	extents = font.GlyphExtents{
		XBearing: float32(box[0]), YBearing: float32(box[3]),
		Width: float32(float64(w) / scale), Height: float32(-float64(h) / scale),
	}
	return out.Bytes(), extents, p.work, true
}

type painter struct {
	face        *font.Face
	steps, work int
	bad         bool
	bounds      extent // filled when there is no picture to paint on
	costs       []uint32
	outlines    map[font.GID][]opentype.Segment // decoded once for the picture
}

// spend says whether there is room for more work.
func (p *painter) spend(work int) bool {
	p.work += work
	p.bad = p.bad || p.work > maxPaintWork
	return !p.bad
}

// matrix maps x, y to xx*x + xy*y + dx, yx*x + yy*y + dy, in the order xx, yx, xy, yy, dx, dy.
type matrix [6]float64

var identity = matrix{1, 0, 0, 1, 0, 0}

func (m matrix) apply(x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

// with applies n first.
func (m matrix) with(n matrix) matrix {
	dx, dy := m.apply(n[4], n[5])
	return matrix{
		m[0]*n[0] + m[2]*n[1], m[1]*n[0] + m[3]*n[1],
		m[0]*n[2] + m[2]*n[3], m[1]*n[2] + m[3]*n[3],
		dx, dy,
	}
}

func (m matrix) inverse() (matrix, bool) {
	det := m[0]*m[3] - m[2]*m[1]
	if !(math.Abs(det) > 1e-12) {
		return matrix{}, false
	}
	n := matrix{m[3] / det, -m[1] / det, -m[2] / det, m[0] / det}
	x, y := n.apply(m[4], m[5])
	n[4], n[5] = -x, -y
	return n, true
}

func translated(x, y float64) matrix { return matrix{1, 0, 0, 1, x, y} }

func around(x, y float64, m matrix) matrix { return translated(x, y).with(m).with(translated(-x, -y)) }

func fraction(v tables.Fixed214) float64 { return float64(v) / (1 << 14) }

// Angles are counter-clockwise, with 180 degrees as 1.
func radians(v tables.Fixed214) float64 { return fraction(v) * math.Pi }

func scaling(x, y tables.Fixed214) matrix { return matrix{fraction(x), 0, 0, fraction(y), 0, 0} }

func rotation(angle tables.Fixed214) matrix {
	sin, cos := math.Sincos(radians(angle))
	return matrix{cos, sin, -sin, cos, 0, 0}
}

func skew(x, y tables.Fixed214) matrix {
	return matrix{1, math.Tan(radians(y)), -math.Tan(radians(x)), 1, 0, 0}
}

// clip is where paint can go: in rect, as far as the mask covers it. Without a mask it covers all of rect.
type clip struct {
	rect image.Rectangle
	mask *image.Alpha
}

// paint draws onto dst, or only collects bounds when dst is nil. m maps the coordinates of the paint to dst.
func (p *painter) paint(node tables.PaintTable, m matrix, c clip, dst *image.RGBA, depth int) {
	p.steps++
	p.bad = p.bad || p.steps > maxPaintSteps || depth > maxPaintDepth
	if p.bad || node == nil {
		return
	}
	depth++
	next := func(child tables.PaintTable, n matrix) { p.paint(child, m.with(n), c, dst, depth) }
	switch n := node.(type) {
	case tables.PaintColrLayers:
		children, err := p.face.COLR.LayerList.Resolve(n)
		if err != nil {
			p.bad = true
			return
		}
		for _, child := range children {
			if p.bad {
				break
			}
			next(child, identity)
		}
	case tables.PaintColrLayersResolved: // version 0
		for _, layer := range n {
			if p.bad {
				break
			}
			p.glyph(font.GID(layer.GlyphID), tables.PaintSolid{PaletteIndex: layer.PaletteIndex, Alpha: 1 << 14}, m, c, dst, depth)
		}
	case tables.PaintGlyph:
		p.glyph(font.GID(n.GlyphID), n.Paint, m, c, dst, depth)
	case tables.PaintColrGlyph:
		child, ok := p.face.COLR.Search(tables.GlyphID(n.GlyphID))
		if !ok {
			p.bad = true
			return
		}
		if box, ok := p.clipBox(font.GID(n.GlyphID)); ok && dst != nil {
			c = p.clipTo(c, rectangle(box), m)
		}
		p.paint(child, m, c, dst, depth)

	case tables.PaintSolid:
		p.solid(n.PaletteIndex, n.Alpha, c, dst)
	case tables.PaintVarSolid:
		p.solid(n.PaletteIndex, n.Alpha, c, dst)
	case tables.PaintLinearGradient:
		p.linear(p.stops(n.ColorLine), n.ColorLine.Extend, [6]int16{n.X0, n.Y0, n.X1, n.Y1, n.X2, n.Y2}, m, c, dst)
	case tables.PaintVarLinearGradient:
		p.linear(p.varStops(n.ColorLine), n.ColorLine.Extend, [6]int16{n.X0, n.Y0, n.X1, n.Y1, n.X2, n.Y2}, m, c, dst)
	case tables.PaintRadialGradient:
		p.radial(p.stops(n.ColorLine), n.ColorLine.Extend,
			[6]float64{float64(n.X0), float64(n.Y0), float64(n.Radius0), float64(n.X1), float64(n.Y1), float64(n.Radius1)}, m, c, dst)
	case tables.PaintVarRadialGradient:
		p.radial(p.varStops(n.ColorLine), n.ColorLine.Extend,
			[6]float64{float64(n.X0), float64(n.Y0), float64(n.Radius0), float64(n.X1), float64(n.Y1), float64(n.Radius1)}, m, c, dst)
	case tables.PaintSweepGradient:
		p.sweep(p.stops(n.ColorLine), n.ColorLine.Extend, n.CenterX, n.CenterY, n.StartAngle, n.EndAngle, m, c, dst)
	case tables.PaintVarSweepGradient:
		p.sweep(p.varStops(n.ColorLine), n.ColorLine.Extend, n.CenterX, n.CenterY, n.StartAngle, n.EndAngle, m, c, dst)

	case tables.PaintTransform:
		t := n.Transform
		next(n.Paint, matrix{float64(t.Xx), float64(t.Yx), float64(t.Xy), float64(t.Yy), float64(t.Dx), float64(t.Dy)})
	case tables.PaintVarTransform:
		t := n.Transform
		next(n.Paint, matrix{float64(t.Xx), float64(t.Yx), float64(t.Xy), float64(t.Yy), float64(t.Dx), float64(t.Dy)})
	case tables.PaintTranslate:
		next(n.Paint, translated(float64(n.Dx), float64(n.Dy)))
	case tables.PaintVarTranslate:
		next(n.Paint, translated(float64(n.Dx), float64(n.Dy)))
	case tables.PaintScale:
		next(n.Paint, scaling(n.ScaleX, n.ScaleY))
	case tables.PaintVarScale:
		next(n.Paint, scaling(n.ScaleX, n.ScaleY))
	case tables.PaintScaleAroundCenter:
		next(n.Paint, around(float64(n.CenterX), float64(n.CenterY), scaling(n.ScaleX, n.ScaleY)))
	case tables.PaintVarScaleAroundCenter:
		next(n.Paint, around(float64(n.CenterX), float64(n.CenterY), scaling(n.ScaleX, n.ScaleY)))
	case tables.PaintScaleUniform:
		next(n.Paint, scaling(n.Scale, n.Scale))
	case tables.PaintVarScaleUniform:
		next(n.Paint, scaling(n.Scale, n.Scale))
	case tables.PaintScaleUniformAroundCenter:
		next(n.Paint, around(float64(n.CenterX), float64(n.CenterY), scaling(n.Scale, n.Scale)))
	case tables.PaintVarScaleUniformAroundCenter:
		next(n.Paint, around(float64(n.CenterX), float64(n.CenterY), scaling(n.Scale, n.Scale)))
	case tables.PaintRotate:
		next(n.Paint, rotation(n.Angle))
	case tables.PaintVarRotate:
		next(n.Paint, rotation(n.Angle))
	case tables.PaintRotateAroundCenter:
		next(n.Paint, around(float64(n.CenterX), float64(n.CenterY), rotation(n.Angle)))
	case tables.PaintVarRotateAroundCenter:
		next(n.Paint, around(float64(n.CenterX), float64(n.CenterY), rotation(n.Angle)))
	case tables.PaintSkew:
		next(n.Paint, skew(n.XSkewAngle, n.YSkewAngle))
	case tables.PaintVarSkew:
		next(n.Paint, skew(n.XSkewAngle, n.YSkewAngle))
	case tables.PaintSkewAroundCenter:
		next(n.Paint, around(float64(n.CenterX), float64(n.CenterY), skew(n.XSkewAngle, n.YSkewAngle)))
	case tables.PaintVarSkewAroundCenter:
		next(n.Paint, around(float64(n.CenterX), float64(n.CenterY), skew(n.XSkewAngle, n.YSkewAngle)))

	case tables.PaintComposite:
		if dst == nil {
			next(n.BackdropPaint, identity)
			next(n.SourcePaint, identity)
			return
		}
		if !p.spend(3 * c.rect.Dx() * c.rect.Dy()) {
			return
		}
		backdrop, source := image.NewRGBA(c.rect), image.NewRGBA(c.rect)
		p.paint(n.BackdropPaint, m, c, backdrop, depth)
		p.paint(n.SourcePaint, m, c, source, depth)
		if !p.bad {
			composite(dst, backdrop, source, n.CompositeMode)
		}
	}
}

func (p *painter) clipBox(id font.GID) (extent, bool) {
	switch b, _ := p.face.COLR.ClipList.Search(tables.GlyphID(id)); b := b.(type) {
	case tables.ClipBoxFormat1:
		return extent{float64(b.XMin), float64(b.YMin), float64(b.XMax), float64(b.YMax)}, true
	case tables.ClipBoxFormat2:
		return extent{float64(b.XMin), float64(b.YMin), float64(b.XMax), float64(b.YMax)}, true
	}
	return extent{}, false
}

func rectangle(e extent) []opentype.Segment {
	line := func(op opentype.SegmentOp, x, y float64) opentype.Segment {
		return opentype.Segment{Op: op, Args: [3]opentype.SegmentPoint{{X: float32(x), Y: float32(y)}}}
	}
	return []opentype.Segment{
		line(opentype.SegmentOpMoveTo, e[0], e[1]), line(opentype.SegmentOpLineTo, e[0], e[3]),
		line(opentype.SegmentOpLineTo, e[2], e[3]), line(opentype.SegmentOpLineTo, e[2], e[1]),
	}
}

// outline decodes a glyph. What that takes is paid before, when it is known.
func (p *painter) outline(id font.GID) ([]opentype.Segment, bool) {
	if segments, ok := p.outlines[id]; ok {
		return segments, true
	}
	known := int(id) < len(p.costs)
	if known && !p.spend(pointWork*int(p.costs[id])) {
		return nil, false
	}
	outline, ok := p.face.GlyphDataOutline(id)
	// go-text has no limit for CFF outlines, so those can only be counted afterwards.
	if !ok || !known && !p.spend(pointWork*len(outline.Segments)) {
		p.bad = true
		return nil, false
	}
	p.outlines[id] = outline.Segments
	return outline.Segments, true
}

func (p *painter) glyph(id font.GID, child tables.PaintTable, m matrix, c clip, dst *image.RGBA, depth int) {
	p.steps++
	p.bad = p.bad || p.steps > maxPaintSteps
	if p.bad {
		return
	}
	segments, ok := p.outline(id)
	if !ok || !p.spend(pointWork*len(segments)) {
		return
	}
	if dst == nil {
		for _, s := range segments {
			for _, point := range s.ArgsSlice() {
				x, y := m.apply(float64(point.X), float64(point.Y))
				p.bounds.add(x, y, x, y)
			}
		}
		return
	}
	if inner := p.clipTo(c, segments, m); !inner.rect.Empty() {
		p.paint(child, m, inner, dst, depth)
	}
}

// reach counts the rows and columns that the rasterizer goes through for the edges, which includes those above the
// picture and beside it.
func reach(outline []opentype.Segment, points []float32, r image.Rectangle) (n int) {
	var x, y float32
	for _, s := range outline {
		x0, y0, x1, y1 := x, y, x, y
		for range s.ArgsSlice() {
			x, y = points[0], points[1]
			points = points[2:]
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
		}
		if s.Op != opentype.SegmentOpMoveTo {
			n += int(max(0, min(y1, float32(r.Max.Y))-y0)) + int(x1-x0)
		}
	}
	return n
}

// clipTo narrows c to the inside of an outline.
func (p *painter) clipTo(c clip, outline []opentype.Segment, m matrix) clip {
	bounds := nothing()
	points := make([]float32, 0, 6*len(outline))
	for _, s := range outline {
		for _, point := range s.ArgsSlice() {
			x, y := m.apply(float64(point.X), float64(point.Y))
			// Written so that NaN ends up in range too.
			x, y = max(-maxCoordinate, min(maxCoordinate, x)), max(-maxCoordinate, min(maxCoordinate, y))
			if x != x || y != y {
				x, y = 0, 0
			}
			points = append(points, float32(x), float32(y))
			bounds.add(x, y, x, y)
		}
	}
	if bounds.empty() {
		return clip{}
	}
	r := image.Rect(int(math.Floor(bounds[0])), int(math.Floor(bounds[1])), int(math.Ceil(bounds[2])), int(math.Ceil(bounds[3]))).Intersect(c.rect)
	if r.Empty() || !p.spend(r.Dx()*r.Dy()+reach(outline, points, r)) {
		return clip{}
	}
	z := vector.NewRasterizer(r.Dx(), r.Dy())
	at := func() (float32, float32) {
		x, y := points[0]-float32(r.Min.X), points[1]-float32(r.Min.Y)
		points = points[2:]
		return x, y
	}
	for _, s := range outline {
		switch s.Op {
		case opentype.SegmentOpMoveTo:
			z.ClosePath()
			z.MoveTo(at())
		case opentype.SegmentOpLineTo:
			z.LineTo(at())
		case opentype.SegmentOpQuadTo:
			x1, y1 := at()
			x2, y2 := at()
			z.QuadTo(x1, y1, x2, y2)
		case opentype.SegmentOpCubeTo:
			x1, y1 := at()
			x2, y2 := at()
			x3, y3 := at()
			z.CubeTo(x1, y1, x2, y2, x3, y3)
		}
	}
	z.ClosePath()
	mask := image.NewAlpha(r)
	z.Draw(mask, r, image.Opaque, image.Point{})
	if c.mask != nil {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			i, j := mask.PixOffset(r.Min.X, y), c.mask.PixOffset(r.Min.X, y)
			for k := range r.Dx() {
				mask.Pix[i+k] = uint8((int(mask.Pix[i+k])*int(c.mask.Pix[j+k]) + 127) / 255)
			}
		}
	}
	return clip{r, mask}
}

// rgba is a color with alpha, its parts multiplied by it.
type rgba [4]float64

func (p *painter) color(index uint16, alpha tables.Fixed214) rgba {
	const textColor = 0xffff
	c := tables.ColorRecord{Alpha: 255}
	if index != textColor {
		palette := p.face.CPAL[0]
		if int(index) >= len(palette) {
			p.bad = true
			return rgba{}
		}
		c = palette[index]
	}
	a := float64(c.Alpha) / 255 * max(0, min(1, fraction(alpha)))
	return rgba{float64(c.Red) / 255 * a, float64(c.Green) / 255 * a, float64(c.Blue) / 255 * a, a}
}

type stop struct {
	at    float64
	color rgba
}

func (p *painter) stops(line tables.ColorLine) []stop {
	// They get sorted.
	if !p.spend(pointWork * len(line.ColorStops)) {
		return nil
	}
	out := make([]stop, len(line.ColorStops))
	for i, s := range line.ColorStops {
		out[i] = stop{fraction(s.StopOffset), p.color(s.PaletteIndex, s.Alpha)}
	}
	return out
}

func (p *painter) varStops(line tables.VarColorLine) []stop {
	// They get sorted.
	if !p.spend(pointWork * len(line.ColorStops)) {
		return nil
	}
	out := make([]stop, len(line.ColorStops))
	for i, s := range line.ColorStops {
		out[i] = stop{fraction(s.StopOffset), p.color(s.PaletteIndex, s.Alpha)}
	}
	return out
}

// fill puts the color that shade gives for the middle of each pixel over dst.
func (p *painter) fill(c clip, dst *image.RGBA, shade func(x, y float64) rgba) {
	if dst == nil || !p.spend(c.rect.Dx()*c.rect.Dy()) {
		return
	}
	for y := c.rect.Min.Y; y < c.rect.Max.Y; y++ {
		for x := c.rect.Min.X; x < c.rect.Max.X; x++ {
			cover := 1.0
			if c.mask != nil {
				cover = float64(c.mask.Pix[c.mask.PixOffset(x, y)]) / 255
			}
			if cover == 0 {
				continue
			}
			s := shade(float64(x)+0.5, float64(y)+0.5)
			i := dst.PixOffset(x, y)
			rest := 1 - s[3]*cover
			for k := range 4 {
				dst.Pix[i+k] = uint8(min(255, s[k]*cover*255+float64(dst.Pix[i+k])*rest+0.5))
			}
		}
	}
}

func (p *painter) solid(index uint16, alpha tables.Fixed214, c clip, dst *image.RGBA) {
	color := p.color(index, alpha)
	p.fill(c, dst, func(float64, float64) rgba { return color })
}

// gradient fills with the color line. place gives the position on it for a point in the coordinates of the paint, and
// false where nothing is painted.
func (p *painter) gradient(stops []stop, extend tables.Extend, place func(x, y float64) (float64, bool), m matrix, c clip, dst *image.RGBA) {
	back, ok := m.inverse()
	if !ok || len(stops) == 0 || dst == nil || p.bad {
		return
	}
	slices.SortStableFunc(stops, func(a, b stop) int { return cmp.Compare(a.at, b.at) })
	first, last := stops[0], stops[len(stops)-1]
	span := last.at - first.at
	var table [1024]rgba
	next := 0
	for i := range table {
		at := first.at + span*float64(i)/float64(len(table)-1)
		for next < len(stops)-1 && stops[next].at <= at {
			next++
		}
		from, to := stops[max(0, next-1)], stops[next]
		share := 1.0
		if d := to.at - from.at; d > 0 {
			share = max(0, min(1, (at-from.at)/d))
		}
		for k := range 4 {
			table[i][k] = from.color[k] + share*(to.color[k]-from.color[k])
		}
	}
	p.fill(c, dst, func(x, y float64) rgba {
		t, ok := place(back.apply(x, y))
		if !ok || t != t {
			return rgba{}
		}
		if span <= 0 {
			switch {
			case extend != tables.ExtendPad:
				return rgba{}
			case t < first.at:
				return first.color
			}
			return last.color
		}
		u := (t - first.at) / span
		switch extend {
		case tables.ExtendRepeat:
			u -= math.Floor(u)
		case tables.ExtendReflect:
			u = math.Abs(u - 2*math.Floor(u/2+0.5))
		}
		if u != u {
			return rgba{}
		}
		return table[int(max(0, min(1, u))*float64(len(table)-1)+0.5)]
	})
}

// The color line runs from the first point towards the second, and its lines of equal color run towards the third.
func (p *painter) linear(stops []stop, extend tables.Extend, at [6]int16, m matrix, c clip, dst *image.RGBA) {
	x0, y0 := float64(at[0]), float64(at[1])
	rx, ry := float64(at[4])-x0, float64(at[5])-y0
	nx, ny := ry, -rx
	length := nx*nx + ny*ny
	if length == 0 {
		return
	}
	along := ((float64(at[2])-x0)*nx + (float64(at[3])-y0)*ny) / length
	ex, ey := along*nx, along*ny
	size := ex*ex + ey*ey
	if size == 0 {
		return
	}
	p.gradient(stops, extend, func(x, y float64) (float64, bool) {
		return ((x-x0)*ex + (y-y0)*ey) / size, true
	}, m, c, dst)
}

// The color line goes through circles between two given ones, x0, y0, r0 and x1, y1, r1.
func (p *painter) radial(stops []stop, extend tables.Extend, at [6]float64, m matrix, c clip, dst *image.RGBA) {
	x0, y0, r0 := at[0], at[1], at[2]
	cx, cy, cr := at[3]-x0, at[4]-y0, at[5]-r0
	a := cx*cx + cy*cy - cr*cr
	p.gradient(stops, extend, func(x, y float64) (float64, bool) {
		dx, dy := x-x0, y-y0
		b := dx*cx + dy*cy + r0*cr
		square := dx*dx + dy*dy - r0*r0
		if math.Abs(a) < 1e-9 {
			t := square / (2 * b)
			return t, b != 0 && r0+t*cr >= 0
		}
		root := b*b - a*square
		if root < 0 {
			return 0, false
		}
		root = math.Sqrt(root)
		// The later circle lies on top.
		t, other := (b+root)/a, (b-root)/a
		if other > t {
			t, other = other, t
		}
		if r0+t*cr < 0 {
			t = other
		}
		return t, r0+t*cr >= 0
	}, m, c, dst)
}

func (p *painter) sweep(stops []stop, extend tables.Extend, cx, cy int16, start, end tables.Fixed214, m matrix, c clip, dst *image.RGBA) {
	// These angles are stored less by 180 degrees.
	from, to := (fraction(start)+1)*180, (fraction(end)+1)*180
	p.gradient(stops, extend, func(x, y float64) (float64, bool) {
		angle := math.Atan2(y-float64(cy), x-float64(cx)) * 180 / math.Pi
		if angle < 0 {
			angle += 360
		}
		if from == to {
			if angle < from {
				return math.Inf(-1), extend == tables.ExtendPad
			}
			return math.Inf(1), extend == tables.ExtendPad
		}
		return (angle - from) / (to - from), true
	}, m, c, dst)
}

// composite combines source and backdrop, which have the same size, and puts the result over dst.
func composite(dst, backdrop, source *image.RGBA, mode tables.CompositeMode) {
	r := backdrop.Rect
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i, j := backdrop.PixOffset(x, y), dst.PixOffset(x, y)
			var s, d rgba
			for k := range 4 {
				s[k], d[k] = float64(source.Pix[i+k])/255, float64(backdrop.Pix[i+k])/255
			}
			out := combine(s, d, mode)
			for k := range 4 {
				dst.Pix[j+k] = uint8(max(0, min(255, (out[k]+float64(dst.Pix[j+k])/255*(1-out[3]))*255+0.5)))
			}
		}
	}
}

// combine follows the W3C's "Compositing and Blending".
func combine(s, d rgba, mode tables.CompositeMode) (out rgba) {
	sa, da := s[3], d[3]
	porterDuff := func(fs, fd float64) rgba {
		for k := range 4 {
			out[k] = min(1, s[k]*fs+d[k]*fd)
		}
		return out
	}
	switch mode {
	case tables.CompositeClear:
		return out
	case tables.CompositeSrc:
		return s
	case tables.CompositeDest:
		return d
	case tables.CompositeSrcOver:
		return porterDuff(1, 1-sa)
	case tables.CompositeDestOver:
		return porterDuff(1-da, 1)
	case tables.CompositeSrcIn:
		return porterDuff(da, 0)
	case tables.CompositeDestIn:
		return porterDuff(0, sa)
	case tables.CompositeSrcOut:
		return porterDuff(1-da, 0)
	case tables.CompositeDestOut:
		return porterDuff(0, 1-sa)
	case tables.CompositeSrcAtop:
		return porterDuff(da, 1-sa)
	case tables.CompositeDestAtop:
		return porterDuff(1-da, sa)
	case tables.CompositeXor:
		return porterDuff(1-da, 1-sa)
	case tables.CompositePlus:
		return porterDuff(1, 1)
	}
	var cs, cd [3]float64
	for k := range 3 {
		if sa > 0 {
			cs[k] = min(1, s[k]/sa)
		}
		if da > 0 {
			cd[k] = min(1, d[k]/da)
		}
	}
	mixed := blend(cs, cd, mode)
	for k := range 3 {
		out[k] = s[k]*(1-da) + d[k]*(1-sa) + sa*da*mixed[k]
	}
	out[3] = sa + da*(1-sa)
	return out
}

func blend(s, d [3]float64, mode tables.CompositeMode) (out [3]float64) {
	switch mode {
	case tables.CompositeHslHue:
		return withLuminosity(withSaturation(s, saturation(d)), luminosity(d))
	case tables.CompositeHslSaturation:
		return withLuminosity(withSaturation(d, saturation(s)), luminosity(d))
	case tables.CompositeHslColor:
		return withLuminosity(s, luminosity(d))
	case tables.CompositeHslLuminosity:
		return withLuminosity(d, luminosity(s))
	}
	screen := func(a, b float64) float64 { return a + b - a*b }
	hard := func(s, d float64) float64 {
		if s <= 0.5 {
			return 2 * s * d
		}
		return screen(2*s-1, d)
	}
	for k := range 3 {
		s, d := s[k], d[k]
		v := s // an unknown mode paints over
		switch mode {
		case tables.CompositeScreen:
			v = screen(s, d)
		case tables.CompositeOverlay:
			v = hard(d, s)
		case tables.CompositeDarken:
			v = min(s, d)
		case tables.CompositeLighten:
			v = max(s, d)
		case tables.CompositeColorDodge:
			switch {
			case d == 0:
				v = 0
			case s == 1:
				v = 1
			default:
				v = min(1, d/(1-s))
			}
		case tables.CompositeColorBurn:
			switch {
			case d == 1:
				v = 1
			case s == 0:
				v = 0
			default:
				v = 1 - min(1, (1-d)/s)
			}
		case tables.CompositeHardLight:
			v = hard(s, d)
		case tables.CompositeSoftLight:
			curve := math.Sqrt(d)
			if d <= 0.25 {
				curve = ((16*d-12)*d + 4) * d
			}
			if s <= 0.5 {
				v = d - (1-2*s)*d*(1-d)
			} else {
				v = d + (2*s-1)*(curve-d)
			}
		case tables.CompositeDifference:
			v = math.Abs(s - d)
		case tables.CompositeExclusion:
			v = s + d - 2*s*d
		case tables.CompositeMultiply:
			v = s * d
		}
		out[k] = v
	}
	return out
}

func luminosity(c [3]float64) float64 { return 0.3*c[0] + 0.59*c[1] + 0.11*c[2] }

func saturation(c [3]float64) float64 { return slices.Max(c[:]) - slices.Min(c[:]) }

func withLuminosity(c [3]float64, l float64) [3]float64 {
	d := l - luminosity(c)
	for k := range c {
		c[k] += d
	}
	l = luminosity(c)
	low, high := slices.Min(c[:]), slices.Max(c[:])
	for k := range c {
		if low < 0 {
			c[k] = l + (c[k]-l)*l/(l-low)
		}
		if high > 1 {
			c[k] = l + (c[k]-l)*(1-l)/(high-l)
		}
	}
	return c
}

func withSaturation(c [3]float64, s float64) (out [3]float64) {
	low, high := slices.Min(c[:]), slices.Max(c[:])
	if high > low {
		for k := range c {
			out[k] = (c[k] - low) * s / (high - low)
		}
	}
	return out
}
