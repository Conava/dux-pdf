package appearance

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/typeset"
)

// field is a filled field at this place of the page as it is displayed: x, y, width, height.
func (p page) field(kind doc.FieldType, rect [4]float64, values ...string) *doc.Field {
	return &doc.Field{
		Type: kind, Values: values,
		Look: doc.FieldLook{Rect: p.RectToUser(rect), Turns: p.Rotation, Size: 12, Color: "#000000"},
	}
}

func buildField(t *testing.T, f *doc.Field) Form {
	t.Helper()
	form, err := fieldForm(f, pictures{})
	require.NoError(t, err)
	return form
}

// inViewers draws a field as the file has it.
func inViewers(t *testing.T, p page, f *doc.Field, check func(t *testing.T, seen drawn)) {
	t.Helper()
	form := buildField(t, f)
	assert.Equal(t, f.Look.Rect, form.BBox)
	t.Run("PDFium", func(t *testing.T) { check(t, drawn{inPDFium(t, p, p.file(form), nil), blank(t, p, false)}) })
	t.Run("Poppler", func(t *testing.T) { check(t, drawn{inPoppler(t, p.file(form)), blank(t, p, true)}) })
}

type viewed struct {
	page
	poppler bool
}

var blanks = map[viewed]image.Image{}

func blank(t *testing.T, p page, poppler bool) image.Image {
	t.Helper()
	key := viewed{p, poppler}
	if blanks[key] == nil && poppler {
		blanks[key] = inPoppler(t, p.file())
	} else if blanks[key] == nil {
		blanks[key] = inPDFium(t, p, p.file(), nil)
	}
	return blanks[key]
}

// drawn is a page with a field, and without it.
type drawn struct {
	image.Image
	blank image.Image
}

// ink is the box around everything dark in this part of the page: left, top, right, bottom.
func (d drawn) ink(x, y, w, h float64) [4]float64 {
	b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for row := y; row < y+h; row += 1. / pixelsPerPoint {
		for column := x; column < x+w; column += 1. / pixelsPerPoint {
			if c := at(d, column, row); c[0]+c[1]+c[2] < 3*128 {
				b = [4]float64{min(b[0], column), min(b[1], row), max(b[2], column+0.5), max(b[3], row+0.5)}
			}
		}
	}
	return b
}

func (d drawn) nothingOutside(t *testing.T, x, y, w, h float64) {
	t.Helper()
	pixels := func(picture image.Image) *image.RGBA {
		if same, ok := picture.(*image.RGBA); ok {
			return same
		}
		copied := image.NewRGBA(picture.Bounds())
		draw.Draw(copied, copied.Rect, picture, picture.Bounds().Min, draw.Src)
		return copied
	}
	with, without := pixels(d.Image), pixels(d.blank)
	// The pixels that the edge goes through may have a part of it.
	left, right := 4*int((x-1)*pixelsPerPoint), 4*int((x+w+1)*pixelsPerPoint)
	for row := range with.Rect.Dy() {
		got, want := with.Pix[row*with.Stride:(row+1)*with.Stride], without.Pix[row*with.Stride:(row+1)*with.Stride]
		if at := (float64(row) + 0.5) / pixelsPerPoint; at > y-1 && at < y+h+1 {
			assert.True(t, bytes.Equal(got[:left], want[:left]) && bytes.Equal(got[right:], want[right:]), "something is drawn beside the field in row %v", at)
			continue
		}
		require.True(t, bytes.Equal(got, want), "something is drawn above or below the field")
	}
}

func TestALineStandsWhereTheFieldSays(t *testing.T) {
	line, err := typeset.LayoutAligned("HH", 12, 1000, typeset.Left)
	require.NoError(t, err)
	for name, p := range pages() {
		for align, left := range map[doc.Align]float64{doc.AlignLeft: 63, doc.AlignCenter: 60 + (120-line.Width)/2, doc.AlignRight: 177 - line.Width} {
			if p.Rotation != 0 && align != doc.AlignRight {
				continue
			}
			t.Run(fmt.Sprintf("%s, align %d", name, align), func(t *testing.T) {
				f := p.field(doc.TextField, [4]float64{60, 200, 120, 40}, "HH")
				f.Look.Align, f.Look.Border, f.Look.BorderColor = align, 1, "#ff0000"
				inViewers(t, p, f, func(t *testing.T, seen drawn) {
					ink := seen.ink(62, 202, 116, 36)
					assert.InDelta(t, left+line.Bounds[0], ink[0], 0.8)
					assert.InDelta(t, left+line.Bounds[2], ink[2], 0.8)
					assert.InDelta(t, 200+20-line.Height/2-line.Bounds[3], ink[1], 0.8, "the line is in the middle of the height")
					assert.InDeltaSlice(t, []int{255, 0, 0}, pick(seen, 120, 200.5), 6)
					assert.InDeltaSlice(t, []int{255, 0, 0}, pick(seen, 60.5, 220), 6)
					seen.nothingOutside(t, 60, 200, 120, 40)
				})
			})
		}
	}
}

