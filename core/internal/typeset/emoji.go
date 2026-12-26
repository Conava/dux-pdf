package typeset

import (
	"bytes"
	"errors"
	"image/png"
	"math"
	"unicode"

	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
)

// Fonts can bring any picture, and all of them go into the file.
const (
	maxPictures      = 1000
	maxPicturePixels = 32 << 20
	maxPictureSide   = 512
	maxPictureBytes  = 256 << 10
)

var ErrTooManyPictures = errors.New("too many emoji for a text box")

// The property Emoji_Presentation of Unicode 17: the characters that are emoji without a selector. The block at the end
// is for emoji only, so it includes future ones.
var emojiPresentation = &unicode.RangeTable{
	R16: []unicode.Range16{
		{0x231a, 0x231b, 1}, {0x23e9, 0x23ec, 1}, {0x23f0, 0x23f0, 1}, {0x23f3, 0x23f3, 1},
		{0x25fd, 0x25fe, 1}, {0x2614, 0x2615, 1}, {0x2648, 0x2653, 1}, {0x267f, 0x267f, 1},
		{0x2693, 0x2693, 1}, {0x26a1, 0x26a1, 1}, {0x26aa, 0x26ab, 1}, {0x26bd, 0x26be, 1},
		{0x26c4, 0x26c5, 1}, {0x26ce, 0x26ce, 1}, {0x26d4, 0x26d4, 1}, {0x26ea, 0x26ea, 1},
		{0x26f2, 0x26f3, 1}, {0x26f5, 0x26f5, 1}, {0x26fa, 0x26fa, 1}, {0x26fd, 0x26fd, 1},
		{0x2705, 0x2705, 1}, {0x270a, 0x270b, 1}, {0x2728, 0x2728, 1}, {0x274c, 0x274c, 1},
		{0x274e, 0x274e, 1}, {0x2753, 0x2755, 1}, {0x2757, 0x2757, 1}, {0x2795, 0x2797, 1},
		{0x27b0, 0x27b0, 1}, {0x27bf, 0x27bf, 1}, {0x2b1b, 0x2b1c, 1}, {0x2b50, 0x2b50, 1},
		{0x2b55, 0x2b55, 1},
	},
	R32: []unicode.Range32{
		{0x1f004, 0x1f004, 1}, {0x1f0cf, 0x1f0cf, 1}, {0x1f18e, 0x1f18e, 1}, {0x1f191, 0x1f19a, 1},
		{0x1f1e6, 0x1f1ff, 1}, {0x1f201, 0x1f201, 1}, {0x1f21a, 0x1f21a, 1}, {0x1f22f, 0x1f22f, 1},
		{0x1f232, 0x1f236, 1}, {0x1f238, 0x1f23a, 1}, {0x1f250, 0x1f251, 1}, {0x1f300, 0x1f320, 1},
		{0x1f32d, 0x1f335, 1}, {0x1f337, 0x1f37c, 1}, {0x1f37e, 0x1f393, 1}, {0x1f3a0, 0x1f3ca, 1},
		{0x1f3cf, 0x1f3d3, 1}, {0x1f3e0, 0x1f3f0, 1}, {0x1f3f4, 0x1f3f4, 1}, {0x1f3f8, 0x1f43e, 1},
		{0x1f440, 0x1f440, 1}, {0x1f442, 0x1f4fc, 1}, {0x1f4ff, 0x1f53d, 1}, {0x1f54b, 0x1f54e, 1},
		{0x1f550, 0x1f567, 1}, {0x1f57a, 0x1f57a, 1}, {0x1f595, 0x1f596, 1}, {0x1f5a4, 0x1f5a4, 1},
		{0x1f5fb, 0x1f64f, 1}, {0x1f680, 0x1f6c5, 1}, {0x1f6cc, 0x1f6cc, 1}, {0x1f6d0, 0x1f6d2, 1},
		{0x1f6d5, 0x1f6d8, 1}, {0x1f6dc, 0x1f6df, 1}, {0x1f6eb, 0x1f6ec, 1}, {0x1f6f4, 0x1f6fc, 1},
		{0x1f7e0, 0x1f7eb, 1}, {0x1f7f0, 0x1f7f0, 1}, {0x1f90c, 0x1f93a, 1}, {0x1f93c, 0x1f945, 1},
		{0x1f947, 0x1f9ff, 1}, {0x1fa70, 0x1faff, 1},
	},
}

// A character that can be both is text unless the emoji selector follows, and an emoji is text when the text selector
// follows.
func isEmoji(text []rune) bool {
	const textSelector, emojiSelector = 0xfe0e, 0xfe0f
	for i, r := range text {
		switch {
		case r == emojiSelector && i > 0:
			return true
		case unicode.Is(emojiPresentation, r) && (i+1 == len(text) || text[i+1] != textSelector):
			return true
		}
	}
	return false
}

