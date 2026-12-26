package typeset

import (
	"encoding/binary"
	"maps"
	"runtime"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// zigzag is a TrueType glyph of the given number of points, going between low and high.
func zigzag(points int, low, high int16) []byte {
	glyph := be(int16(1), int16(0), low, int16(1000), high, uint16(points-1), uint16(0))
	for range points {
		glyph = append(glyph, 1)
	}
	for i := range points {
		x := int16(1)
		if i == 0 {
			x = 0
		}
		glyph = append(glyph, be(x)...)
	}
	up := high - low
	glyph = append(glyph, be(low)...)
	for i := 1; i < points; i++ {
		if i%2 == 1 {
			glyph = append(glyph, be(up)...)
		} else {
			glyph = append(glyph, be(-up)...)
		}
	}
	return glyph
}

// parts is a composite glyph that has the same glyph several times.
func parts(glyph uint16, times int) []byte {
	out := be(int16(-1), [4]int16{})
	for i := range times {
		flags := uint16(0x23) // two words, an offset, more to come
		if i == times-1 {
			flags = 3
		}
		out = append(out, be(flags, glyph, int16(0), int16(0))...)
	}
	return out
}

// fan appends composite glyphs, each made of eight of the one before, and returns the id of the last one.
func fan(glyphs [][]byte, levels int) ([][]byte, uint16) {
	glyphs = append(glyphs, nil)
	for range levels {
		glyphs = append(glyphs, parts(uint16(len(glyphs)), 8))
	}
	return glyphs, uint16(len(glyphs))
}

// hostile is the color font with other glyphs. chars maps a character to a glyph.
func hostile(t testing.TB, glyphs [][]byte, chars map[rune]uint16) map[string][]byte {
	font := colorFont(t)
	var glyf, loca []byte
	for _, g := range append([][]byte{nil}, glyphs...) {
		loca = append(loca, be(uint32(len(glyf)))...)
		glyf = append(glyf, g...)
		if len(glyf)%2 == 1 {
			glyf = append(glyf, 0)
		}
	}
	count := len(glyphs) + 1
	font["glyf"], font["loca"] = glyf, append(loca, be(uint32(len(glyf)))...)
	font["head"], font["maxp"], font["hhea"] = slices.Clone(font["head"]), slices.Clone(font["maxp"]), slices.Clone(font["hhea"])
	binary.BigEndian.PutUint16(font["head"][50:], 1)
	binary.BigEndian.PutUint16(font["maxp"][4:], uint16(count))
	binary.BigEndian.PutUint16(font["hhea"][34:], 1)
	font["hmtx"] = append(be(uint16(1000), int16(0)), make([]byte, 2*(count-1))...)
	font["post"] = append(be(uint32(0x30000)), make([]byte, 28)...)
	var groups []byte
	for _, r := range slices.Sorted(func(yield func(rune) bool) {
		for r := range chars {
			if !yield(r) {
				return
			}
		}
	}) {
		groups = append(groups, be(uint32(r), uint32(r), uint32(chars[r]))...)
	}
	font["cmap"] = be(uint16(0), uint16(1), uint16(3), uint16(10), uint32(12),
		uint16(12), uint16(0), uint32(16+len(groups)), uint32(0), uint32(len(chars)), groups)
	delete(font, "COLR")
	return font
}

// layersOf is a COLR table of version 0 that gives the base glyph the same layer many times.
func layersOf(base, layer uint16, times int) []byte {
	records := be(layer, uint16(0))
	return be(uint16(0), uint16(1), uint32(14), uint32(20), uint16(times), base, uint16(0), uint16(times),
		slices.Repeat(records, times))
}

// paintedBoxes is a COLR table of version 1: each base glyph, in order, paints the layers in one color inside the box.
func paintedBoxes(bases []uint16, layers []uint16, box [4]int16) []byte {
	const header, record, glyphPaint = 34, 6, 11 // the last is a PaintGlyph and its PaintSolid
	listSize := 4 + record*len(bases)
	var records []byte
	for _, base := range bases {
		records = append(records, be(base, uint32(listSize))...)
	}
	baseList := be(uint32(len(bases)), records, byte(1), byte(len(layers)), uint32(0)) // PaintColrLayers
	layerList := be(uint32(len(layers)))
	var paints []byte
	for i, glyph := range layers {
		layerList = append(layerList, be(uint32(4+4*len(layers)+glyphPaint*i))...)
		paints = append(paints, be(byte(10), []byte{0, 0, 6}, glyph, byte(2), uint16(0), uint16(1<<14))...)
	}
	layerList = append(layerList, paints...)
	clips := be(byte(1), uint32(len(bases)))
	boxAt := 5 + 7*len(bases)
	for _, base := range bases {
		clips = append(clips, be(base, base, []byte{0, byte(boxAt >> 8), byte(boxAt)})...)
	}
	clips = append(clips, be(byte(1), box)...)
	return be(uint16(1), uint16(0), uint32(0), uint32(0), uint16(0), uint32(header), uint32(header+len(baseList)),
		uint32(header+len(baseList)+len(layerList)), uint32(0), uint32(0), baseList, layerList, clips)
}

func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

var square1000 = [4]int16{0, 0, 1000, 1000}

func TestLayersDoNotGoOnAfterTheLimit(t *testing.T) {
	font := hostile(t, [][]byte{zigzag(3, 0, 10), zigzag(30_000, -100, 900)}, map[rune]uint16{'😀': 1})
	font["COLR"] = layersOf(1, 2, 3000)
	ts := typesetterWith(t, font)
	var r Result
	bytes := allocated(func() {
		var err error
		r, err = ts.layout("😀", 100, 1000)
		require.NoError(t, err)
	})
	assert.Empty(t, r.Pictures)
	assert.Less(t, ts.work, 2*maxPaintWork)
	assert.Less(t, bytes, uint64(500<<20))
}

func TestAGlyphThatMultipliesItsPartsLeavesTheFontOut(t *testing.T) {
	glyphs, last := fan([][]byte{zigzag(3, 0, 10)}, 7)
	for name, chars := range map[string]map[rune]uint16{"painted": {'😀': 1}, "in text": {'中': last}} {
		t.Run(name, func(t *testing.T) {
			font := hostile(t, glyphs, chars)
			if name == "painted" {
				font["COLR"] = paintedBoxes([]uint16{1}, []uint16{last}, square1000)
			}
			ts := typesetterWith(t, font)
			var err error
			bytes := allocated(func() {
				_, err = ts.layout(string(slices.Collect(maps.Keys(chars))), 100, 1000)
			})
			var missing *MissingError
			assert.ErrorAs(t, err, &missing)
			assert.Less(t, bytes, uint64(100<<20))
		})
	}
}

func TestAnOutlineIsDecodedOnceForAPicture(t *testing.T) {
	// Just small enough to be used, and ends in nothing.
	glyphs, last := fan([][]byte{zigzag(3, 0, 10)}, 4)
	font := hostile(t, glyphs, map[rune]uint16{'😀': 1})
	font["COLR"] = paintedBoxes([]uint16{1}, slices.Repeat([]uint16{last}, 255), square1000)
	ts := typesetterWith(t, font)
	bytes := allocated(func() {
		_, err := ts.layout("😀", 100, 1000)
		require.NoError(t, err)
	})
	assert.Less(t, bytes, uint64(40<<20))
	assert.GreaterOrEqual(t, ts.work, pointWork*4096, "decoding counts, even when nothing comes out")
}

func TestTheTextOfOneBoxMayTakeOnlySoMuchDecoding(t *testing.T) {
	glyphs, last := fan([][]byte{zigzag(3, 0, 10)}, 4)
	chars := map[rune]uint16{}
	text := make([]rune, 600)
	for i := range text {
		glyphs = append(glyphs, parts(last, 2))
		text[i] = rune(0x4e00 + i)
		chars[text[i]] = uint16(len(glyphs))
	}
	ts := typesetterWith(t, hostile(t, glyphs, chars))
	_, err := ts.layout(string(text), 10, 1000)
	assert.ErrorIs(t, err, ErrTooLong)
	_, err = ts.layout(string(text[:20]), 10, 1000)
	assert.NoError(t, err)
}

func TestLookingForAFontCountsWhatItDecodes(t *testing.T) {
	glyphs, last := fan([][]byte{zigzag(3, 0, 10)}, 4)
	chars := map[rune]uint16{}
	text := make([]rune, 1500)
	for i := range text {
		glyphs = append(glyphs, parts(last, 2))
		text[i] = rune(0x4e00 + i)
		chars[text[i]] = uint16(len(glyphs))
	}
	font := hostile(t, glyphs, chars)
	font["COLR"] = paintedBoxes([]uint16{1}, []uint16{last}, square1000)
	ts := typesetterWith(t, font)
	bytes := allocated(func() {
		_, err := ts.layout(string(text), 10, 1000)
		assert.ErrorIs(t, err, ErrTooLong)
	})
	assert.Less(t, bytes, uint64(1800<<20))
}

func TestThePictureItselfCounts(t *testing.T) {
	var glyphs [][]byte
	var bases []uint16
	chars := map[rune]uint16{}
	text := make([]rune, 40)
	for i := range text {
		glyphs = append(glyphs, zigzag(3, 0, 10))
		bases = append(bases, uint16(i+1))
		text[i] = rune(0x1f600 + i)
		chars[text[i]] = uint16(i + 1)
	}
	font := hostile(t, glyphs, chars)
	font["COLR"] = paintedBoxes(bases, nil, [4]int16{0, -20000, 30000, 20000})
	ts := typesetterWith(t, font)
	r, err := ts.layout(string(text), 10, 10_000)
	require.NoError(t, err)
	require.Len(t, r.Pictures, len(text))
	assert.Greater(t, ts.work, 40*4*380*500)
}

func TestEdgesFarOutsideThePictureCount(t *testing.T) {
	font := hostile(t, [][]byte{zigzag(3, 0, 10), zigzag(3000, -16000, 16000)}, map[rune]uint16{'😀': 1})
	font["COLR"] = paintedBoxes([]uint16{1}, []uint16{2}, square1000)
	ts := typesetterWith(t, font)
	_, err := ts.layout("😀", 100, 1000)
	require.NoError(t, err)
	assert.Greater(t, ts.work, 3000*2000, "each edge is followed down to the picture")
}
