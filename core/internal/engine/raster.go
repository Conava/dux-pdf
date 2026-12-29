package engine

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"math"
	"slices"
	"unicode"
)

const (
	bestDPI   = 300
	lowestDPI = 100

	bandPixels  = 2 << 20
	jpegQuality = 90
)

// MaxPicture is how many pixels a picture has at most that stands for a page. Tests lower it.
var MaxPicture = 40_000_000

// Picture is a page as it looks without its annotations, not turned, with black areas.
type Picture struct {
	Width, Height int
	Gray          bool // one byte for each pixel, else three
	// Data is a JPEG, or else the pixels in rows from the top, packed with zlib.
	JPEG bool
	Data []byte
	Crop [4]float64 // what it shows, in user space: left, bottom, right, top
	// Text has the characters outside of the areas, in the order in which a page would draw them.
	Text []Glyph
}

// Raster takes areas in user space, as left, bottom, right and top. They are black in the pixels themselves, and a
// pixel that is only touched by one is black too.
func Raster(ctx context.Context, e Engine, src *Source, page int, areas [][4]float64) (Picture, error) {
	areas, err := orderedAreas(areas)
	if err != nil {
		return Picture{}, err
	}
	return onDocument(ctx, e, src, func(g guarded) (Picture, error) {
		box, err := g.Box(page)
		if err != nil {
			return Picture{}, err
		}
		size, err := pictureSize(box.Crop, bestDPI, MaxPicture)
		if err != nil {
			return Picture{}, err
		}
		if size.dpi < lowestDPI {
			return Picture{}, newError(CodeTooLarge, "a page of %.0f x %.0f points is too large for a picture", box.Width, box.Height)
		}
		picture := Picture{Width: size.w, Height: size.h, Crop: box.Crop, Gray: true}
		colors := make([]byte, 3*size.w*size.h)
		err = size.bands(ctx, g, page, box.Rotation, func(top int, pixels []byte) error {
			size.blacken(pixels, top, areas)
			gray := picture.Gray
			row := colors[3*top*size.w:]
			for i := range len(pixels) / 4 {
				b, g, r := pixels[4*i], pixels[4*i+1], pixels[4*i+2]
				gray = gray && r == g && g == b
				row[3*i], row[3*i+1], row[3*i+2] = r, g, b
			}
			picture.Gray = gray
			return nil
		})
		if err != nil {
			return Picture{}, err
		}
		if picture.Gray {
			for i := range size.w * size.h {
				colors[i] = colors[3*i]
			}
			colors = colors[:size.w*size.h]
		}
		if err := picture.pack(colors); err != nil {
			return Picture{}, err
		}
		characters, err := ask(g, textLimit, func(d document) ([]character, error) {
			reader, ok := d.(characterReader)
			if !ok {
				return nil, errors.ErrUnsupported
			}
			return reader.characters(page, areas)
		})
		picture.Text = glyphs(characters, box.Crop, areas)
		return picture, err
	})
}

// A JPEG blurs letters, so it has to be much smaller to be taken.
func (p *Picture) pack(pixels []byte) error {
	var exact, blurred bytes.Buffer
	z := zlib.NewWriter(&exact)
	_, err := z.Write(pixels)
	if err = errors.Join(err, z.Close()); err != nil {
		return err
	}
	var drawn image.Image
	bounds := image.Rect(0, 0, p.Width, p.Height)
	if p.Gray {
		drawn = &image.Gray{Pix: pixels, Stride: p.Width, Rect: bounds}
	} else {
		colors := image.NewRGBA(bounds)
		for i := range p.Width * p.Height {
			copy(colors.Pix[4*i:], pixels[3*i:3*i+3])
			colors.Pix[4*i+3] = 0xff
		}
		drawn = colors
	}
	if err := jpeg.Encode(&blurred, drawn, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return err
	}
	if p.JPEG = blurred.Len() < exact.Len()/3; p.JPEG {
		exact = blurred
	}
	p.Data = bytes.Clone(exact.Bytes())
	return nil
}

