package appearance

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/typeset"
)

var (
	white  = [3]int{255, 255, 255}
	black  = [3]int{0, 0, 0}
	upside = page{doc.Geometry{Crop: [4]float64{0, 0, 595, 842}}}
)

func pages() map[string]page {
	crop := [4]float64{60, -80, 600, 540}
	return map[string]page{
		"upright":                upside,
		"cropped and turned":     {doc.Geometry{Crop: crop, Rotation: 1}},
		"cropped, on its head":   {doc.Geometry{Crop: crop, Rotation: 2}},
		"cropped, turned thrice": {doc.Geometry{Crop: crop, Rotation: 3}},
	}
}

func (p page) markup(kind doc.Kind, color string, rects ...[4]float64) doc.Annot {
	a := doc.Annot{Kind: kind, Color: color, Rotation: p.Rotation}
	for _, r := range rects {
		x, y, right, bottom := r[0], r[1], r[0]+r[2], r[1]+r[3]
		a.Quads = append(a.Quads, p.QuadToUser([8]float64{x, y, right, y, x, bottom, right, bottom}))
	}
	return a
}

func (p page) box(kind doc.Kind, color string, rect [4]float64) doc.Annot {
	return doc.Annot{Kind: kind, Color: color, Rotation: p.Rotation, Rect: p.RectToUser(rect)}
}

func (p page) ink(color string, width float64, points ...float64) doc.Annot {
	for i := 0; i < len(points); i += 2 {
		points[i], points[i+1] = p.ToUser(points[i], points[i+1])
	}
	return doc.Annot{Kind: doc.Ink, Color: color, Width: width, Strokes: [][]float64{points}}
}

func (p page) text(text, color string, size float64, rect [4]float64) doc.Annot {
	a := p.box(doc.TextBox, color, rect)
	a.Text, a.FontSize = text, size
	return a
}

func everywhere(t *testing.T, p page, annots []doc.Annot, check func(t *testing.T, picture image.Image)) {
	t.Helper()
	layer, err := Layer(p.Crop, annots)
	require.NoError(t, err)
	forms := make([]Form, len(annots))
	for i, a := range annots {
		forms[i], err = Build(a)
		require.NoError(t, err)
	}
	t.Run("layer", func(t *testing.T) { check(t, inPDFium(t, p, p.file(), layer)) })
	t.Run("file", func(t *testing.T) { check(t, inPDFium(t, p, p.file(forms...), nil)) })
	t.Run("file in Poppler", func(t *testing.T) { check(t, inPoppler(t, p.file(forms...))) })
}

// foot is the height of the lower bar of an L, which depends on the installed fonts.
func foot(t *testing.T) float64 {
	t.Helper()
	layout, err := typeset.Layout("L", 60, 100)
	require.NoError(t, err)
	return 100 - layout.Bounds[1] - 2
}

func TestEveryKindHasItsColorInItsPlaceOnAnyPage(t *testing.T) {
	yellow, green, red, blue := [3]int{255, 230, 146}, [3]int{0x7b, 0xd8, 0x8f}, [3]int{0xe5, 0x48, 0x4d}, [3]int{0x4c, 0x8d, 0xff}
	type probe struct {
		x, y float64
		want [3]int
	}
	for name, p := range pages() {
		// The bar lies elsewhere on a turned page.
		ux, uy := p.ToUser(200, 110)
		if p.Rotation%2 == 1 {
			uy = 345
		} else {
			ux = 255
		}
		barX, barY := p.ToPage(ux, uy)
		for _, kind := range []struct {
			annot  doc.Annot
			probes []probe
		}{
			{
				p.markup(doc.Highlight, "#ffd54a", [4]float64{40, 100, 460, 20}),
				[]probe{{180, 101, yellow}, {180, 118, yellow}, {180, 97, white}, {180, 123, white}, {barX, barY, black}},
			},
			{
				p.markup(doc.Underline, "#7bd88f", [4]float64{40, 100, 180, 20}),
				[]probe{{100, 119, green}, {100, 114, white}, {100, 101, white}, {100, 121, white}},
			},
			{
				p.markup(doc.Strikeout, "#e5484d", [4]float64{40, 100, 180, 20}),
				[]probe{{100, 111, red}, {100, 102, white}, {100, 118, white}},
			},
			{
				p.box(doc.Note, "#4c8dff", [4]float64{100, 100, 20, 20}),
				[]probe{{102.5, 110, blue}, {110, 102.5, blue}, {102, 118, blue}, {119.5, 119.5, white}, {122, 110, white}},
			},
			{
				p.ink("#4c8dff", 6, 40, 150, 100, 150, 160, 150, 160, 210),
				[]probe{{70, 150, blue}, {130, 152, blue}, {38, 150, blue}, {160, 212, blue}, {130, 180, white}, {35, 150, white}},
			},
			{
				p.text("L", "#e5484d", 60, [4]float64{100, 100, 100, 82}),
				[]probe{{110, 130, red}, {125, foot(t), red}, {130, 130, white}, {185, 164, white}},
			},
		} {
			t.Run(fmt.Sprintf("%s, %s", kind.annot.Kind, name), func(t *testing.T) {
				everywhere(t, p, []doc.Annot{kind.annot}, func(t *testing.T, picture image.Image) {
					for _, probe := range kind.probes {
						assert.InDeltaSlice(t, probe.want[:], pick(picture, probe.x, probe.y), 6, "at %v, %v", probe.x, probe.y)
					}
				})
			})
		}
	}
}

