package redact

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"slices"

	"golang.org/x/image/ccitt"
)

const maxSide = 1 << 17 // pixels

// picture is an image whose pixels can be changed.
type picture struct {
	width, height int
	colors, depth int
	row           int
	data          []byte
	lines         *image.YCbCr // in place of data
	quality       int          // of the JPEG that it is written as, or 0
	predicted     bool
	black         []uint32 // one pixel
	changed       bool
}

// overImage tells whether an area meets the image that is drawn into the unit square.
func (w *walker) overImage() bool {
	return len(w.onImage(1, 1)) > 0
}

// onImage returns the areas as they are in pixels, where y goes down.
func (w *walker) onImage(width, height int) (marks []mark) {
	t := matrix{1 / float64(width), 0, 0, -1 / float64(height), 0, 1}.then(w.st.ctm)
	whole := rect{0, 0, float64(width), float64(height)}.corners()
	w.spend(len(w.marks))
	for _, m := range w.marks {
		m = m.in(t)
		if inner := m.shrunk(touch); !inner.misses(whole) && len(inner.cut(whole)) > 0 {
			marks = append(marks, m)
		}
	}
	return marks
}

// image returns a copy in which the pixels in the areas are black. What says where the image is transparent is changed
// at the same places.
// What the clips and the edge of the page hide gets the colors beside it. The result is nil when nothing had to change.
func (w *walker) image(stream *Stream) (made *Stream, visible bool) {
	w.touched()
	if w.st.fillOdd && w.get(stream.Dict["ImageMask"]) == true {
		unsure("a pattern in an area")
	}
	d := kept(stream.Dict, "Type", "Subtype", "Width", "Height", "ColorSpace", "BitsPerComponent", "ImageMask", "Decode",
		"Interpolate", "Intent", "OC", "StructParent")
	p := w.picture(stream, false)
	masked := false
	var masks []*picture
	for name, inverse := range map[Name]bool{"SMask": false, "Mask": true} {
		value := w.get(stream.Dict[name])
		mask, ok := value.(*Stream)
		if !ok {
			if list, isList := value.(Array); isList {
				// Colors that are transparent. They have to stay exactly as they are.
				d[name] = list
				p.exact()
			}
			continue
		}
		at := w.picture(mask, true)
		// Nothing is shown there, so a pixel of the mask that is larger than those of the image can't uncover any.
		at.black = []uint32{0}
		if inverse != w.inverted(mask.Dict) {
			at.black = []uint32{1<<at.depth - 1}
		}
		w.blacken(at)
		w.hide(at, nil)
		masks = append(masks, at)
		md := kept(mask.Dict, "Type", "Subtype", "Width", "Height", "ColorSpace", "BitsPerComponent", "ImageMask", "Decode",
			"Interpolate", "Matte")
		if _, isRef := stream.Dict[name].(Ref); isRef && !at.changed && complete(md, mask.Dict) {
			d[name] = stream.Dict[name]
			continue
		}
		masked = true
		w.replace(stream.Dict[name])
		d[name] = w.add(at.packed(md))
	}
	w.blacken(p)
	if !w.hide(p, masks) {
		return nil, false
	}
	if !p.changed && !masked && complete(d, stream.Dict) {
		return nil, true
	}
	return w.add(p.packed(d)), true
}

// hide replaces what nobody can see of an image, for example what was cropped, by the nearest pixels. These stay as they
// are, so the edge looks the same. masks say where the image itself is transparent.
func (w *walker) hide(p *picture, masks []*picture) (visible bool) {
	onPage := matrix{1 / float64(p.width), 0, 0, -1 / float64(p.height), 0, 1}.then(w.st.ctm)
	rows, whole := w.visible(p.width, p.height, onPage)
	for _, mask := range masks {
		whole = w.unmasked(rows, mask, p) && whole
	}
	if whole {
		return true
	}
	first := slices.IndexFunc(rows, func(row []stretch) bool { return len(row) > 0 })
	if first < 0 {
		return false
	}
	w.spend(p.height * (1 + p.width/16))
	last := first
	for y, row := range rows {
		if len(row) == 0 {
			continue
		}
		last = y
		at := 0
		for i, seen := range row {
			middle := at
			if i > 0 {
				middle = (at + seen.from) / 2
				p.repeat(y, at, middle, y, at-1)
			}
			p.repeat(y, middle, seen.from, y, seen.from)
			at = seen.to
		}
		p.repeat(y, at, p.width, y, at-1)
	}
	for y, row := range rows {
		if len(row) == 0 {
			from := min(max(y, first), last)
			for len(rows[from]) == 0 {
				from--
			}
			p.copyRow(y, from)
		}
	}
	return true
}