func onDocument[T any](ctx context.Context, e Engine, src *Source, do func(guarded) (T, error)) (T, error) {
	var none T
	found := make(chan T, 1)
	err := e.With(ctx, src, Background, func(d Doc) error {
		g, ok := d.(guarded)
		if !ok {
			return errors.ErrUnsupported
		}
		result, err := do(g)
		if err == nil {
			found <- result
		}
		return err
	})
	if err != nil {
		return none, err
	}
	return <-found, nil
}

// A mark that can't be read must not leave its place readable, so it is an error.
func orderedAreas(areas [][4]float64) ([][4]float64, error) {
	if len(areas) == 0 {
		return nil, errors.New("no area to redact")
	}
	ordered := make([][4]float64, len(areas))
	for i, a := range areas {
		for _, n := range a {
			if math.IsNaN(n) || math.IsInf(n, 0) {
				return nil, errors.New("an area to redact has no place")
			}
		}
		ordered[i] = [4]float64{min(a[0], a[2]), min(a[1], a[3]), max(a[0], a[2]), max(a[1], a[3])}
	}
	return ordered, nil
}

type pixelSize struct {
	crop [4]float64
	w, h int
	dpi  float64
}

func pictureSize(crop [4]float64, dpi float64, most int) (pixelSize, error) {
	width, height := crop[2]-crop[0], crop[3]-crop[1]
	if !(width > 0 && height > 0) || math.IsInf(width*height, 0) {
		return pixelSize{}, newError(CodeDamaged, "the page has no size")
	}
	scale := min(dpi/72, math.Sqrt(float64(most)/(width*height)), maxSide/width, maxSide/height)
	side := func(points float64) int { return max(int(math.Round(points*scale)), 1) }
	return pixelSize{crop, side(width), side(height), scale * 72}, nil
}

// bands draws the page in parts, as BGRx, so that none takes long.
func (s pixelSize) bands(ctx context.Context, d Doc, page, turned int, each func(top int, pixels []byte) error) error {
	rows := max(bandPixels/s.w, 1)
	buffer := make([]byte, 4*s.w*min(rows, s.h))
	for top := 0; top < s.h; top += rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		pixels := buffer[:4*s.w*min(rows, s.h-top)]
		if err := d.Render(RenderRequest{
			Page: page, Rotation: -turned, Bare: true, W: s.w, H: s.h, Y: top, Width: s.w, Height: len(pixels) / 4 / s.w,
		}, pixels); err != nil {
			return err
		}
		if err := each(top, pixels); err != nil {
			return err
		}
	}
	return nil
}

// span returns the pixels that an area touches: from left and top up to, but not including, right and bottom.
func (s pixelSize) span(area [4]float64) (left, top, right, bottom int) {
	x := float64(s.w) / (s.crop[2] - s.crop[0])
	y := float64(s.h) / (s.crop[3] - s.crop[1])
	cut := func(at float64, most int) int { return int(min(max(at, 0), float64(most))) }
	return cut(math.Floor((area[0]-s.crop[0])*x), s.w), cut(math.Floor((s.crop[3]-area[3])*y), s.h),
		cut(math.Floor((area[2]-s.crop[0])*x)+1, s.w), cut(math.Floor((s.crop[3]-area[1])*y)+1, s.h)
}

func (s pixelSize) blacken(pixels []byte, first int, areas [][4]float64) {
	rows := len(pixels) / 4 / s.w
	for _, area := range areas {
		left, top, right, bottom := s.span(area)
		for y := max(top-first, 0); y < min(bottom-first, rows); y++ {
			if left < right {
				clear(pixels[4*(y*s.w+left) : 4*(y*s.w+right)])
			}
		}
	}
}

const (
	checkedBlock = 24 // pixels a side that are compared by their average, since a JPEG has other single pixels
	// A page that is no picture has the same lines and letters as before, so fewer pixels show it.
	removalParts = 2

	mostLeft      = 60 // how bright an area may be, since a JPEG isn't exact beside a bright edge
	mostDifferent = 32
	samePlace     = 0.01
)