func pick(picture image.Image, x, y float64) []int {
	c := at(picture, x, y)
	return c[:]
}

func TestMarkupLiesRightWhateverTheOrderOfTheCorners(t *testing.T) {
	t.Run("overlapping lines of a highlight are one area", func(t *testing.T) {
		a := upside.markup(doc.Highlight, "#ffd54a", [4]float64{40, 100, 100, 20}, [4]float64{40, 115, 100, 20}, [4]float64{40, 130, 100, 20})
		// Other apps list the corners in other orders: counterclockwise from the lower left, or bottom first.
		q := a.Quads[1]
		a.Quads[1] = [8]float64{q[4], q[5], q[6], q[7], q[2], q[3], q[0], q[1]}
		q = a.Quads[2]
		a.Quads[2] = [8]float64{q[4], q[5], q[6], q[7], q[0], q[1], q[2], q[3]}
		everywhere(t, upside, []doc.Annot{a}, func(t *testing.T, picture image.Image) {
			for _, y := range []float64{110, 117, 125, 132, 145} {
				assert.InDeltaSlice(t, []int{255, 230, 146}, pick(picture, 90, y), 3, "at %v", y)
			}
		})
	})
	for name, p := range pages() {
		for order, corners := range map[string][4]int{
			"bottom first":       {2, 3, 0, 1},
			"counterclockwise":   {2, 3, 1, 0},
			"clockwise from top": {0, 1, 3, 2},
		} {
			t.Run(name+", "+order, func(t *testing.T) {
				reorder := func(a doc.Annot) doc.Annot {
					q := a.Quads[0]
					for i, from := range corners {
						a.Quads[0][2*i], a.Quads[0][2*i+1] = q[2*from], q[2*from+1]
					}
					return a
				}
				everywhere(t, p, []doc.Annot{
					reorder(p.markup(doc.Underline, "#7bd88f", [4]float64{40, 100, 60, 40})),
					reorder(p.markup(doc.Strikeout, "#e5484d", [4]float64{120, 100, 60, 40})),
				}, func(t *testing.T, picture image.Image) {
					assert.InDeltaSlice(t, []int{0x7b, 0xd8, 0x8f}, pick(picture, 70, 138.5), 6)
					assert.InDeltaSlice(t, white[:], pick(picture, 70, 101.5), 6)
					assert.InDeltaSlice(t, []int{0xe5, 0x48, 0x4d}, pick(picture, 150, 122.5), 6)
					assert.InDeltaSlice(t, white[:], pick(picture, 150, 117.5), 6)
				})
			})
		}
	}
}

func TestATextBoxShowsAnyScriptWithoutAFont(t *testing.T) {
	const size, width = 20.0, 300.0
	text := "Grüße für 5 €\n\n中文字符测试\nمرحبا بالعالم"
	layout, err := typeset.Layout(text, size, width)
	if missing := (*typeset.MissingError)(nil); errors.As(err, &missing) {
		pdftest.Missing(t, "a font for "+string(missing.Char))
	}
	require.NoError(t, err)
	a := upside.text(text, "#000000", size, [4]float64{270, 100, width, layout.Height})
	form, err := Build(a)
	require.NoError(t, err)
	assert.NotRegexp(t, regexp.MustCompile(`\b(Tf|Tj|TJ|BT)\b`), string(form.Content))
	everywhere(t, upside, []doc.Annot{a}, func(t *testing.T, picture image.Image) {
		lines, top := strings.Split(text, "\n"), 0.0
		for i, line := range lines {
			// Down to where the text up to this line ends.
			through, err := typeset.Layout(strings.Join(lines[:i+1], "\n"), size, width)
			require.NoError(t, err)
			if line == "" {
				assert.Zero(t, inked(picture, 270, 100+top+2, width, through.Height-top-4), "line %d", i+1)
			} else {
				assert.Greater(t, inked(picture, 270, 100+top, width, through.Height-top), 200, "line %d", i+1)
			}
			top = through.Height
		}
		assert.Zero(t, inked(picture, 270, 102+layout.Height, width, 40))
	})
}

