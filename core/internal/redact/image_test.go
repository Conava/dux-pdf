package redact

import (
	"bytes"
	"encoding/ascii85"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func jpegOf(m image.Image) string {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 90}); err != nil {
		panic(err)
	}
	return b.String()
}

// samples has a different value everywhere, and none that is black.
func samples(count int) string {
	out := make([]byte, count)
	for i := range out {
		out[i] = byte(40 + (i*7+i/32*13)%200)
	}
	return string(out)
}

const (
	imageDict = "/Type/XObject/Subtype/Image/Width 32/Height 32"
	fax       = "3c20297e71c111f2fd53a408124102a74b0415ada820ad6361c6e2106214bf38e088f97ea9d20409208153a5820ad6d41056b1b0e3710831" +
		"0a5f9c70447cbf54e902049040a9d2c1056b6a082b58d871b8841885001001"
)

func photoRGB(width, height int) image.Image {
	m := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			m.Set(x, y, color.RGBA{uint8(80 + 124*x/width), uint8(80 + 124*y/height), uint8(200 - 96*x/width), 255})
		}
	}
	return m
}

func photoGray() image.Image {
	m := image.NewGray(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			m.Set(x, y, color.Gray{uint8(80 + 2*x + 3*y)})
		}
	}
	return m
}

func up(data string, row int) string {
	out := []byte{}
	for y := 0; y*row < len(data); y++ {
		out = append(out, 2)
		for i := range row {
			var above byte
			if y > 0 {
				above = data[(y-1)*row+i]
			}
			out = append(out, data[y*row+i]-above)
		}
	}
	return string(out)
}

// unpackedImage reads an image with the code that is tested, which is safe since the pictures of the same page are
// compared as well.
func unpackedImage(t testing.TB, o *opened, value any) *picture {
	t.Helper()
	r := &run{ctx: t.Context(), object: o.object, work: maxWork, pixels: maxPixels, streams: map[Ref][]byte{}}
	stream, ok := get[*Stream](r, value)
	require.True(t, ok)
	p := r.picture(stream, false)
	p.exact()
	return p
}

func (p *picture) pixel(x, y int) string {
	out := ""
	for i := range p.colors {
		at := (x*p.colors + i) * p.depth
		value := int(p.data[y*p.row+at/8]) >> max(8-p.depth-at%8, 0) & (1<<min(p.depth, 8) - 1)
		if p.depth == 16 {
			value = value<<8 | int(p.data[y*p.row+at/8+1])
		}
		out += fmt.Sprint(value, " ")
	}
	return out
}

func firstImage(t testing.TB, o *opened) any {
	t.Helper()
	list, err := o.DereferenceDict(o.page["Resources"])
	require.NoError(t, err)
	images, err := o.DereferenceDict(list["XObject"])
	require.NoError(t, err)
	for _, value := range images {
		return fromFile(value)
	}
	require.Fail(t, "no image")
	return nil
}