// unmasked takes from the rows of an image what its mask leaves nothing of. whole says that this is nothing.
func (w *walker) unmasked(rows [][]stretch, mask, p *picture) (whole bool) {
	const faint = 12.0 / 255 // a viewer draws that so weakly that nobody notices it
	nothing, most := float64(mask.black[0]), float64(uint32(1)<<mask.depth-1)
	w.spend(mask.width * mask.height / 8)
	shown := make([][]stretch, mask.height)
	for y := range shown {
		row := mask.data[y*mask.row:][:mask.row]
		for x := range mask.width {
			if math.Abs(float64(mask.value(row, x))-nothing) <= faint*most {
				continue
			}
			// The next pixels are blended with it.
			from, to := (x-1)*p.width/mask.width-1, ((x+2)*p.width+mask.width-1)/mask.width+1
			from, to = max(from, 0), min(to, p.width)
			if last := len(shown[y]) - 1; last >= 0 && shown[y][last].to >= from {
				shown[y][last].to = to
			} else {
				shown[y] = append(shown[y], stretch{from, to})
			}
		}
	}
	whole = true
	for y := range rows {
		var seen []stretch
		for from, to := (y-1)*mask.height/p.height-1, ((y+2)*mask.height+p.height-1)/p.height+1; from < to; from++ {
			if from >= 0 && from < mask.height {
				seen = append(seen, shown[from]...)
			}
		}
		w.spend(1 + len(seen))
		if seen = joined(seen); len(seen) != 1 || seen[0] != (stretch{0, p.width}) {
			whole, rows[y] = false, common(rows[y], seen)
		}
	}
	return whole
}

func (p *picture) repeat(y, from, to, sourceY, sourceX int) {
	if p.lines != nil {
		for x := from; x < to; x++ {
			p.copyPixel(x, y, sourceX, sourceY)
		}
		return
	}
	if from >= to {
		return
	}
	row := p.data[y*p.row:][:p.row]
	before := bytes.Clone(row)
	pixel := make([]uint32, p.colors)
	for i := range pixel {
		pixel[i] = p.value(row, sourceX*p.colors+i)
	}
	for x := from; x < to; x++ {
		for i, value := range pixel {
			p.set(row, x*p.colors+i, value)
		}
	}
	p.changed = p.changed || !bytes.Equal(row, before)
}

func (p *picture) copyRow(y, from int) {
	if p.lines != nil {
		for x := range p.width {
			p.copyPixel(x, y, x, from)
		}
		return
	}
	row, source := p.data[y*p.row:][:p.row], p.data[from*p.row:][:p.row]
	p.changed = p.changed || !bytes.Equal(row, source)
	copy(row, source)
}

func (p *picture) copyPixel(x, y, fromX, fromY int) {
	l := p.lines
	at, from := l.YOffset(x, y), l.YOffset(fromX, fromY)
	c, fromC := l.COffset(x, y), l.COffset(fromX, fromY)
	p.changed = p.changed || l.Y[at] != l.Y[from] || l.Cb[c] != l.Cb[fromC] || l.Cr[c] != l.Cr[fromC]
	l.Y[at], l.Cb[c], l.Cr[c] = l.Y[from], l.Cb[fromC], l.Cr[fromC]
}

// value is the number at an index of a row, and set changes it.
func (p *picture) value(row []byte, index int) uint32 {
	at := index * p.depth
	switch p.depth {
	case 8:
		return uint32(row[at/8])
	case 16:
		return uint32(row[at/8])<<8 | uint32(row[at/8+1])
	}
	return uint32(row[at/8]>>(8-p.depth-at%8)) & (1<<p.depth - 1)
}