func TestWhatReachesOutOfATextBoxIsNotCutOff(t *testing.T) {
	for name, p := range pages() {
		t.Run("too much text, "+name, func(t *testing.T) {
			a := p.text("H\nH\nH", "#e5484d", 40, [4]float64{100, 100, 60, 20})
			everywhere(t, p, []doc.Annot{a}, func(t *testing.T, picture image.Image) {
				assert.Greater(t, inked(picture, 100, 220, 60, 50), 200)
			})
		})
		t.Run("a letter left of the box, "+name, func(t *testing.T) {
			// A j at the start of a line sticks out of the box, so there has to be ink to its left.
			a := p.text("j", "#000000", 100, [4]float64{100, 50, 100, 136})
			outline, err := typeset.Layout("j", 100, 100)
			require.NoError(t, err)
			left := outline.Bounds[0]
			if left > -2 {
				t.Skip("the j of this font doesn't stick out")
			}
			everywhere(t, p, []doc.Annot{a}, func(t *testing.T, picture image.Image) {
				assert.Positive(t, inked(picture, 100+left, 50, -left-0.5, 136))
			})
		})
	}
}

func TestBackgroundAndBorderLieAroundTheText(t *testing.T) {
	for name, p := range pages() {
		plain := p.text("L", "#e5484d", 60, [4]float64{100, 100, 80, 82})
		plain.Padding = doc.TextBoxPadding
		for _, fill := range []string{"", "#4c8dff"} {
			for _, border := range []float64{0, 2} {
				a := plain
				a.Fill, a.Border = fill, border
				t.Run(fmt.Sprintf("%s, fill %q, border %v", name, fill, border), func(t *testing.T) {
					back, line := white[:], []int{0xe5, 0x48, 0x4d}
					if fill != "" {
						back = []int{0x4c, 0x8d, 0xff}
					}
					if border == 0 {
						line = back
					}
					everywhere(t, p, []doc.Annot{a}, func(t *testing.T, picture image.Image) {
						assert.InDeltaSlice(t, []int{0xe5, 0x48, 0x4d}, pick(picture, 110, 130), 6)
						assert.InDeltaSlice(t, []int{0xe5, 0x48, 0x4d}, pick(picture, 125, foot(t)), 6)
						for _, at := range [][2]float64{{98.5, 98.5}, {150, 98.5}, {181.5, 183.5}, {140, 130}} {
							assert.InDeltaSlice(t, back, pick(picture, at[0], at[1]), 6, "background at %v", at)
						}
						for _, at := range [][2]float64{{96.5, 140}, {140, 96.5}, {183.5, 140}, {140, 185.5}} {
							assert.InDeltaSlice(t, line, pick(picture, at[0], at[1]), 6, "edge at %v", at)
						}
						for _, at := range [][2]float64{{94.5, 140}, {140, 94.5}, {185.5, 140}, {140, 187.5}} {
							assert.InDeltaSlice(t, white[:], pick(picture, at[0], at[1]), 6, "outside at %v", at)
						}
					})
				})
			}
		}
	}
}