func TestSeveralLinesStartAtTheTop(t *testing.T) {
	f := upside.field(doc.TextField, [4]float64{60, 200, 80, 100}, "HHHH HHHH\nH")
	f.Look.Multiline, f.Look.Align = true, doc.AlignRight
	set, err := typeset.LayoutAligned("HHHH HHHH\nH", 12, 76, typeset.Right)
	require.NoError(t, err)
	require.Greater(t, set.Height, 30.0, "three lines")
	inViewers(t, upside, f, func(t *testing.T, seen drawn) {
		row := set.Height / 3
		assert.InDelta(t, 202-set.Bounds[3], seen.ink(60, 200, 80, 100)[1], 0.8)
		assert.InDelta(t, 202-set.Bounds[1], seen.ink(60, 200, 80, 100)[3], 0.8)
		first, last := seen.ink(60, 202, 80, row), seen.ink(60, 202+2*row, 80, row)
		assert.InDelta(t, first[2], last[2], 0.6)
		assert.Greater(t, last[0], first[0]+15)
		seen.nothingOutside(t, 60, 200, 80, 100)
	})
}

func TestEachLetterHasItsOwnBox(t *testing.T) {
	for name, p := range pages() {
		t.Run(name, func(t *testing.T) {
			f := p.field(doc.TextField, [4]float64{60, 200, 120, 24}, "HIe\u0301HHHHHH")
			f.Look.Comb, f.Look.Border, f.Look.BorderColor = 6, 1, "#0000ff"
			inViewers(t, p, f, func(t *testing.T, seen drawn) {
				for box := range 6 {
					left := 60 + 20*float64(box)
					ink := seen.ink(left+1.5, 202, 17, 20)
					assert.InDelta(t, left+10, (ink[0]+ink[2])/2, 0.8, "box %d", box)
					if box > 0 {
						assert.InDeltaSlice(t, []int{0, 0, 255}, pick(seen, left, 203), 135, "the line before box %d", box)
					}
				}
				seen.nothingOutside(t, 60, 200, 120, 24)
			})
		})
	}
	f := upside.field(doc.TextField, [4]float64{60, 200, 120, 24}, "WWWWWW")
	f.Look.Comb, f.Look.Size = 6, 0
	inViewers(t, upside, f, func(t *testing.T, seen drawn) {
		for box := range 6 {
			ink := seen.ink(60+20*float64(box), 200, 20, 24)
			assert.Greater(t, ink[2]-ink[0], 11.0)
			assert.Less(t, ink[3]-ink[1], 24.0)
		}
		high := seen.ink(60, 200, 20, 24)
		f.Look.Comb = 12
		narrow := drawn{Image: inPDFium(t, upside, upside.file(buildField(t, f)), nil)}.ink(60, 200, 10, 24)
		assert.Less(t, narrow[3]-narrow[1], 0.7*(high[3]-high[1]), "a letter is as wide as its box at most")
		f.Look.Comb = 6
	})
}