func (p *picture) set(row []byte, index int, value uint32) {
	at := index * p.depth
	switch p.depth {
	case 8:
		row[at/8] = byte(value)
	case 16:
		row[at/8], row[at/8+1] = byte(value>>8), byte(value)
	default:
		shift := 8 - p.depth - at%8
		row[at/8] = row[at/8]&^byte((1<<p.depth-1)<<shift) | byte(value<<shift)
	}
}

// complete says that a dictionary has nothing else that could show what is in an area, such as other sizes of the image.
func complete(left, of Dict) bool {
	for key := range of {
		if _, known := left[key]; !known && key != "Length" && key != "Filter" && key != "DecodeParms" {
			return false
		}
	}
	return true
}

func (r *run) inverted(d Dict) bool {
	list, _ := get[Array](r, either(d, "Decode", "D"))
	return len(list) >= 2 && r.number(list[0], 0) > r.number(list[1], 1)
}

func (w *walker) blacken(p *picture) {
	// Black pixels reach out of the area, and a viewer blends each with the next one. In a JPEG they change a block.
	reach := 2.0
	if p.quality > 0 {
		reach = 16
	}
	onPage := matrix{1 / float64(p.width), 0, 0, -1 / float64(p.height), 0, 1}.then(w.st.ctm)
	for _, m := range w.onImage(p.width, p.height) {
		shape := m.cut(rect{0, 0, float64(p.width), float64(p.height)}.corners())
		place := onPage.box(bounds(shape).grown(reach))
		w.tookDrawing(place, place)
		// The rounding errors of a border that lies between two pixels shouldn't take one more.
		const exact = 1e-6
		box := bounds(shape)
		for y := max(int(math.Floor(box.y0+exact)), 0); y < min(int(math.Ceil(box.y1-exact)), p.height); y++ {
			part := bounds(mark{{0, 1, -float64(y)}, {0, -1, float64(y + 1)}}.cut(shape))
			from, to := max(int(math.Floor(part.x0+exact)), 0), min(int(math.Ceil(part.x1-exact)), p.width)
			if part.empty() || from >= to {
				continue
			}
			w.spend(1 + (to-from)/8)
			p.fill(y, from, to)
		}
	}
}

func (p *picture) fill(y, from, to int) {
	if p.lines != nil {
		p.changed = true
		for x := from; x < to; x++ {
			p.lines.Y[p.lines.YOffset(x, y)] = 0
			at := p.lines.COffset(x, y)
			p.lines.Cb[at], p.lines.Cr[at] = 128, 128
		}
		return
	}
	row := p.data[y*p.row:][:p.row]
	before := bytes.Clone(row)
	defer func() { p.changed = p.changed || !bytes.Equal(row, before) }()
	for x := from; x < to; x++ {
		for i, value := range p.black {
			p.set(row, x*p.colors+i, value)
		}
	}
}

// colorSpace says how many values a pixel has, and which of them make it black.
func (r *run) colorSpace(value any, depth int) (black []uint32) {
	most := uint32(1)<<depth - 1
	space := r.get(value)
	kind := r.name(space)
	list, _ := space.(Array)
	if len(list) > 0 {
		kind = r.name(list[0])
	}
	numbered := func(count float64) []uint32 {
		switch count {
		case 1:
			return []uint32{0}
		case 3:
			return []uint32{0, 0, 0}
		case 4:
			return []uint32{0, 0, 0, most}
		}
		unsure("an image with an unknown color space")
		return nil
	}
	switch kind {
	case "DeviceGray", "G", "CalGray":
		return numbered(1)
	case "DeviceRGB", "RGB", "CalRGB":
		return numbered(3)
	case "DeviceCMYK", "CMYK":
		return numbered(4)
	case "Lab":
		return []uint32{0, most / 2, most / 2}
	}
	if len(list) > 1 {
		switch kind {
		case "ICCBased":
			return numbered(r.number(r.dict(list[1])["N"], 0))
		case "Separation":
			return []uint32{most}
		case "DeviceN":
			if names, ok := get[Array](r, list[1]); ok && len(names) > 0 && len(names) <= 32 {
				black = make([]uint32, len(names))
				for i := range black {
					black[i] = most
				}
				return black
			}
		case "Indexed", "I":
			if len(list) == 4 {
				return []uint32{r.darkest(list, most)}
			}
		}
	}
	unsure("an image with an unknown color space")
	return nil
}