// The frame is 88 wide and 90 high, from 96, 96 on.
func TestRoundCornersOfBackgroundAndBorder(t *testing.T) {
	back, line, paper := []int{0x4c, 0x8d, 0xff}, []int{0, 0xaa, 0}, white[:]
	for name, p := range pages() {
		box := p.text("L", "#e5484d", 60, [4]float64{100, 100, 80, 82})
		box.Padding = doc.TextBoxPadding
		for _, test := range []struct {
			look           string
			border, radius float64
			reach          float64 // along the diagonal from the corner of the frame
		}{
			{"filled and lined", 2, 12, 12 * (1 - math.Sqrt2/2)},
			{"filled", 0, 12, 12 * (1 - math.Sqrt2/2)},
			{"as round as it gets", 2, 1000, 44 * (1 - math.Sqrt2/2)},
		} {
			a := box
			a.Fill, a.Border, a.BorderColor, a.Radius = "#4c8dff", test.border, "#00aa00", test.radius
			t.Run(name+", "+test.look, func(t *testing.T) {
				edge := line
				if test.border == 0 {
					edge = back
				}
				everywhere(t, p, []doc.Annot{a}, func(t *testing.T, picture image.Image) {
					for _, corner := range [][4]float64{{96, 96, 1, 1}, {184, 96, -1, 1}, {96, 186, 1, -1}, {184, 186, -1, -1}} {
						along := func(d float64) []int {
							return pick(picture, corner[0]+d*corner[2], corner[1]+d*corner[3])
						}
						assert.InDeltaSlice(t, paper, along(test.reach-1.5), 6, "outside at %v", corner)
						assert.InDeltaSlice(t, back, along(test.reach+1.5), 6, "background at %v", corner)
						if test.border > 0 {
							assert.InDeltaSlice(t, line, along(test.reach), 40, "line at %v", corner)
						}
					}
					for _, at := range [][2]float64{{96.5, 141}, {140, 96.5}, {183.5, 141}, {140, 185.5}} {
						assert.InDeltaSlice(t, edge, pick(picture, at[0], at[1]), 6, "edge at %v", at)
					}
					assert.InDeltaSlice(t, []int{0xe5, 0x48, 0x4d}, pick(picture, 110, 130), 6, "text")
				})
			})
		}
	}
}

func TestEmojiAreColorPicturesWithTransparentSurroundings(t *testing.T) {
	text := "\U0001f600\U0001f600"
	layout, err := typeset.Layout(text, 60, 200)
	if err != nil || len(layout.Pictures) != 2 {
		pdftest.Missing(t, "a color emoji font")
	}
	a := upside.text(text, "#000000", 60, [4]float64{100, 100, 200, layout.Height})
	form, err := Build(a)
	require.NoError(t, err)
	assert.Len(t, form.Pictures, 1)
	layer, err := Layer(upside.Crop, []doc.Annot{a, a})
	require.NoError(t, err)
	assert.Equal(t, 1, bytes.Count(layer, []byte("/SMask")))
	background := upside.markup(doc.Highlight, "#0000ff", [4]float64{90, 90, 140, 100})
	everywhere(t, upside, []doc.Annot{background, a}, func(t *testing.T, picture image.Image) {
		for _, e := range layout.Pictures {
			forehead := pick(picture, 100+e.X+e.W/2, 100-e.Y-e.H*0.8)
			assert.Greater(t, forehead[0], 200)
			assert.Less(t, forehead[2], 120)
			assert.InDeltaSlice(t, []int{102, 102, 255}, pick(picture, 100+e.X+e.W*0.04, 100-e.Y-e.H*0.96), 4)
		}
	})
}

func TestAPictureThatCannotBeReadIsLeftOut(t *testing.T) {
	var good bytes.Buffer
	picture := image.NewPaletted(image.Rect(0, 0, 2, 1), color.Palette{color.NRGBA{200, 100, 50, 128}, color.NRGBA{1, 2, 3, 255}})
	picture.Pix[1] = 1
	require.NoError(t, png.Encode(&good, picture))
	c := &content{}
	used := c.place(pictures{}, []typeset.Picture{
		{PNG: []byte("broken"), X: 1, W: 5, H: 5},
		{PNG: good.Bytes(), X: 2, Y: -7.5, W: 5, H: 5},
		{PNG: good.Bytes(), X: 8, W: 5, H: 5},
	})
	assert.Equal(t, "q 5 0 0 5 2 -7.5 cm /P0 Do Q\nq 5 0 0 5 8 0 cm /P0 Do Q\n", string(c.code))
	assert.Equal(t, []*Picture{{Width: 2, Height: 1, RGB: []byte{200, 100, 50, 1, 2, 3}, Alpha: []byte{128, 255}}}, used)
}

func TestTheSameAnnotationsGiveTheSameBytes(t *testing.T) {
	annots := manyAnnots(20)
	first, err := Layer(upside.Crop, annots)
	require.NoError(t, err)
	second, err := Layer(upside.Crop, annots)
	require.NoError(t, err)
	assert.Equal(t, first, second)
}