func TestBackgroundAndEveryBorderAreDrawn(t *testing.T) {
	const white, red, blue, gray, silver, dark = "#ffffff", "#ff0000", "#0000ff", "#808080", "#bfbfbf", "#000080"
	type probe struct {
		x, y float64
		want string
	}
	for style, probes := range map[doc.BorderStyle][]probe{
		doc.SolidBorder:     {{61, 220, red}, {179, 220, red}, {100, 201, red}, {100, 239, red}, {63, 220, blue}},
		doc.DashedBorder:    {{65, 201, red}, {75, 201, blue}, {85, 201, red}, {63, 220, blue}},
		doc.BeveledBorder:   {{61, 220, red}, {63, 220, white}, {100, 203, white}, {177, 220, dark}, {100, 237, dark}, {65, 220, blue}},
		doc.InsetBorder:     {{61, 220, red}, {63, 220, gray}, {100, 203, gray}, {177, 220, silver}, {100, 237, silver}, {65, 220, blue}},
		doc.UnderlineBorder: {{61, 220, blue}, {179, 220, blue}, {100, 201, blue}, {100, 239, red}},
	} {
		t.Run(string(style), func(t *testing.T) {
			f := upside.field(doc.TextField, [4]float64{60, 200, 120, 40})
			f.Look.Fill, f.Look.Border, f.Look.BorderColor, f.Look.BorderStyle, f.Look.Dash = blue, 2, red, style, []float64{10}
			if style != doc.DashedBorder {
				f.Look.Dash = nil
			}
			inViewers(t, upside, f, func(t *testing.T, seen drawn) {
				for _, probe := range probes {
					want, err := parseColor(&doc.Annot{Color: probe.want})
					require.NoError(t, err)
					assert.InDeltaSlice(t, []float64{want[0] * 255, want[1] * 255, want[2] * 255}, pick(seen, probe.x, probe.y), 6, "%v, %v", probe.x, probe.y)
				}
				seen.nothingOutside(t, 60, 200, 120, 40)
			})
		})
	}
}

func TestWhatIsTooLongIsCutInsideOfTheBorder(t *testing.T) {
	for name, change := range map[string]func(f *doc.Field){
		"one line":      func(*doc.Field) {},
		"at the right":  func(f *doc.Field) { f.Look.Align = doc.AlignRight },
		"several lines": func(f *doc.Field) { f.Look.Multiline = true },
		"a drop-down":   func(f *doc.Field) { f.Type = doc.Dropdown },
		"a list":        func(f *doc.Field) { f.Type, f.Options = doc.ListField, []doc.Option{{Label: strings.Repeat("H", 40)}} },
	} {
		t.Run(name, func(t *testing.T) {
			f := upside.field(doc.TextField, [4]float64{60, 200, 80, 30}, strings.Repeat("HHHHH ", 60))
			f.Look.Border, f.Look.BorderColor, f.Look.Size = 2, "#ff0000", 40
			change(f)
			inViewers(t, upside, f, func(t *testing.T, seen drawn) {
				assert.InDeltaSlice(t, []int{255, 0, 0}, pick(seen, 139, 215), 6)
				assert.InDeltaSlice(t, []int{255, 0, 0}, pick(seen, 100, 229), 6)
				assert.Positive(t, inked(seen, 62, 202, 76, 26))
				assert.Less(t, seen.ink(62, 202, 76, 26)[0], 70.0, "the start is in sight")
				seen.nothingOutside(t, 60, 200, 80, 30)
			})
		})
	}
}

// What is out of sight isn't drawn at all, and doesn't change what is.
func TestWhatDoesNotFitChangesNothing(t *testing.T) {
	same := func(kind doc.FieldType, change func(f *doc.Field, long bool)) {
		var forms [2]Form
		for i, long := range []bool{false, true} {
			f := upside.field(kind, [4]float64{60, 200, 80, 30})
			change(f, long)
			forms[i] = buildField(t, f)
		}
		assert.Equal(t, forms[0], forms[1])
	}
	same(doc.TextField, func(f *doc.Field, right bool) {
		f.Values = []string{strings.Repeat("H", 40)}
		if right {
			f.Look.Align = doc.AlignRight
		}
	})
	same(doc.TextField, func(f *doc.Field, long bool) {
		f.Look.Comb, f.Look.Size, f.Values = 2, 0, []string{"HI"}
		if long {
			f.Values = []string{"HIWWW"}
		}
	})
	same(doc.ListField, func(f *doc.Field, long bool) {
		f.Options = make([]doc.Option, 2)
		if long {
			f.Options = make([]doc.Option, 50)
		}
	})
}