func TestPixelsInTheAreasGoFromEveryKindOfImage(t *testing.T) {
	pdftest.TooSlowWithRace(t)
	shareEngine(t)
	cmyk, err := os.ReadFile("testdata/cmyk.jpg")
	require.NoError(t, err)
	group4, err := hex.DecodeString(fax)
	require.NoError(t, err)
	palette := "/ColorSpace[/Indexed/DeviceRGB 15<ffffff ff0000 00ff00 0000ff ffff00 ff00ff 00ffff 808080 101010 c0c0c0 800000 008000 000080 808000 800080 008080>]"
	for name, test := range map[string]struct {
		dict, data string
		black      string
		lossy      bool
	}{
		"gray":          {"/ColorSpace/DeviceGray/BitsPerComponent 8", samples(1024), "0 ", false},
		"colors":        {"/ColorSpace/DeviceRGB/BitsPerComponent 8/Filter/FlateDecode", string(pdftest.Deflate([]byte(samples(3072)))), "0 0 0 ", false},
		"for print":     {"/ColorSpace/DeviceCMYK/BitsPerComponent 8", samples(4096), "0 0 0 255 ", false},
		"turned around": {"/ColorSpace/DeviceGray/BitsPerComponent 8/Decode[1 0]", samples(1024), "255 ", false},
		"differences": {"/ColorSpace/DeviceRGB/BitsPerComponent 8/Filter/FlateDecode/DecodeParms<</Predictor 12/Colors 3/Columns 32>>",
			string(pdftest.Deflate([]byte(up(samples(3072), 96)))), "0 0 0 ", false},
		"fine steps":      {"/ColorSpace/DeviceGray/BitsPerComponent 16", samples(2048), "0 ", false},
		"palette":         {palette + "/BitsPerComponent 4", samples(512), "8 ", false},
		"two colors":      {"/ColorSpace/DeviceGray/BitsPerComponent 1", samples(128), "0 ", false},
		"own ink":         {"/ColorSpace[/Separation/Gold/DeviceGray<</FunctionType 2/N 1/Domain[0 1]/C0[1]/C1[0]>>]/BitsPerComponent 8", samples(1024), "255 ", false},
		"stencil":         {"/ImageMask true", samples(128), "1 ", false},
		"photo":           {"/ColorSpace/DeviceRGB/BitsPerComponent 8/Filter/DCTDecode", jpegOf(photoRGB(32, 32)), "0 0 0 ", true},
		"gray photo":      {"/ColorSpace/DeviceGray/BitsPerComponent 8/Filter/DCTDecode", jpegOf(photoGray()), "0 ", true},
		"photo for print": {"/ColorSpace/DeviceCMYK/BitsPerComponent 8/Decode[1 0 1 0 1 0 1 0]/Filter/DCTDecode", string(cmyk), "255 255 255 0 ", false},
		"fax": {"/Width 24/Height 16/ColorSpace/DeviceGray/BitsPerComponent 1/Filter/CCITTFaxDecode/DecodeParms<</K -1/Columns 24/Rows 16>>",
			string(group4), "0 ", false},
	} {
		for place, at := range map[string]matrix{
			"upright": {320, 0, 0, 320, 100, 40}, "turned": {0, 200, -300, 0, 400, 100},
			"mirrored": {-320, 0, 0, -200, 420, 300}, "slanted": {250, 100, -80, 220, 150, 50},
		} {
			t.Run(name+" "+place, func(t *testing.T) {
				dict := imageDict
				if name == "fax" {
					dict = "/Type/XObject/Subtype/Image"
				}
				s := sheet{"/XObject<</X 10 0 R>>", []string{fmt.Sprintf("q .2 .3 .4 rg %g %g %g %g %g %g cm /X Do Q", at[0], at[1], at[2], at[3], at[4], at[5])},
					[]string{object(dict+test.dict, test.data)}}
				area := Box(203, 121, 284, 187)
				// The middle of the picture of a page is compared, where no pixel of the image reaches out of the area.
				original := openFile(t, s.file(), 1)
				before := unpackedImage(t, original, firstImage(t, original))
				except := [4]float64{185, 100, 305, 205}
				out, result := redacted(t, s.file(), area)
				assert.True(t, result.Removed)
				assert.LessOrEqual(t, largestDifference(drawn(t, s.file(), 1), drawn(t, out, 1), 1, 1, except), map[bool]int{false: 3, true: 30}[test.lossy])

				changed := openFile(t, out, 1)
				after := unpackedImage(t, changed, firstImage(t, changed))
				require.Equal(t, before.width, after.width)
				m, _ := newMark(area)
				m = m.in(matrix{1 / float64(before.width), 0, 0, -1 / float64(before.height), 0, 1}.then(at))
				black, same := 0, 0
				for y := range before.height {
					for x := range before.width {
						inside, near := false, false
						for i := range 25 {
							p := point{float64(x) + float64(i%5)/4, float64(y) + float64(i/5)/4}
							inside = inside || m.shrunk(0.05).has(p)
							near = near || m.shrunk(-0.05).has(p)
						}
						switch {
						case inside:
							black++
							if test.lossy {
								continue
							}
							require.Equal(t, test.black, after.pixel(x, y), "%d %d", x, y)
						case !near && !test.lossy:
							same++
							require.Equal(t, before.pixel(x, y), after.pixel(x, y), "%d %d", x, y)
						}
					}
				}
				assert.NotZero(t, black)
				if test.lossy {
					for color := range colors(drawn(t, out, 1), 1, [4]float64{215, 133, 272, 175}) {
						assert.Less(t, max(color[0], color[1], color[2]), byte(30))
					}
				} else {
					assert.NotZero(t, same)
				}
			})
		}
	}
}