// Only one font is used, so that all emoji look alike.
func (t *typesetter) emojiFont(text []rune) *family {
	for _, f := range t.fonts.rank("emoji") {
		// A color table can turn out to be unusable when the font is loaded.
		if t.face(f) == nil || !f.pictures && f.face.COLR == nil {
			continue
		}
		if ppem := uint16(min(math.Ceil(t.pixels*pictureScale(f.face)), math.MaxUint16)); !hasPpem(f.face, ppem) {
			f.face.SetPpem(ppem, ppem)
		}
		found := false
		input := shaping.Input{Text: text, RunEnd: len(text), Face: f.face, Size: fixed.I(shapeSize), Script: language.Common}
		for _, g := range t.shaper.ShapeNoExtents(input).Glyphs {
			if _, _, pixels := t.picture(f, g.GlyphID); pixels > 0 {
				found = true
			} else if g.Advance != 0 { // selectors and joiners take no room
				return nil
			}
		}
		if found {
			return f
		}
		return nil
	}
	return nil
}

func hasPpem(face *font.Face, ppem uint16) bool {
	x, _ := face.Ppem()
	return x == ppem
}

// Emoji pictures are higher than the font size by design, and Qt shrinks them the same way.
func pictureScale(face *font.Face) float64 {
	var largest font.BitmapSize
	for _, s := range face.BitmapSizes() {
		if s.YPpem > largest.YPpem {
			largest = s
		}
	}
	if largest.Height == 0 {
		return 1
	}
	return min(1, float64(largest.YPpem)/float64(largest.Height))
}

// Painted emoji are kept up to this size, so that the same one is the same slice in every box.
const maxPaintedBytes = 32 << 20

type paintedGlyph struct {
	face *font.Face
	id   font.GID
}

type painting struct {
	data    []byte // nil for a glyph without a picture
	extents font.GlyphExtents
}

// picture is the emoji's PNG with its place in font units, and its number of pixels, 0 when there is none. A picture
// from the font comes before painting one.
func (t *typesetter) picture(f *family, id font.GID) ([]byte, font.GlyphExtents, int) {
	face := t.face(f)
	bitmap, ok := face.GlyphDataBitmap(id)
	if ok && bitmap.Format == font.PNG && len(bitmap.Data) > 0 && len(bitmap.Data) <= maxPictureBytes {
		if pixels := t.pixelsOf(bitmap.Data); pixels > 0 {
			extents, _ := face.GlyphExtents(id)
			return bitmap.Data, extents, pixels
		}
	}
	key := paintedGlyph{face, id}
	p, known := t.painted[key]
	if !known {
		if t.work > maxLayoutWork {
			return nil, font.GlyphExtents{}, 0
		}
		data, extents, work, ok := colorPicture(face, id, f.costs)
		t.work += work
		if ok {
			p = painting{data, extents}
		}
		t.painted[key] = p
		t.paintedBytes += len(p.data)
	}
	if p.data == nil {
		return nil, font.GlyphExtents{}, 0
	}
	return p.data, p.extents, t.pixelsOf(p.data)
}

func (t *typesetter) pixelsOf(data []byte) int {
	key := &data[0]
	pixels, known := t.usable[key]
	if !known {
		config, err := png.DecodeConfig(bytes.NewReader(data))
		if err == nil && config.Width <= maxPictureSide && config.Height <= maxPictureSide {
			if _, err = png.Decode(bytes.NewReader(data)); err == nil {
				pixels = config.Width * config.Height
			}
		}
		t.usable[key] = pixels
	}
	return pixels
}

func (t *typesetter) placePictures(lines []line, size float64) (pictures []Picture, err error) {
	seen := map[*byte]bool{}
	total := 0
	for _, l := range lines {
		for _, g := range l.pictures {
			data, box, pixels := t.picture(g.font, g.id)
			if pixels == 0 {
				continue
			}
			if !seen[&data[0]] {
				seen[&data[0]] = true
				total += pixels
			}
			if len(pictures) == maxPictures || total > maxPicturePixels {
				return nil, ErrTooManyPictures
			}
			scale := em * pictureScale(g.font.face) / float64(g.font.face.Upem())
			left, top := g.x+float64(box.XBearing)*scale, g.y-l.baseline+float64(box.YBearing)*scale
			w, h := float64(box.Width)*scale, -float64(box.Height)*scale
			pictures = append(pictures, Picture{PNG: data, X: left * size / em, Y: (top - h) * size / em, W: w * size / em, H: h * size / em})
		}
	}
	return pictures, nil
}