func TestTextThatChoosesItsSizeFits(t *testing.T) {
	size := func(rect [4]float64, text string, multiline bool) (width, height float64) {
		f := upside.field(doc.TextField, rect, text)
		f.Look.Size, f.Look.Multiline = 0, multiline
		form := buildField(t, f)
		seen := drawn{Image: inPDFium(t, upside, upside.file(form), nil)}
		ink := seen.ink(rect[0], rect[1], rect[2], rect[3])
		return ink[2] - ink[0], ink[3] - ink[1]
	}
	_, low := size([4]float64{60, 200, 180, 20}, "H", false)
	_, high := size([4]float64{60, 200, 180, 40}, "H", false)
	assert.InDelta(t, 2*low, high, 1, "a short line is as high as the field allows")
	assert.Greater(t, high, 20.0)
	width, height := size([4]float64{60, 200, 180, 40}, strings.Repeat("H", 30), false)
	assert.InDelta(t, 176, width, 3, "a long one as wide")
	assert.Less(t, height, high/2)

	_, one := size([4]float64{60, 200, 180, 100}, "H", true)
	reference, err := typeset.Layout("H", 12, 100)
	require.NoError(t, err)
	assert.InDelta(t, reference.Bounds[3]-reference.Bounds[1], one, 0.8, "a little text has the normal size")
	words := strings.Repeat("HHH ", 60)
	normal, err := typeset.Layout(words, 12, 176)
	require.NoError(t, err)
	require.Greater(t, normal.Height, 100.0)
	_, all := size([4]float64{60, 200, 180, 100}, words, true)
	assert.Less(t, all, 97.0, "much text gets smaller")
	assert.Greater(t, all, 75.0)
}

func TestAListShowsItsChosenLines(t *testing.T) {
	options := func(count int) (list []doc.Option) {
		for i := range count {
			list = append(list, doc.Option{Export: fmt.Sprint(i), Label: strings.Repeat("H", i%3+1)})
		}
		return list
	}
	row, err := typeset.Layout("", 12, 100)
	require.NoError(t, err)
	chosen := []int{153, 193, 218}
	lines := func(t *testing.T, count, visible int, values ...string) (widths []int, picked []bool) {
		f := upside.field(doc.ListField, [4]float64{60, 200, 100, row.Height * float64(visible)}, values...)
		f.Options = options(count)
		form := buildField(t, f)
		seen := drawn{inPDFium(t, upside, upside.file(form), nil), blank(t, upside, false)}
		seen.nothingOutside(t, 60, 200, 100, row.Height*float64(visible))
		one, err := typeset.Layout("H", 12, 100)
		require.NoError(t, err)
		for i := range visible {
			top := 200 + row.Height*float64(i)
			ink := seen.ink(60, top, 100, row.Height)
			letters := 0
			if ink[0] < ink[2] {
				letters = int(math.Round((ink[2] - 62) / one.Width))
			}
			widths = append(widths, letters)
			c := at(seen, 150, top+row.Height/2)
			picked = append(picked, math.Abs(float64(c[0]-chosen[0]))+math.Abs(float64(c[2]-chosen[2])) < 8)
		}
		return widths, picked
	}
	widths, picked := lines(t, 3, 4, "1", "2")
	assert.Equal(t, []int{1, 2, 3, 0}, widths)
	assert.Equal(t, []bool{false, true, true, false}, picked)
	widths, picked = lines(t, 9, 3, "4")
	assert.Equal(t, []int{2, 3, 1}, widths, "the chosen line comes first")
	assert.Equal(t, []bool{true, false, false}, picked)
	_, picked = lines(t, 9, 3, "8")
	assert.Equal(t, []bool{false, false, true}, picked, "no room is left below the last one")
	_, picked = lines(t, 9, 3, "2")
	assert.Equal(t, []bool{false, false, true}, picked, "it is in sight from the start")
	widths, picked = lines(t, 9, 3)
	assert.Equal(t, []int{1, 2, 3}, widths)
	assert.Equal(t, []bool{false, false, false}, picked)
}

func TestADropDownShowsTheLabelOfItsValue(t *testing.T) {
	f := upside.field(doc.Dropdown, [4]float64{60, 200, 100, 20}, "x")
	f.Options = []doc.Option{{Export: "y", Label: "wrong"}, {Export: "x", Label: "Label"}}
	labeled := buildField(t, f)
	assert.Equal(t, buildField(t, upside.field(doc.TextField, [4]float64{60, 200, 100, 20}, "Label")), labeled)
	f.Values = []string{"typed"}
	assert.Equal(t, buildField(t, upside.field(doc.TextField, [4]float64{60, 200, 100, 20}, "typed")), buildField(t, f))
}