// darkest finds the color of a palette that is the nearest to black. Which one it is matters little, as long as it is
// the same everywhere.
func (r *run) darkest(space Array, most uint32) uint32 {
	var table []byte
	switch lookup := r.get(space[3]).(type) {
	case String:
		table = lookup
	case *Stream:
		table, _ = r.unpacked(space[3], maxOther)
	}
	black := r.colorSpace(space[1], 8)
	best, index := math.MaxInt, uint32(0)
	for i := 0; i <= int(most) && (i+1)*len(black) <= len(table) && float64(i) <= r.number(space[2], 0); i++ {
		away := 0
		for j, value := range black {
			away += distance(int(table[i*len(black)+j]), byte(value))
		}
		if away < best {
			best, index = away, uint32(i)
		}
	}
	return index
}

// picture unpacks an image.
func (r *run) picture(stream *Stream, isMask bool) *picture {
	d := stream.Dict
	p := &picture{width: r.side(either(d, "Width", "W")), height: r.side(either(d, "Height", "H")), depth: 8}
	stencil := r.get(either(d, "ImageMask", "IM")) == true
	if depth, ok := get[float64](r, either(d, "BitsPerComponent", "BPC")); ok {
		p.depth = int(depth)
	}
	steps := r.steps(d)
	last := Name("")
	if len(steps) > 0 {
		last = steps[len(steps)-1].name
		kind := r.number(steps[len(steps)-1].parms["Predictor"], 1)
		p.predicted = kind > 1
	}
	if stencil || last == "CCITTFaxDecode" {
		p.depth = 1
	}
	if last == "DCTDecode" {
		p.depth = 8
	}
	switch p.depth {
	case 1, 2, 4, 8, 16:
	default:
		unsure("an image with an unusual depth")
	}
	if stencil {
		// What isn't painted has the value 1, or 0 when that is turned around.
		p.black = []uint32{1}
	} else {
		p.black = r.colorSpace(either(d, "ColorSpace", "CS"), p.depth)
	}
	p.colors = len(p.black)
	if r.inverted(d) {
		for i := range p.black {
			p.black[i] = 1<<p.depth - 1 - p.black[i]
		}
	}
	if isMask && p.colors != 1 {
		unsure("an unusual mask")
	}
	p.row = (p.width*p.colors*p.depth + 7) / 8
	size := p.row * p.height
	if r.pixels -= size; size > maxImage || r.pixels < 0 {
		unsure("an image that is too large")
	}
	r.spend(size / 64)
	data, coded := r.decode(d, stream.Data, size+size/8+1<<16)
	if coded == nil {
		// Each row can have one more byte for the filter, but that is gone by now.
		if len(data) < size {
			unsure("an image that is cut off")
		}
		p.data = bytes.Clone(data[:size])
		return p
	}
	switch coded.name {
	case "DCTDecode":
		r.photo(p, data, coded.parms)
	case "CCITTFaxDecode":
		r.fax(p, data, coded.parms)
	default:
		unsure("an image in a format that can't be changed")
	}
	return p
}

func (r *run) side(value any) int {
	side := r.number(value, 0)
	if side < 1 || side > maxSide || side != math.Trunc(side) {
		unsure("an image without a usable size")
	}
	return int(side)
}

func (r *run) fax(p *picture, data []byte, parms Dict) {
	if r.number(parms["K"], 0) >= 0 || p.colors != 1 || int(r.number(parms["Columns"], 1728)) != p.width {
		unsure("an unusual fax image")
	}
	options := &ccitt.Options{Align: r.get(parms["EncodedByteAlign"]) == true, Invert: r.get(parms["BlackIs1"]) == true}
	from := ccitt.NewReader(bytes.NewReader(data), ccitt.MSB, ccitt.Group4, p.width, p.height, options)
	p.data = make([]byte, p.row*p.height)
	if _, err := io.ReadFull(from, p.data); err != nil {
		unsure("a damaged image")
	}
}