// A pixel that was transparent has to stay hidden, and the shape of what was visible has to go too.
func TestMasksAreChangedWithTheirImage(t *testing.T) {
	shareEngine(t)
	letters := bytes.Repeat([]byte{0xff, 0, 0, 0xff}, 64)
	for name, test := range map[string]struct {
		dict, image, mask string
	}{
		"soft":                   {"/SMask 11 0 R", "/ColorSpace/DeviceGray/BitsPerComponent 8", "/Type/XObject/Subtype/Image/Width 16/Height 16/ColorSpace/DeviceGray/BitsPerComponent 8"},
		"soft and turned around": {"/SMask 11 0 R", "/ColorSpace/DeviceGray/BitsPerComponent 8", "/Type/XObject/Subtype/Image/Width 16/Height 16/ColorSpace/DeviceGray/BitsPerComponent 8/Decode[1 0]"},
		"stencil":                {"/Mask 11 0 R", "/ColorSpace/DeviceGray/BitsPerComponent 8", "/Type/XObject/Subtype/Image/Width 128/Height 16/ImageMask true"},
		"stencil turned around":  {"/Mask 11 0 R", "/ColorSpace/DeviceGray/BitsPerComponent 8", "/Type/XObject/Subtype/Image/Width 128/Height 16/ImageMask true/Decode[1 0]"},
	} {
		t.Run(name, func(t *testing.T) {
			s := sheet{"/XObject<</X 10 0 R>>", []string{"320 0 0 320 100 40 cm /X Do"}, []string{
				object(imageDict+test.image+test.dict, samples(1024)), object(test.mask, string(letters)),
			}}
			area := [4]float64{200, 120, 280, 200}
			out, _ := check(t, s.file(), "", Box(area[0], area[1], area[2], area[3]))
			assert.Greater(t, len(colors(drawn(t, s.file(), 1), 1, area)), 1, "the test needs something in the area")
			assert.Equal(t, map[[3]byte]bool{{255, 255, 255}: true}, colors(drawn(t, out, 1), 1, area), "nothing is painted there")
		})
	}
}

func TestATransparentColorStaysTransparent(t *testing.T) {
	shareEngine(t)
	s := sheet{"/XObject<</X 10 0 R>>", []string{".5 g 0 0 600 400 re f 320 0 0 320 100 40 cm /X Do"}, []string{
		object(imageDict+"/ColorSpace/DeviceRGB/BitsPerComponent 8/Mask[60 120 60 120 0 255]", samples(3072)),
	}}
	check(t, s.file(), "", Box(200, 120, 280, 200))

	s.objects[0] = object(imageDict+"/ColorSpace/DeviceRGB/BitsPerComponent 8/Mask[60 120 60 120 0 255]/Filter/DCTDecode", jpegOf(photoRGB(32, 32)))
	_, result := redacted(t, s.file(), Box(200, 120, 280, 200))
	assert.Equal(t, Name("FlateDecode"), result.New[0].Dict["Filter"], "a JPEG would change the other colors a little")
}

func TestImagesInsideOfTheContent(t *testing.T) {
	shareEngine(t)
	var a85 bytes.Buffer
	z := ascii85.NewEncoder(&a85)
	_, _ = z.Write(pdftest.Deflate([]byte(samples(1024))))
	_ = z.Close()
	for name, image := range map[string]string{
		"plain":               "/W 32 /H 32 /BPC 8 /CS /G ID " + samples(1005) + " EI Q (x) Tj BT EI ",
		"packed":              "/W 32 /H 32 /BPC 8 /CS /G /F /Fl ID " + string(pdftest.Deflate([]byte(samples(1024)))),
		"packed as text":      "/W 32 /H 32 /BPC 8 /CS /G /F [/A85 /Fl] ID " + a85.String() + "~>",
		"hexadecimal":         "/W 32 /H 32 /BPC 8 /CS /G /F /AHx ID " + hex.EncodeToString([]byte(samples(1024))) + ">",
		"with repeats":        "/W 32 /H 32 /BPC 8 /CS /G /F /RL ID " + string(bytes.Repeat([]byte{150, 90, 1, 70, 200}, 10)) + "\x81\x50\x81\x60\x81\x70\x81\x90\x81\xa0\x80",
		"photo":               "/W 32 /H 32 /BPC 8 /CS /RGB /F /DCT ID " + jpegOf(photoRGB(32, 32)),
		"palette":             "/W 32 /H 32 /BPC 4 /CS [/I /RGB 15 <ffffff ff0000 00ff00 0000ff ffff00 ff00ff 00ffff 808080 101010 c0c0c0 800000 008000 000080 808000 800080 008080>] ID " + samples(512),
		"color space of page": "/W 32 /H 32 /BPC 8 /CS /Own ID " + samples(1024),
		"stencil":             "/W 32 /H 32 /IM true /D [1 0] ID " + samples(128),
	} {
		t.Run(name, func(t *testing.T) {
			s := sheet{bothFonts + "/ColorSpace<</Own[/CalGray<</WhitePoint[1 1 1]>>]>>", []string{
				"q .2 .3 .4 rg 320 0 0 320 100 40 cm BI " + image + "\nEI Q " + helloS}, nil}
			area := [4]float64{200, 120, 280, 190}
			assert.Greater(t, len(colors(drawn(t, s.file(), 1), 1, area)), 1)
			out, _ := checkUpTo(t, 30, s.file(), "HelloSmiththere", Box(area[0], area[1], area[2], area[3]))
			for color := range colors(drawn(t, out, 1), 1, area) {
				assert.True(t, max(color[0], color[1], color[2]) < 30 || name == "stencil" && color[0] == 255, "%v", color)
			}
			check(t, s.file(), "HelloSmiththere", Box(1, 1, 50, 50))
		})
	}
}

