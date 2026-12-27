package redact

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What a clip or the edge of the page hides of something marked goes too, so the result doesn't depend on it.
func TestWhatIsHiddenOfAMarkedThingGoes(t *testing.T) {
	const side = 40
	gray := func(x, y int, visible bool, hidden string) byte {
		if visible {
			return byte(100 + x + 2*y)
		}
		return byte(len(hidden)*x*7 + int(hidden[0])*y)
	}
	pixels := func(shown func(x, y int) bool, hidden string) (raw []byte, photo string) {
		drawn := image.NewYCbCr(image.Rect(0, 0, side, side), image.YCbCrSubsampleRatio444)
		for y := range side {
			for x := range side {
				value := gray(x, y, shown(x, y), hidden)
				raw = append(raw, value)
				c := color.YCbCr{Y: value, Cb: 128, Cr: 128}
				drawn.Y[drawn.YOffset(x, y)], drawn.Cb[drawn.COffset(x, y)], drawn.Cr[drawn.COffset(x, y)] = c.Y, c.Cb, c.Cr
			}
		}
		var b bytes.Buffer
		require.NoError(t, jpeg.Encode(&b, drawn, &jpeg.Options{Quality: 100}))
		return raw, b.String()
	}
	picture := func(resources, content string, shown func(x, y int) bool) func(hidden string) sheet {
		return func(hidden string) sheet {
			raw, _ := pixels(shown, hidden)
			return sheet{bothFonts + "/XObject<</I 10 0 R/F 11 0 R>>" + resources, []string{content}, []string{
				object("/Type/XObject/Subtype/Image/Width 40/Height 40/ColorSpace/DeviceGray/BitsPerComponent 8", string(raw)),
				object("/Type/XObject/Subtype/Form/BBox[100 150 200 200]/Resources<</XObject<</I 10 0 R>>>>", "q 100 0 0 100 100 100 cm /I Do Q"),
			}}
		}
	}
	// The picture is from 100 to 200 in both directions, 2.5 points for a pixel, and the area is in its upper half.
	upper := func(_, y int) bool { return y < 20 }
	const place = " 100 0 0 100 100 100 cm /I Do Q "
	area, frame := Box(120, 160, 140, 180), [4]float64{0, 0, 600, 400}
	for name, test := range map[string]struct {
		page  func(hidden string) sheet
		frame [4]float64
	}{
		"a cropped picture":    {picture("", "q 100 150 100 50 re W n"+place, upper), frame},
		"the edge of the page": {picture("", "q"+place, upper), [4]float64{0, 150, 600, 400}},
		"the frame of a form":  {picture("", "/F Do", upper), frame},
		"a turned picture": {picture("", "q .8 .6 -.6 .8 96 -72 cm 100 150 100 50 re W* n"+place, func(x, y int) bool {
			return y < 20
		}), frame},
		"a triangle": {picture("", "q 100 200 m 200 200 l 100 100 l h W n"+place, func(x, y int) bool { return x+y <= 40 }), frame},
		"two boxes":  {picture("", "q 100 175 100 25 re 100 150 50 25 re W n"+place, func(x, y int) bool { return y < 10 || y < 20 && x < 20 }), frame},
		"a hole": {picture("", "q 100 100 100 100 re 120 110 40 40 re W* n"+place, func(x, y int) bool {
			return x < 9 || x > 23 || y < 21 || y > 35
		}), frame},
		"a photo": {func(hidden string) sheet {
			_, photo := pixels(func(_, y int) bool { return y < 24 }, hidden)
			return sheet{"/XObject<</I 10 0 R>>", []string{"q 100 140 100 60 re W n" + place},
				[]string{object("/Type/XObject/Subtype/Image/Width 40/Height 40/ColorSpace/DeviceRGB/BitsPerComponent 8/Filter/DCTDecode", photo)}}
		}, frame},
		"its transparency": {func(hidden string) sheet {
			raw, _ := pixels(upper, hidden)
			return sheet{"/XObject<</I 10 0 R>>", []string{"q 100 150 100 50 re W n" + place}, []string{
				object("/Type/XObject/Subtype/Image/Width 1/Height 1/ColorSpace/DeviceGray/BitsPerComponent 8/SMask 11 0 R", "\x80"),
				object("/Type/XObject/Subtype/Image/Width 40/Height 40/ColorSpace/DeviceGray/BitsPerComponent 8", string(raw)),
			}}
		}, frame},
		"what its transparency hides": {func(hidden string) sheet {
			raw, _ := pixels(upper, hidden)
			return sheet{"/XObject<</I 10 0 R>>", []string{"q" + place}, []string{
				object("/Type/XObject/Subtype/Image/Width 40/Height 40/ColorSpace/DeviceGray/BitsPerComponent 8/SMask 11 0 R", string(raw)),
				object("/Type/XObject/Subtype/Image/Width 1/Height 40/ColorSpace/DeviceGray/BitsPerComponent 8", strings.Repeat("\xff", 16)+strings.Repeat("\x0c", 24)),
			}}
		}, frame},
		"a picture that is transparent everywhere": {func(hidden string) sheet {
			raw, _ := pixels(func(int, int) bool { return false }, hidden)
			return sheet{"/XObject<</I 10 0 R>>", []string{"q" + place}, []string{
				object("/Type/XObject/Subtype/Image/Width 40/Height 40/ColorSpace/DeviceGray/BitsPerComponent 8/SMask 11 0 R", string(raw)),
				object("/Type/XObject/Subtype/Image/Width 1/Height 1/ColorSpace/DeviceGray/BitsPerComponent 8", "\x00"),
			}}
		}, frame},
		"what a mask hides": {func(hidden string) sheet {
			raw, _ := pixels(upper, hidden)
			return sheet{"/XObject<</I 10 0 R>>", []string{"q" + place}, []string{
				object("/Type/XObject/Subtype/Image/Width 40/Height 40/ColorSpace/DeviceGray/BitsPerComponent 8/Mask 11 0 R", string(raw)),
				object("/Type/XObject/Subtype/Image/Width 8/Height 40/ImageMask true", strings.Repeat("\x00", 16)+strings.Repeat("\xff", 24)),
			}}
		}, frame},
		"text behind a clip": {func(hidden string) sheet {
			return plain("q 100 150 40 40 re W n BT /F2 10 Tf 110 165 Td (Shown" + hidden + ") Tj ET Q")
		}, frame},
		"text behind a clip with corners cut off": {func(hidden string) sheet {
			return plain("q 100 150 m 200 150 l 100 230 l h W n BT /F2 10 Tf 110 165 Td (Shown) Tj 60 40 Td (" + hidden + ") Tj ET Q")
		}, frame},
		"text below a clip": {func(hidden string) sheet {
			return plain("q 100 150 80 40 re W n BT /F2 10 Tf 110 165 Td (Shown) Tj 0 -40 Td (" + hidden + ") Tj ET Q BT /F2 10 Tf 300 165 Td (elsewhere) Tj ET")
		}, frame},
		"text over the edge of the page": {func(hidden string) sheet {
			return plain("BT /F2 10 Tf 110 165 Td (Shown" + hidden + ") Tj ET")
		}, [4]float64{0, 0, 140, 400}},
		"letters over the edge of the page": {func(hidden string) sheet {
			return plain("BT /F2 10 Tf 110 165 Td (Shown) Tj 60 0 Td (" + hidden[:1] + ") Tj 6 0 Td (" + hidden[1:] + ") Tj ET")
		}, [4]float64{0, 0, 160, 400}},
		"a drawing": {func(hidden string) sheet {
			return plain(fmt.Sprintf("q 100 150 80 40 re W n 110 170 m 130 175 l 130 140 l %d %d l %d 80 l S Q", 40+len(hidden), 50+len(hidden), int(hidden[0])))
		}, frame},
		"a drawing in pieces": {func(hidden string) sheet {
			return plain("q 100 150 80 40 re W n 110 170 m 130 175 l S " + strings.Repeat("30 30 m 50 60 l S 20 20 10 5 re f ", len(hidden)) + "Q")
		}, frame},
		"an image of its own that nobody sees": {func(hidden string) sheet {
			raw, _ := pixels(func(int, int) bool { return false }, hidden)
			return sheet{"/XObject<</I 10 0 R>>", []string{"q 100 150 80 40 re W n 110 170 m 130 175 l S q 20 0 0 20 40 40 cm /I Do Q Q"},
				[]string{object("/Type/XObject/Subtype/Image/Width 40/Height 40/ColorSpace/DeviceGray/BitsPerComponent 8", string(raw))}}
		}, frame},
		"an image that nobody sees": {func(hidden string) sheet {
			return plain("q 100 150 80 40 re W n 110 170 m 130 175 l S q 20 0 0 20 40 40 cm BI /W 1 /H 1 /BPC 8 /CS /G ID " + hidden[:1] + " EI Q Q")
		}, frame},
	} {
		t.Run(name, func(t *testing.T) {
			var all []string
			for _, hidden := range []string{"Annemarie", "Quavondrel", "x9"} {
				o := openFile(t, test.page(hidden).file(), 1)
				from := o.pageOf()
				from.Frame = test.frame
				moves, err := MovesOf(t.Context(), from)
				require.NoError(t, err)
				result, err := Strip(t.Context(), from, []Area{area})
				require.NoError(t, err)
				require.True(t, result.Removed)
				require.NoError(t, result.checked(t, from, []Area{area}, moves))
				if s := test.page(hidden); len(s.objects) > 0 {
					assert.Contains(t, result.Replaced, Ref{Number: 10}, "its object has to go")
				}
				all = append(all, everythingOf(t, result))
			}
			assert.Equal(t, all[0], all[1])
			assert.Equal(t, all[0], all[2])
			if name == "text below a clip" {
				assert.Regexp(t, "elsewhere|656c73657768657265", all[0])
			}
		})
	}
}