// CheckRedaction draws and reads both pages again. It fails when something is left in an area, and when the rest looks
// different. Annotations don't count.
func CheckRedaction(ctx context.Context, e Engine, original *Source, from int, result *Source, to int, areas [][4]float64) error {
	return checkRedaction(ctx, e, original, from, nil, result, to, areas, nil, nil, nil)
}

// CheckRemoval is CheckRedaction for a page that isn't a picture. It fails too when text outside of the areas is gone
// from before, which has the same pages as result, only with the old numbers of characters. Some fonts don't say what
// their characters mean, and then programs take these numbers for it. changed has places that may look different, and
// unseen those of removed letters that weren't visible. painted has the areas whose black box differs from them.
func CheckRemoval(
	ctx context.Context, e Engine, original *Source, from int, before, result *Source, to int, areas, changed, unseen [][4]float64,
	painted ...Painted,
) error {
	return checkRedaction(ctx, e, original, from, before, result, to, areas, changed, unseen, painted)
}

// Painted is an area with a black box of another length. Behind is the color that the page has in what the box leaves of
// the area, nil when it covers all of it.
type Painted struct {
	Area, Black [4]float64
	Behind      *[3]uint8
}

func checkRedaction(
	ctx context.Context, e Engine, original *Source, from int, readable, result *Source, to int, areas, changed, unseen [][4]float64,
	painted []Painted,
) error {
	text := readable != nil
	areas, err := orderedAreas(areas)
	if err != nil {
		return err
	}
	before, err := onDocument(ctx, e, original, func(g guarded) (look, error) {
		box, err := g.Box(from)
		if err != nil {
			return look{}, err
		}
		parts := 1
		if text {
			parts = removalParts
		}
		size, err := pictureSize(box.Crop, float64(bestDPI/parts), MaxPicture)
		if err != nil {
			return look{}, err
		}
		black, around := boxesOf(areas, painted)
		l := look{pixelSize: size, covered: size.cover(black, append(around, changed...)), block: checkedBlock / parts}
		var beyond [][4]float64
		beyond, l.behind = size.beyond(painted, slices.Concat(areas, changed))
		l.even = true
		if text {
			page, err := g.Text(from)
			if err != nil {
				return look{}, err
			}
			l.count(page, slices.Concat(areas, changed, unseen))
			if below(page, beyond, slices.Concat(areas, changed, unseen)) {
				return look{}, errors.New("a black box covers a character outside of the redacted areas")
			}
		}
		err = l.draw(ctx, g, from, box.Rotation)
		return l, err
	})
	if err != nil {
		return err
	}
	if before.other {
		return errors.New("a black box covers something outside of the redacted areas")
	}
	if text {
		read, err := onDocument(ctx, e, readable, func(g guarded) (PageText, error) { return g.Text(to) })
		if err != nil {
			return err
		}
		if before.lacks(read) {
			return errors.New("a character outside of the redacted areas is gone")
		}
	}
	after, err := onDocument(ctx, e, result, func(g guarded) (look, error) {
		box, err := g.Box(to)
		if err != nil {
			return look{}, err
		}
		for i, at := range before.crop {
			if math.Abs(at-box.Crop[i]) > samePlace {
				return look{}, errors.New("a redacted page has another size")
			}
		}
		text, err := g.Text(to)
		if err != nil {
			return look{}, err
		}
		for _, b := range text.Boxes {
			// PDFium adds spaces and line ends without a size.
			if (b[0] < b[2] || b[1] < b[3]) && inside((b[0]+b[2])/2, (b[1]+b[3])/2, areas) {
				return look{}, errors.New("a character is left in a redacted area")
			}
		}
		l := look{pixelSize: before.pixelSize, covered: before.covered, behind: before.pixelSize.behind(areas, painted), block: before.block}
		err = l.draw(ctx, g, to, box.Rotation)
		return l, err
	})
	switch {
	case err != nil:
		return err
	case after.bright:
		return errors.New("a redacted area isn't black")
	case after.other:
		return errors.New("something is left beside a black box")
	case !before.like(after):
		return errors.New("a redacted page looks different outside of its areas")
	}
	return nil
}