func (r *run) photo(p *picture, data []byte, parms Dict) {
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width != p.width || config.Height != p.height {
		unsure("a photo that isn't what the file says")
	}
	if _, set := parms["ColorTransform"]; set {
		unsure("a photo with unusual colors")
	}
	decoded, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		unsure("a damaged photo")
	}
	p.quality = jpegQuality(data)
	put := func(colors int, pixel func(x, y int, to []byte)) {
		if p.colors != colors {
			unsure("a photo that isn't what the file says")
		}
		p.data = make([]byte, p.row*p.height)
		for y := range p.height {
			for x := range p.width {
				pixel(x, y, p.data[y*p.row+x*colors:][:colors])
			}
		}
	}
	switch decoded := decoded.(type) {
	case *image.Gray:
		put(1, func(x, y int, to []byte) { to[0] = decoded.Pix[decoded.PixOffset(x, y)] })
	case *image.YCbCr:
		if p.colors != 3 {
			unsure("a photo that isn't what the file says")
		}
		p.lines = decoded
		if p.black[0] != 0 {
			p.exact()
		}
	case *image.RGBA:
		p.quality = 0
		put(3, func(x, y int, to []byte) { copy(to, decoded.Pix[decoded.PixOffset(x, y):]) })
	case *image.CMYK:
		// Go turns the values around, the file doesn't.
		p.quality = 0
		put(4, func(x, y int, to []byte) {
			for i, value := range decoded.Pix[decoded.PixOffset(x, y):][:4] {
				to[i] = 255 - value
			}
		})
	default:
		unsure("a photo of an unknown kind")
	}
}

// exact makes sure that the values are written as they are, not as a JPEG.
func (p *picture) exact() {
	p.quality = 0
	if p.lines == nil {
		return
	}
	p.data = make([]byte, p.row*p.height)
	for y := range p.height {
		for x := range p.width {
			at, c := p.lines.YOffset(x, y), p.lines.COffset(x, y)
			to := p.data[y*p.row+3*x:]
			to[0], to[1], to[2] = color.YCbCrToRGB(p.lines.Y[at], p.lines.Cb[c], p.lines.Cr[c])
		}
	}
	p.lines = nil
}

// jpegQuality compares the first table of the file with the one that most programs use.
func jpegQuality(data []byte) int {
	const usual, best = 3688, 95 // the sum of that table at quality 50
	at := bytes.Index(data, []byte{0xff, 0xdb})
	if at < 0 || at+5+64 > len(data) || data[at+4] != 0 {
		return best
	}
	sum := 0
	for _, value := range data[at+5:][:64] {
		sum += int(value)
	}
	scale := sum * 100 / usual
	quality := (200 - scale) / 2
	if scale > 100 {
		quality = 5000 / scale
	}
	return min(max(quality, 50), best)
}

func (p *picture) packed(d Dict) *Stream {
	d["Width"], d["Height"] = float64(p.width), float64(p.height)
	if _, stencil := d["ImageMask"].(bool); !stencil {
		d["BitsPerComponent"] = float64(p.depth)
	}
	if p.quality > 0 {
		var from image.Image = p.lines
		if p.lines == nil {
			from = &image.Gray{Pix: p.data, Stride: p.row, Rect: image.Rect(0, 0, p.width, p.height)}
		}
		var b bytes.Buffer
		if err := jpeg.Encode(&b, from, &jpeg.Options{Quality: p.quality}); err != nil {
			unsure("an image that can't be written")
		}
		d["Filter"] = Name("DCTDecode")
		return &Stream{Dict: d, Data: b.Bytes()}
	}
	if !p.predicted || p.depth < 8 {
		return packed(d, p.data)
	}
	d["DecodeParms"] = Dict{
		"Predictor": 15.0, "Colors": float64(p.colors), "BitsPerComponent": float64(p.depth), "Columns": float64(p.width),
	}
	return packed(d, p.asDifferences())
}

func (p *picture) asDifferences() []byte {
	out := make([]byte, 0, len(p.data)+p.height)
	pixel := p.colors * p.depth / 8
	above := make([]byte, p.row)
	for y := range p.height {
		line := p.data[y*p.row:][:p.row]
		out = append(out, 4)
		for i, value := range line {
			var left, corner byte
			if i >= pixel {
				left, corner = line[i-pixel], above[i-pixel]
			}
			out = append(out, value-paeth(left, above[i], corner))
		}
		above = line
	}
	return out
}