// The usual result of a scanner: a picture of the page, and what it says as invisible text above.
func TestAScannedPageLosesThePixelsAndTheText(t *testing.T) {
	shareEngine(t)
	s := sheet{"/XObject<</X 10 0 R>>/Font<</F 11 0 R>>", []string{
		"q 600 0 0 400 0 0 cm /X Do Q", "BT 3 Tr /F 10 Tf 1 0 0 1 100 200 Tm 120 Tz <00480065006c006c006f0020> Tj <0053006d0069007400680020> Tj <00740068006500720065> Tj ET",
	}, []string{
		object("/Type/XObject/Subtype/Image/Width 300/Height 200"+"/ColorSpace/DeviceRGB/BitsPerComponent 8/Filter/DCTDecode", jpegOf(photoRGB(300, 200))),
		"<</Type/Font/Subtype/Type0/BaseFont/GlyphLessFont/Encoding/Identity-H/DescendantFonts[<</Type/Font/Subtype/CIDFontType2/BaseFont/GlyphLessFont/CIDToGIDMap/Identity" +
			"/CIDSystemInfo<</Registry(Adobe)/Ordering(Identity)/Supplement 0>>/DW 500>>]/ToUnicode 12 0 R>>",
		object("", "begincmap 1 begincodespacerange <0000> <FFFF> endcodespacerange 1 beginbfrange <0000> <00FF> <0000> endbfrange endcmap"),
	}}
	out, _ := checkUpTo(t, 40, s.file(), "Hellothere", Box(136, 195, 165, 210))
	assert.False(t, hides(t, out, "Smith"))
	assert.Greater(t, darkest(drawn(t, out, 1), 1, [4]float64{136, 195, 165, 210}), 230)
}

// Whoever looks for what was removed compares streams, and one that has nothing in the areas isn't new.
func TestAnImageWithNothingInTheAreaStaysTheSameObject(t *testing.T) {
	shareEngine(t)
	const mask = "/Type/XObject/Subtype/Image/Width 2/Height 1/ColorSpace/DeviceGray/BitsPerComponent 8"
	s := sheet{"/XObject<</X 10 0 R>>", []string{"320 0 0 160 100 40 cm /X Do"}, []string{
		object(imageDict+"/ColorSpace/DeviceGray/BitsPerComponent 8/SMask 11 0 R", samples(1024)), object(mask, "\x00\xff"),
	}}
	hidden, shown := Box(110, 50, 200, 150), Box(300, 50, 380, 150)
	_, result := check(t, s.file(), "", hidden)
	assert.Equal(t, []Ref{{10, 0}}, result.Replaced)
	assert.Len(t, result.New, 1)
	_, result = check(t, s.file(), "", shown)
	assert.Equal(t, []Ref{{10, 0}, {11, 0}}, result.Replaced)

	black := object(imageDict+"/ColorSpace/DeviceGray/BitsPerComponent 8", string(make([]byte, 1024)))
	_, result = check(t, sheet{s.resources, s.contents, []string{black}}.file(), "", shown)
	assert.Empty(t, result.New)
	other := object(imageDict+"/ColorSpace/DeviceGray/BitsPerComponent 8/Alternates[<</Image 11 0 R>>]", string(make([]byte, 1024)))
	_, result = check(t, sheet{s.resources, s.contents, []string{other, s.objects[0]}}.file(), "", shown)
	assert.Len(t, result.New, 1)
	assert.Equal(t, []Ref{{10, 0}}, result.Replaced)
}