func TestOddAnnotationsAreStillDrawn(t *testing.T) {
	t.Run("a single click with the pen leaves a dot", func(t *testing.T) {
		everywhere(t, upside, []doc.Annot{upside.ink("#e5484d", 8, 100, 100)}, func(t *testing.T, picture image.Image) {
			assert.InDeltaSlice(t, []int{0xe5, 0x48, 0x4d}, pick(picture, 100, 100), 3)
			assert.InDeltaSlice(t, []int{0xe5, 0x48, 0x4d}, pick(picture, 102, 100), 3)
		})
	})
	rect := upside.RectToUser([4]float64{100, 100, 60, 20})
	for name, a := range map[string]doc.Annot{
		"highlight without quads":   {Kind: doc.Highlight, Color: "#ff0000", Rect: rect},
		"ink without width":         {Kind: doc.Ink, Strokes: [][]float64{{100, 730, 160, 730}, {}, {5}}},
		"text box without a size":   {Kind: doc.TextBox, Rect: rect, Text: "MMMM"},
		"note with an empty rect":   {Kind: doc.Note, Color: "#ff0000", Rect: [4]float64{100, 742, 100, 742}},
		"note smaller than a point": {Kind: doc.Note, Color: "#ff0000", Rect: [4]float64{100, 741.5, 100.5, 742}},
		"text box without a width":  {Kind: doc.TextBox, FontSize: 12, Rect: [4]float64{100, 722, 100, 742}, Text: "MM"},
		"text box of absurd width":  {Kind: doc.TextBox, FontSize: 12, Rect: [4]float64{100, 722, 9e6, 742}, Text: "MMMM"},
	} {
		t.Run(name, func(t *testing.T) {
			everywhere(t, upside, []doc.Annot{a}, func(t *testing.T, picture image.Image) {
				assert.Positive(t, inked(picture, 100, 100, 60, 21))
			})
		})
	}
	for _, size := range []float64{math.Inf(1), 1e30, 20_000, 1e-9, -5, math.NaN()} {
		a := upside.text("MMMM", "#000000", size, [4]float64{100, 100, 60, 20})
		form, err := Build(a)
		require.NoError(t, err, "%v", size)
		for _, n := range form.BBox {
			assert.False(t, math.IsNaN(n) || math.Abs(n) > 1e7, "size %v gives a box of %v", size, form.BBox)
		}
	}
}

func TestWhatCannotBeWrittenIsRefusedAndTheRestWrittenPlainly(t *testing.T) {
	_, err := Build(upside.text("a\U0010fffd", "#000000", 12, [4]float64{100, 100, 100, 20}))
	var coded interface{ Code() string }
	require.ErrorAs(t, err, &coded)
	assert.Equal(t, "UNENCODABLE", coded.Code())
	assert.Equal(t, '\U0010fffd', err.(*UnencodableError).Char, "a character no font has")

	for _, n := range []float64{math.NaN(), math.Inf(1), 1e30} {
		_, err := Build(doc.Annot{Kind: doc.Ink, Width: 1, Strokes: [][]float64{{0, n}}})
		assert.Error(t, err)
		_, err = Layer([4]float64{0, 0, n, 5}, nil)
		assert.Error(t, err)
	}
	form, err := Build(doc.Annot{Kind: doc.Ink, Width: 1e-9, Strokes: [][]float64{{1e-7, 2_500_000, 3, 4}}})
	require.NoError(t, err)
	assert.NotRegexp(t, regexp.MustCompile(`\d[eE][+-]?\d`), string(form.Content))
	assert.Contains(t, string(form.Content), "2500000")
}

func manyAnnots(count int) []doc.Annot {
	annots := make([]doc.Annot, count)
	for i := range annots {
		y := 20 + float64(i%40)*20
		switch i % 5 {
		case 0:
			annots[i] = upside.markup(doc.Highlight, "#ffd54a", [4]float64{40, y, 300, 14}, [4]float64{40, y + 16, 200, 14})
		case 1:
			annots[i] = upside.markup(doc.Underline, "#7bd88f", [4]float64{40, y, 300, 14})
		case 2:
			annots[i] = upside.box(doc.Note, "#ffd54a", [4]float64{400, y, 20, 20})
		case 3:
			points := make([]float64, 0, 400)
			for k := range 200 {
				points = append(points, 40+float64(k), y+float64(k*k%17))
			}
			annots[i] = upside.ink("#4c8dff", 2, points...)
		case 4:
			annots[i] = upside.text(fmt.Sprintf("Remark %d on this paragraph", i), "#e5484d", 12, [4]float64{40, y, 200, 17})
		}
	}
	return annots
}

func BenchmarkLayer(b *testing.B) {
	full := make([]doc.Annot, 200)
	for i := range full {
		text := fmt.Sprintf("Remark %d. ", i) + strings.Repeat("The quick brown fox jumps over the lazy dog. ", 11)
		full[i] = upside.text(text, "#000000", 11, [4]float64{40, float64(i), 300, 160})
	}
	for name, annots := range map[string][]doc.Annot{"mixed": manyAnnots(200), "full text boxes": full} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				if _, err := Layer(upside.Crop, annots); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
