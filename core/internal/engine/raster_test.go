package engine

import (
	"bytes"
	"compress/zlib"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

type rgb [3]byte

// pixels unpacks a picture that is no JPEG.
func (p Picture) pixels(t *testing.T) func(x, y int) rgb {
	t.Helper()
	require.False(t, p.JPEG)
	z, err := zlib.NewReader(bytes.NewReader(p.Data))
	require.NoError(t, err)
	data, err := io.ReadAll(z)
	require.NoError(t, err)
	if p.Gray {
		require.Len(t, data, p.Width*p.Height)
		return func(x, y int) rgb { c := data[y*p.Width+x]; return rgb{c, c, c} }
	}
	require.Len(t, data, 3*p.Width*p.Height)
	return func(x, y int) rgb { return rgb(data[3*(y*p.Width+x):]) }
}

func (p Picture) colors(t *testing.T) map[rgb]int {
	t.Helper()
	at, found := p.pixels(t), map[rgb]int{}
	for y := range p.Height {
		for x := range p.Width {
			found[at(x, y)]++
		}
	}
	return found
}

func (p Picture) said() string {
	var b strings.Builder
	for _, g := range p.Text {
		b.WriteRune(g.Rune)
	}
	return b.String()
}

func smallPictures(t *testing.T, pixels int) {
	before := MaxPicture
	t.Cleanup(func() { MaxPicture = before })
	MaxPicture = pixels
}

func TestAreasAreBlackAtTheirPlaceOnTurnedAndCroppedPages(t *testing.T) {
	smallPictures(t, 1_500_000)
	e, src := startEngine(t), openFixture(t, pdftest.Mixed())
	red, green, blue, yellow := rgb{255, 0, 0}, rgb{0, 153, 0}, rgb{0, 0, 255}, rgb{230, 179, 0}
	const side = 30 // of the squares in the corners
	for _, page := range []int{3, 4, 5, 6, 7, 8} {
		var box PageBox
		require.NoError(t, e.With(t.Context(), src, Interactive, func(d Doc) (err error) {
			box, err = d.Box(page)
			return err
		}))
		left, bottom, right, top := box.Crop[0], box.Crop[1], box.Crop[2], box.Crop[3]
		for color, area := range map[rgb][4]float64{
			red:    {left, bottom, left + side, bottom + side},
			yellow: {right - side, top - side, right, top},
		} {
			picture, err := Raster(t.Context(), e, src, page, [][4]float64{area})
			require.NoError(t, err)
			assert.Equal(t, box.Crop, picture.Crop)
			assert.InDelta(t, (right-left)/(top-bottom), float64(picture.Width)/float64(picture.Height), 0.01, "it isn't turned")
			found := picture.colors(t)
			for _, other := range []rgb{red, green, blue, yellow} {
				if other == color {
					assert.Zero(t, found[other], "page %d", page+1)
				} else {
					assert.Greater(t, found[other], 40*40, "page %d, color %v", page+1, other)
				}
			}
		}
	}
}

func TestEveryPixelThatAnAreaTouchesIsBlack(t *testing.T) {
	file := pdfFile("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[10 20 60 70]/Contents 4 0 R/Resources<<>>>>", pdfStream("", "1 0 0 rg 0 0 100 100 re f"))
	area := [4]float64{20.1, 30.3, 40.05, 50.2}
	picture, err := Raster(t.Context(), startEngine(t), openFixture(t, file), 0, [][4]float64{{area[2], area[3], area[0], area[1]}})
	require.NoError(t, err)
	at, size := picture.pixels(t), 50/float64(picture.Width)
	for y := range picture.Height {
		for x := range picture.Width {
			left, top := 10+float64(x)*size, 70-float64(y)*size
			want := rgb{255, 0, 0}
			if left < area[2] && left+size > area[0] && top > area[1] && top-size < area[3] {
				want = rgb{}
			}
			require.Equal(t, want, at(x, y), "%d, %d", x, y)
		}
	}
}

func TestAPictureHasNoAnnotationsAndNothingFromOutsideOfThePage(t *testing.T) {
	smallPictures(t, 1_500_000)
	e := startEngine(t)
	away := [][4]float64{{0, 0, 1, 1}}
	picture, err := Raster(t.Context(), e, openFixture(t, pdftest.Annotations()), 0, away)
	require.NoError(t, err)
	assert.True(t, picture.Gray, "the page is black and white, only its annotations have colors")
	assert.Equal(t, "Reviewed pageThis line is highlighted by another program.", picture.said())

	file := pdfFile("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 400]/CropBox[100 100 300 300]/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>>>>>",
		pdfStream("", "BT /F1 12 Tf 120 200 Td (inside) Tj 0 150 Td (outside) Tj ET"), "<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>")
	picture, err = Raster(t.Context(), e, openFixture(t, file), 0, away)
	require.NoError(t, err)
	assert.Equal(t, "inside", picture.said())
}

func TestTheSizeOfAPictureIsLimited(t *testing.T) {
	e, src := startEngine(t), openFixture(t, pdftest.Annotations())
	area := [][4]float64{{60, 690, 300, 720}}
	_, err := Raster(t.Context(), e, openFixture(t, pdftest.HugePage()), 0, area)
	assert.Equal(t, CodeTooLarge, CodeOf(err), "%v", err)
	smallPictures(t, 2_000_000)
	picture, err := Raster(t.Context(), e, src, 0, area)
	require.NoError(t, err)
	assert.InDelta(t, MaxPicture, picture.Width*picture.Height, 5000)
	assert.Equal(t, "Reviewed page", picture.said())

	smallPictures(t, 800_000)
	_, err = Raster(t.Context(), e, src, 0, area)
	assert.Equal(t, CodeTooLarge, CodeOf(err), "%v", err)
}

func TestAnAreaWithoutAPlaceIsRefused(t *testing.T) {
	e, src := startEngine(t), openFixture(t, pdftest.Annotations())
	for _, areas := range [][][4]float64{nil, {{0, 0, math.NaN(), 5}}, {{0, 0, 5, 5}, {math.Inf(-1), 0, 5, 5}}} {
		_, err := Raster(t.Context(), e, src, 0, areas)
		assert.Error(t, err)
		assert.Error(t, CheckRedaction(t.Context(), e, src, 0, src, 0, areas))
	}
}

func TestAPageThatShowsMoreOrLessThanItShouldIsFound(t *testing.T) {
	smallPictures(t, 1_500_000)
	e := startEngine(t)
	src := openFixture(t, pdftest.Annotations())
	covered := func(content string) *Source {
		return openFixture(t, pdfFile("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
			"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Contents 4 0 R/Resources<</Font<</F1 5 0 R/F2 6 0 R>>>>>>", pdfStream("", content),
			"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>", "<</Type/Font/Subtype/Type1/BaseFont/Helvetica-Bold>>"))
	}
	const heading = "BT /F2 20 Tf 60 760 Td (Reviewed page) Tj ET "
	area := [][4]float64{{50, 690, 320, 715}}
	for name, test := range map[string]struct {
		content, want string
	}{
		"right":              {heading + "50 690 270 25 re f", ""},
		"text below black":   {heading + "BT /F1 12 Tf 60 700 Td (This) Tj ET 50 690 270 25 re f", "a character is left"},
		"invisible text":     {heading + "50 690 270 25 re f BT 3 Tr /F1 12 Tf 60 700 Td (This) Tj ET", "a character is left"},
		"not black":          {heading + "0.3 g 50 690 270 25 re f", "isn't black"},
		"black elsewhere":    {heading + "50 670 270 25 re f", "isn't black"},
		"the rest is gone":   {"50 690 270 25 re f", "looks different"},
		"something is added": {heading + "50 690 270 25 re f 0 0 1 rg 100 100 40 40 re f", "looks different"},
	} {
		err := CheckRedaction(t.Context(), e, src, 0, covered(test.content), 0, area)
		if test.want == "" {
			assert.NoError(t, err, name)
		} else {
			assert.ErrorContains(t, err, test.want, name)
		}
	}
	assert.ErrorContains(t, CheckRedaction(t.Context(), e, src, 0, openFixture(t, pdftest.Mixed()), 1, area), "size")
}