func inside(x, y float64, areas [][4]float64) bool {
	for _, a := range areas {
		if x >= a[0] && x <= a[2] && y >= a[1] && y <= a[3] {
			return true
		}
	}
	return false
}

type coverage byte

const (
	uncovered coverage = iota
	edge               // of an area, or next to it
	covered
)

// cover says for each pixel whether it is in an area. The pixels of changed places count as those at an edge.
func (s pixelSize) cover(areas, changed [][4]float64) []coverage {
	found := make([]coverage, s.w*s.h)
	for _, place := range changed {
		left, top, right, bottom := s.span(place)
		for y := max(top-1, 0); y < min(bottom+1, s.h); y++ {
			for x := max(left-1, 0); x < min(right+1, s.w); x++ {
				found[y*s.w+x] = edge
			}
		}
	}
	for _, area := range areas {
		left, top, right, bottom := s.span(area)
		for y := max(top-1, 0); y < min(bottom+1, s.h); y++ {
			for x := max(left-1, 0); x < min(right+1, s.w); x++ {
				how := edge
				if x > left && x < right-1 && y > top && y < bottom-1 {
					how = covered
				}
				found[y*s.w+x] = max(found[y*s.w+x], how)
			}
		}
	}
	return found
}

// boxesOf returns what is black. around has what else is left out of the comparison: the areas that their box doesn't
// cover.
func boxesOf(areas [][4]float64, painted []Painted) (black, around [][4]float64) {
	boxes := make(map[[4]float64][4]float64, len(painted))
	for _, p := range painted {
		boxes[p.Area] = p.Black
	}
	black = slices.Clone(areas)
	for i, a := range black {
		if box, found := boxes[a]; found {
			black[i], around = box, append(around, a)
		}
	}
	return black, around
}

type behindPixel struct {
	at    int
	color [3]uint8
	part  int // for an even part, which has the color of its first pixel
}

// beyond returns the parts of black boxes that are outside their areas, and their pixels without those of places that
// may look different.
func (s pixelSize) beyond(painted []Painted, places [][4]float64) (parts [][4]float64, pixels []behindPixel) {
	for _, p := range painted {
		for side := range 4 {
			part := p.Black
			if outer := p.Black[side] - p.Area[side]; side < 2 && outer < 0 {
				part[side+2] = p.Area[side]
			} else if side >= 2 && outer > 0 {
				part[side-2] = p.Area[side]
			} else {
				continue
			}
			left, top, right, bottom := s.span(part)
			for y := top + 1; y < bottom-1; y++ {
				for x := left + 1; x < right-1; x++ {
					if !slices.ContainsFunc(places, func(a [4]float64) bool {
						l, t, r, b := s.span(a)
						return x >= l-1 && x <= r && y >= t-1 && y <= b
					}) {
						pixels = append(pixels, behindPixel{at: y*s.w + x, part: len(parts)})
					}
				}
			}
			parts = append(parts, part)
		}
	}
	slices.SortFunc(pixels, func(a, b behindPixel) int { return a.at - b.at })
	return parts, pixels
}

// below says whether a character outside of the places is in one of the parts.
func below(text PageText, parts, places [][4]float64) bool {
	const edge = 0.5
	for i, r := range text.Runes {
		b := text.Boxes[i]
		if r <= ' ' || unicode.IsSpace(r) || b == ([4]float64{}) || touches(b, places) {
			continue
		}
		for _, p := range parts {
			if min(b[2], p[2])-max(b[0], p[0]) > edge && min(b[3], p[3])-max(b[1], p[1]) > min(b[3]-b[1], p[3]-p[1])/4 {
				return true
			}
		}
	}
	return false
}