func (r Result) checked(t *testing.T, from Page, areas []Area, moves Moves) error {
	from.Contents, from.Resources = &Stream{Dict: Dict{}, Data: r.Content}, r.Resources
	return CheckIdle(t.Context(), from, areas, r.Words, moves)
}

// The visible part looks as before, also at its edge.
func TestACroppedPictureLooksTheSame(t *testing.T) {
	shareEngine(t)
	var pixels []byte
	for i := range 40 * 40 {
		pixels = append(pixels, byte(60+i/40*3+i%40))
	}
	for name, crop := range map[string]string{
		"a box":     "101 151 98 48 re W n",
		"a circle":  "100 150 m 100 178 122 200 150 200 c 178 200 200 178 200 150 c 200 122 178 100 150 100 c 122 100 100 122 100 150 c W n",
		"two parts": "100 180 30 20 re 150 100 30 60 re W n",
	} {
		t.Run(name, func(t *testing.T) {
			s := sheet{"/XObject<</I 10 0 R>>", []string{"q " + crop + " 100 0 0 100 100 100 cm /I Do Q"},
				[]string{object("/Type/XObject/Subtype/Image/Width 40/Height 40/ColorSpace/DeviceGray/BitsPerComponent 8", string(pixels))}}
			_, result := check(t, s.file(), "", Box(115, 185, 125, 195))
			assert.True(t, result.Removed)
		})
	}
}
