package appearance

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

// A callout whose line of 2 pt comes to its tip at [100 300] from the right, so the endings are 12 pt large.
func pointing(ending, fill string) doc.Annot {
	return doc.Annot{
		Kind: doc.TextBox, Rect: [4]float64{205, 285, 305, 315}, Color: "#000000", FontSize: 12, Border: 2, BorderColor: "#0000ff",
		Padding: 4, Tip: &[2]float64{100, 300}, Extras: &doc.Extras{Ending: ending, EndingFill: fill},
	}
}

func TestEveryEndingOfACalloutIsDrawnAtItsTip(t *testing.T) {
	p := page{doc.Geometry{Crop: [4]float64{0, 0, 700, 900}}}
	line, filled, paper := [3]int{0, 0, 255}, [3]int{0, 255, 0}, [3]int{255, 255, 255}
	// Places are along the line from the tip, and upwards from it.
	type spots map[[2]float64][3]int
	for name, want := range map[string]spots{
		"None":         {{0, 5}: paper, {0, -5}: paper, {8, 4}: paper, {0.5, 0}: line},
		"Wiggle":       {{0, 5}: paper, {0, -5}: paper, {8, 4}: paper, {0.5, 0}: line},
		"Square":       {{-3, 3}: filled, {-6, 3}: line, {0, 6}: line, {-8, 0}: paper},
		"Circle":       {{-3, 0}: filled, {-6, 0}: line, {-5.5, 5.5}: paper},
		"Diamond":      {{-2, 1}: filled, {-3, 3}: line, {-5, 5}: paper},
		"OpenArrow":    {{8, 4}: line, {8, -4}: line, {10, 2.5}: paper, {0, 5}: paper},
		"ClosedArrow":  {{9, 2}: filled, {8, 4}: line, {0, 5}: paper},
		"Butt":         {{0, 5}: line, {0, -5}: line, {8, 4}: paper},
		"ROpenArrow":   {{4, 4}: line, {4, -4}: line, {2, 2}: paper},
		"RClosedArrow": {{3, 2}: filled, {4, 4}: line, {0, 0}: line, {9, 5}: paper},
		"Slash":        {{2.5, 4.3}: line, {-2.5, -4.3}: line, {-2.5, 4.3}: paper},
	} {
		t.Run(name, func(t *testing.T) {
			form, err := Build(pointing(name, "#00ff00"))
			require.NoError(t, err)
			picture := inPDFium(t, p, p.file(form), nil)
			for spot, color := range want {
				x, y := p.ToPage(100+spot[0], 300+spot[1])
				assert.Equal(t, color, at(picture, x, y), "at %v", spot)
			}
		})
	}
}

func TestAnEndingWithoutAFillColorIsNotFilled(t *testing.T) {
	p := page{doc.Geometry{Crop: [4]float64{0, 0, 700, 900}}}
	form, err := Build(pointing("Square", ""))
	require.NoError(t, err)
	x, y := p.ToPage(97, 303)
	assert.Equal(t, [3]int{255, 255, 255}, at(inPDFium(t, p, p.file(form), nil), x, y))
}

// The box may be as large as a number allows, the drawing of its cloud is not.
func TestACloudOfAHugeBoxHasABoundedNumberOfArcs(t *testing.T) {
	a := pointing("", "")
	a.Tip, a.Extras, a.Rect = nil, &doc.Extras{Cloud: 2}, [4]float64{0, 0, 1e6, 1e6}
	form, err := Build(a)
	require.NoError(t, err)
	assert.LessOrEqual(t, bytes.Count(form.Content, []byte(" c\n")), 800)
}

// The box of pointing is [201 281 309 319]. Arcs of 4 + 5*2 + 2 = 16 pt make seven of 108/7 on its bottom, which reach
// 0.4 of that out of it.
func TestACloudBulgesOutOfItsBox(t *testing.T) {
	p := page{doc.Geometry{Crop: [4]float64{0, 0, 700, 900}}}
	a := pointing("", "")
	a.Tip, a.Fill, a.Extras = nil, "#00ff00", &doc.Extras{Cloud: 2}
	form, err := Build(a)
	require.NoError(t, err)
	picture := inPDFium(t, p, p.file(form), nil)
	colorAt := func(x, y float64) [3]int {
		x, y = p.ToPage(x, y)
		return at(picture, x, y)
	}
	const middle, reach = 201 + 108.0/14, 0.4 * 108 / 7
	assert.Equal(t, [3]int{0, 0, 255}, colorAt(middle, 281-reach), "the line of an arc")
	assert.Equal(t, [3]int{0, 255, 0}, colorAt(middle, 278), "the fill inside of it")
	assert.Equal(t, [3]int{255, 255, 255}, colorAt(middle, 281-reach-2.5), "beyond it")
}

// A line to a knee that lies on the tip or on the box has no direction, or a part of no length.
func TestAKneeThatIsNoBendIsLeftOut(t *testing.T) {
	for name, knee := range map[string][2]float64{
		"on the tip": {100, 300}, "next to the tip": {100.2, 300}, "on the end at the box": {201, 300}, "next to it": {200.8, 300},
	} {
		t.Run(name, func(t *testing.T) {
			a := pointing("OpenArrow", "")
			a.Extras.Knee = &knee
			form, err := Build(a)
			require.NoError(t, err)
			assert.Equal(t, []float64{100, 300, 201, 300}, form.Callout)
		})
	}
}