// behind returns the pixels that have to show the page's own color, without those at an edge and those that the box of
// another area covers.
func (s pixelSize) behind(areas [][4]float64, painted []Painted) (pixels []behindPixel) {
	const clear = 2
	black, _ := boxesOf(areas, painted)
	spans := make([][4]int, len(black))
	for i, b := range black {
		spans[i][0], spans[i][1], spans[i][2], spans[i][3] = s.span(b)
	}
	covered := func(x, y int) bool {
		return slices.ContainsFunc(spans, func(b [4]int) bool { return x >= b[0]-clear && x < b[2]+clear && y >= b[1]-clear && y < b[3]+clear })
	}
	for _, p := range painted {
		if p.Behind == nil {
			continue
		}
		left, top, right, bottom := s.span(p.Area)
		for y := top + clear; y < bottom-clear; y++ {
			for x := left + clear; x < right-clear; x++ {
				if !covered(x, y) {
					pixels = append(pixels, behindPixel{at: y*s.w + x, color: *p.Behind})
				}
			}
		}
	}
	slices.SortFunc(pixels, func(a, b behindPixel) int { return a.at - b.at })
	return pixels
}

// look has the sums of the colors in each block of a page, without its areas.
type look struct {
	pixelSize
	block   int // pixels a side
	covered []coverage
	sums    [][3]int
	counts  []int
	bright  bool // somewhere in a black box
	behind  []behindPixel
	other   bool // somewhere beside a black box
	even    bool // behind has parts that are to be of one color, whichever it is
	firsts  map[int][3]uint8
	outside map[rune]int
}

// count has the characters that don't touch any of the places.
func (l *look) count(text PageText, places [][4]float64) {
	l.outside = map[rune]int{}
	for i, r := range text.Runes {
		// How a hyphen is read depends on what follows it.
		if b := text.Boxes[i]; r > ' ' && r != '-' && b != ([4]float64{}) && !touches(b, places) {
			l.outside[r]++
		}
	}
}

func (l *look) lacks(text PageText) bool {
	found := map[rune]int{}
	for _, r := range text.Runes {
		found[r]++
	}
	for r, count := range l.outside {
		if found[r] < count {
			return true
		}
	}
	return false
}

func (l *look) draw(ctx context.Context, d Doc, page, turned int) error {
	across := (l.w + l.block - 1) / l.block
	blocks := across * ((l.h + l.block - 1) / l.block)
	l.sums, l.counts = make([][3]int, blocks), make([]int, blocks)
	return l.bands(ctx, d, page, turned, func(top int, pixels []byte) error {
		for y := range len(pixels) / 4 / l.w {
			row, how := pixels[4*y*l.w:][:4*l.w], l.covered[(top+y)*l.w:][:l.w]
			first, _ := slices.BinarySearchFunc(l.behind, (top+y)*l.w, func(p behindPixel, at int) int { return p.at - at })
			for _, p := range l.behind[first:] {
				if p.at >= (top+y+1)*l.w {
					break
				}
				x := p.at % l.w
				if l.even {
					if _, ok := l.firsts[p.part]; !ok {
						if l.firsts == nil {
							l.firsts = map[int][3]uint8{}
						}
						l.firsts[p.part] = [3]uint8{row[4*x+2], row[4*x+1], row[4*x]}
					}
					p.color = l.firsts[p.part]
				}
				for i := range p.color {
					// PDFium draws blue first.
					l.other = l.other || math.Abs(float64(row[4*x+i])-float64(p.color[2-i])) > mostDifferent
				}
			}
			for from := 0; from < l.w; from += l.block {
				count, sum := 0, [3]int{}
				for x := from; x < min(from+l.block, l.w); x++ {
					b, g, r := row[4*x], row[4*x+1], row[4*x+2]
					switch how[x] {
					case covered:
						l.bright = l.bright || max(r, g, b) > mostLeft
					case uncovered:
						count++
						sum[0], sum[1], sum[2] = sum[0]+int(r), sum[1]+int(g), sum[2]+int(b)
					}
				}
				block := (top+y)/l.block*across + from/l.block
				l.counts[block] += count
				for i := range sum {
					l.sums[block][i] += sum[i]
				}
			}
		}
		return nil
	})
}

func (l *look) like(other look) bool {
	for block, sums := range l.sums {
		// A few pixels between areas or at the end of the page say nothing.
		if l.counts[block] < l.block*l.block/4 {
			continue
		}
		for color, sum := range sums {
			if d := sum - other.sums[block][color]; max(d, -d) > mostDifferent*l.counts[block] {
				return false
			}
		}
	}
	return true
}