func TestButtonsHaveTheirMark(t *testing.T) {
	button := func(kind doc.FieldType, mark doc.Mark, state string) *doc.Field {
		f := upside.field(kind, [4]float64{60, 200, 40, 40})
		f.State, f.Look.Mark, f.Look.Size = state, mark, 0
		f.Look.Fill, f.Look.Border, f.Look.BorderColor = "#ffff00", 2, "#ff0000"
		return f
	}
	for mark, points := range map[doc.Mark]struct{ inside, outside [][2]float64 }{
		doc.CheckMark:   {[][2]float64{{76, 227}, {90, 213}}, [][2]float64{{80, 208}, {68, 211}}},
		doc.CrossMark:   {[][2]float64{{80, 220}, {71, 211}, {89, 211}, {71, 229}, {89, 229}}, [][2]float64{{80, 210}, {70, 220}}},
		doc.CircleMark:  {[][2]float64{{80, 220}, {73, 220}, {80, 227}}, [][2]float64{{71, 211}, {80, 208}}},
		doc.SquareMark:  {[][2]float64{{80, 220}, {71, 211}, {89, 229}}, [][2]float64{{80, 207}, {67, 220}}},
		doc.DiamondMark: {[][2]float64{{80, 220}, {80, 208}, {68, 220}}, [][2]float64{{71, 211}, {89, 229}}},
		doc.StarMark:    {[][2]float64{{80, 220}, {80, 209}}, [][2]float64{{80, 230}, {71, 211}}},
	} {
		t.Run(string(mark), func(t *testing.T) {
			inViewers(t, upside, button(doc.Checkbox, mark, "Yes"), func(t *testing.T, seen drawn) {
				for _, p := range points.inside {
					assert.InDeltaSlice(t, black[:], pick(seen, p[0], p[1]), 6, "%v", p)
				}
				for _, p := range points.outside {
					assert.InDeltaSlice(t, []int{255, 255, 0}, pick(seen, p[0], p[1]), 6, "%v", p)
				}
				ink := seen.ink(63, 203, 34, 34)
				assert.InDelta(t, 80, (ink[0]+ink[2])/2, 1)
				assert.InDelta(t, 220, (ink[1]+ink[3])/2, 2)
				assert.InDeltaSlice(t, []int{255, 0, 0}, pick(seen, 61, 201), 6)
				seen.nothingOutside(t, 60, 200, 40, 40)
			})
		})
	}
	inViewers(t, upside, button(doc.Checkbox, doc.CheckMark, ""), func(t *testing.T, seen drawn) {
		assert.InDeltaSlice(t, []int{255, 255, 0}, pick(seen, 80, 220), 6)
	})
	inViewers(t, upside, button(doc.Radio, doc.CircleMark, "a"), func(t *testing.T, seen drawn) {
		assert.InDeltaSlice(t, black[:], pick(seen, 80, 220), 6)
		assert.InDeltaSlice(t, []int{255, 0, 0}, pick(seen, 61, 220), 6)
		assert.InDeltaSlice(t, white[:], pick(seen, 62, 202), 6, "the field is a circle")
	})
	for name, change := range map[string]func(*doc.Field){
		"beveled":    func(f *doc.Field) { f.Look.BorderStyle = doc.BeveledBorder },
		"all border": func(f *doc.Field) { f.Look.Border = 500 },
	} {
		f := button(doc.Radio, doc.CircleMark, "a")
		change(f)
		assert.InDeltaSlice(t, white[:], pick(inPDFium(t, upside, upside.file(buildField(t, f)), nil), 96.5, 236.5), 6, name)
	}
	small := button(doc.Checkbox, doc.SquareMark, "Yes")
	small.Look.Size = 10
	inViewers(t, upside, small, func(t *testing.T, seen drawn) {
		ink := seen.ink(63, 203, 34, 34)
		assert.InDelta(t, 6.4, ink[2]-ink[0], 1, "a size for the mark counts")
	})
}

func TestFieldsShowAnyScript(t *testing.T) {
	const text = "Grüße 中文 مرحبا"
	set, err := typeset.Layout(text, 12, 1000)
	if err != nil {
		pdftest.Missing(t, "fonts for Chinese and Arabic")
	}
	inViewers(t, upside, upside.field(doc.TextField, [4]float64{60, 200, 180, 30}, text), func(t *testing.T, seen drawn) {
		ink := seen.ink(60, 200, 180, 30)
		assert.InDelta(t, set.Bounds[2]-set.Bounds[0], ink[2]-ink[0], 1.5)
	})
	const emoji = "\U0001f600"
	face, err := typeset.Layout(emoji, 12, 1000)
	if err != nil || len(face.Pictures) != 1 {
		pdftest.Missing(t, "a color emoji font")
	}
	comb := upside.field(doc.TextField, [4]float64{60, 200, 90, 80}, emoji+"a\U0001f44d\U0001f3fd")
	comb.Look.Comb, comb.Look.Size = 3, 20
	form := buildField(t, comb)
	require.Len(t, form.Pictures, 2, "one letter each, also when it has several characters")
	inViewers(t, upside, comb, func(t *testing.T, seen drawn) {
		for _, x := range []float64{75, 135} {
			c := pick(seen, x, 240)
			assert.Greater(t, c[0]-c[2], 60, "yellow or brown at %v", x)
		}
	})
}

func TestTheSameFieldGivesTheSameBytes(t *testing.T) {
	f := upside.field(doc.TextField, [4]float64{60, 200, 90, 30}, "Text")
	f.Look.Size = 0
	assert.Equal(t, buildField(t, f), buildField(t, f))
	long := upside.field(doc.TextField, [4]float64{60, 200, 90, 30}, strings.Repeat("a", typeset.MaxRunes+500))
	assert.NotEmpty(t, buildField(t, long).Content, "a value can be longer than what is shown")
}

func TestOddFieldsAreRefusedOrStillDrawn(t *testing.T) {
	rect := [4]float64{60, 200, 90, 30}
	_, err := fieldForm(upside.field(doc.TextField, rect, "a\U0010fffd"), pictures{})
	var coded interface{ Code() string }
	require.ErrorAs(t, err, &coded)
	assert.Equal(t, "UNENCODABLE", coded.Code())
	for name, change := range map[string]func(*doc.Field){
		"a size that is no number": func(f *doc.Field) { f.Look.Size = math.NaN() },
		"an endless border":        func(f *doc.Field) { f.Look.Border = math.Inf(1) },
		"an endless rect":          func(f *doc.Field) { f.Look.Rect[2] = 1e30 },
		"no color":                 func(f *doc.Field) { f.Look.Color = "red" },
		"no border color":          func(f *doc.Field) { f.Look.Border, f.Look.BorderColor = 1, "red" },
		"no background":            func(f *doc.Field) { f.Look.Fill = "red" },
		"a signature":              func(f *doc.Field) { f.Type = doc.SignatureField },
	} {
		f := upside.field(doc.TextField, rect, "a")
		change(f)
		_, err := fieldForm(f, pictures{})
		assert.Error(t, err, name)
	}
	for _, kind := range []doc.FieldType{doc.TextField, doc.Checkbox, doc.Radio, doc.Dropdown, doc.ListField} {
		for name, change := range map[string]func(*doc.Field){
			"no room":         func(f *doc.Field) { f.Look.Rect = [4]float64{60, 600, 60, 600} },
			"hardly room":     func(f *doc.Field) { f.Look.Rect = [4]float64{60, 600, 60.5, 600.5} },
			"a border alone":  func(f *doc.Field) { f.Look.Border = 500 },
			"a border around": func(f *doc.Field) { f.Look.Border = 7 },
			"a tiny size":     func(f *doc.Field) { f.Look.Size = 1e-9 },
			"a huge size":     func(f *doc.Field) { f.Look.Size = 1e6 },
			"many boxes":      func(f *doc.Field) { f.Look.Comb = 1000 },
			"several lines":   func(f *doc.Field) { f.Look.Multiline, f.Look.Rect = true, [4]float64{60, 600, 61, 601} },
		} {
			for _, size := range []float64{0, 12} {
				f := upside.field(kind, rect, "a", "b")
				f.State, f.Options = "Yes", []doc.Option{{Export: "a", Label: "a"}}
				f.Look.Size, f.Look.BorderColor, f.Look.BorderStyle = size, "#ff0000", doc.BeveledBorder
				change(f)
				form, err := fieldForm(f, pictures{})
				require.NoError(t, err, "%s, %s", kind, name)
				assert.NotRegexp(t, `NaN|Inf|[0-9]{12}`, string(form.Content), "%s, %s", kind, name)
			}
		}
	}
}

func TestANumberIsDrawnAsItIsShown(t *testing.T) {
	field := doc.Field{Type: doc.TextField, Values: []string{"1234.5"}, Look: doc.FieldLook{Rect: [4]float64{0, 0, 100, 20}, Size: 10}}
	plain, err := Build(doc.Annot{Kind: doc.FormPart, Field: &field})
	require.NoError(t, err)
	field.Shown = "1.234,50"
	shown, err := Build(doc.Annot{Kind: doc.FormPart, Field: &field})
	require.NoError(t, err)
	assert.NotEqual(t, plain.Content, shown.Content)
	field.Values, field.Shown = []string{"1.234,50"}, ""
	same, err := Build(doc.Annot{Kind: doc.FormPart, Field: &field})
	require.NoError(t, err)
	assert.Equal(t, same.Content, shown.Content)
}
