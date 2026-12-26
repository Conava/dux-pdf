package engine

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackgroundAndBorderOfATextBoxAreFound(t *testing.T) {
	type box struct {
		fill, line              string
		border, radius, padding float64
		rect                    [4]float64
	}
	plain := box{"", "#000000", 0, 0, 4, [4]float64{100, 200, 260, 260}}
	lined := box{"#ffff00", "#0000ff", 2, 0, 4, [4]float64{105, 205, 255, 255}}
	round := func(b box, radius float64) box {
		b.radius = radius
		return b
	}
	// 158 by 58 like the square ones, with a radius of 10 and as round as it gets.
	const tenRound = "1 1 0 rg 0 0 1 RG 2 w 11 1 m 149 1 l 154.523 1 159 5.477 159 11 c 159 49 l 159 54.523 154.523 59 149 59 c " +
		"11 59 l 5.477 59 1 54.523 1 49 c 1 11 l 1 5.477 5.477 1 11 1 c h B"
	const allRound = "1 1 0 rg 0 0 1 RG 2 w 30 1 m 130 1 l 146.016 1 159 13.984 159 30 c 159 46.016 146.016 59 130 59 c " +
		"30 59 l 13.984 59 1 46.016 1 30 c 1 13.984 13.984 1 30 1 c h B"
	const oval = "1 1 0 rg 0 0 1 RG 2 w 80 1 m 123.63 1 159 13.984 159 30 c 159 46.016 123.63 59 80 59 c " +
		"36.37 59 1 46.016 1 30 c 1 13.984 36.37 1 80 1 c h B"
	const inward = "1 1 0 rg 0 0 1 RG 2 w 11 1 m 149 1 l 149 6.523 153.477 11 159 11 c 159 49 l 153.477 49 149 53.477 149 59 c " +
		"11 59 l 11 53.477 6.523 49 1 49 c 1 11 l 6.523 11 11 6.523 11 1 c h B"
	// times has the same path with the numbers of its coordinates, and its line, multiplied.
	times := func(by float64, drawing string) string {
		colors, path, _ := strings.Cut(drawing, " RG ")
		fields := strings.Fields(path)
		for i, field := range fields {
			if n, err := strconv.ParseFloat(field, 64); err == nil {
				fields[i] = strconv.FormatFloat(n*by, 'f', 3, 64)
			}
		}
		return colors + " RG " + strings.Join(fields, " ")
	}
	const square = "1 1 0 rg 0 0 1 RG 2 w 1 1 158 58 re B"
	type textBox struct {
		entries, drawing string
		want             box
	}
	tests := map[string]textBox{
		"filled and lined":       {"", "1 1 0 rg 0 0 1 RG 2 w 1 1 158 58 re B", lined},
		"filled, then lined":     {"", "1 1 0 rg 0 0 160 60 re f 3 w 1.5 1.5 157 57 re S", box{"#ffff00", "#000000", 3, 0, 4, [4]float64{105.5, 205.5, 254.5, 254.5}}},
		"filled only":            {"", "1 1 0 rg 0 0 160 60 re f", box{"#ffff00", "#000000", 0, 0, 4, [4]float64{104, 204, 256, 256}}},
		"neither":                {"", "0 0 1 rg 5 5 20 20 re f", plain},
		"nothing drawn":          {"/C[0 1 0]/Border[3 3 2]", "", box{"#00ff00", "#000000", 2, 3, 4, [4]float64{105, 205, 255, 255}}},
		"nothing drawn, bare":    {"", "", plain},
		"round":                  {"", tenRound, round(lined, 10)},
		"round, said otherwise":  {"/Border[3 3 2]", tenRound, round(lined, 10)},
		"square, said otherwise": {"/Border[3 3 2]", "1 1 0 rg 0 0 1 RG 2 w 1 1 158 58 re B", lined},
		"no room for the radius": {"/Border[50 50 2]", allRound, round(lined, 29)},
		"endless radius":         {"/DuxPDFInsets(5 5 5 5)/Border[20000 20000 2]", allRound, round(lined, 29)},
		"own, no room":           {"/DuxPDFInsets(5 5 5 5)/Border[50 50 2]", allRound, round(lined, 50)},
		"small units":            {"", ".1 0 0 .1 0 0 cm " + times(10, tenRound), round(lined, 10)},
		"small units, square":    {"", ".24 0 0 .24 0 0 cm " + times(1/.24, square), lined},
		"turned":                 {"", "0 1 -1 0 160 0 cm 1 1 0 rg 0 0 1 RG 2 w 1 1 58 158 re B", lined},
		"large area":             {"BBox[0 0 1600 600]", times(10, tenRound), round(lined, 10)},
		"large area, square":     {"BBox[0 0 1600 600]", times(10, square), lined},
		"half the area":          {"BBox[0 0 80 30]", "1 1 0 rg 0 0 1 RG 1 w .5 .5 79 29 re B", lined},
		"area elsewhere":         {"BBox[500 500 660 560]", "1 1 0 rg 0 0 1 RG 2 w 501 501 158 58 re B", lined},
		"part of a large area":   {"BBox[0 0 1600 600]", "1 1 0 rg 0 0 1 RG 2 w 5 5 150 50 re B 0 1 m 1600 1 l S", plain},
		"its own clip":           {"", "20 20 100 20 re W n 1 1 0 rg 0 0 1 RG 2 w 1 1 158 58 re B", lined},
		"clip along the frame":   {"", "1 1 158 58 re W n 1 1 0 rg 0 0 1 RG 2 w 1 1 158 58 re B", lined},
		"empty area":             {"BBox[0 0 0 0]", "1 1 0 rg 0 0 1 RG 2 w 1 1 158 58 re B", lined},
		"no area":                {"BBox[]", "1 1 0 rg 0 0 1 RG 2 w 1 1 158 58 re B", lined},
		"inward corners":         {"", inward, lined},
		"oval":                   {"", oval, lined},
		// A letter of this app can be as large as its box.
		"own without either":      {"/DuxPDFInsets(0 0 0 0)", "0 0 0 rg 0 0 160 60 re f", plain},
		"own with both":           {"/DuxPDFInsets(5 5 5 9)", "1 1 0 rg 2 w 1 1 158 58 re B", box{"#ffff00", "#000000", 2, 0, 4, [4]float64{105, 209, 255, 255}}},
		"own, letters all around": {"/DuxPDFInsets(1 1 1 1)/Border[6 6 0]", "0 0 0 rg 5 5 20 20 re f", box{"", "#000000", 0, 6, 4, [4]float64{101, 201, 259, 259}}},
		"own, turned off":         {"/DuxPDFInsets(0 0 0 0)/DuxPDFBorderColor(#00ff00)/Border[6 6 0]", "0 0 0 rg 5 5 20 20 re f", box{"", "#00ff00", 0, 6, 4, plain.rect}},
		"own, bad color":          {"/DuxPDFInsets(0 0 0 0)/DuxPDFBorderColor(#00ff0)/Border[-6 -6 0]", "0 0 0 rg 5 5 20 20 re f", plain},
		// Left, top, right, bottom.
		"own, uneven": {"/DuxPDFInsets(1 2 3 4)", "", box{"", "#000000", 0, 0, 4, [4]float64{101, 204, 257, 258}}},
	}
	// Insets that say nothing leave a box like one of another app.
	other := box{"#00ff00", "#000000", 0, 0, 4, [4]float64{104, 204, 256, 256}}
	for _, useless := range []string{"", "1 2 3", "1 2 3 4 5", "-1 0 0 0", "NaN 0 0 0", "Inf 0 0 0", "100 0 60 0", "0 30 0 30", "a b c d", "1e999 0 0 0"} {
		tests["insets "+useless] = textBox{"/C[0 1 0]/DuxPDFInsets(" + useless + ")", "", other}
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			look, area := "", "BBox[0 0 160 60]"
			if strings.HasPrefix(test.entries, "BBox") {
				area, test.entries = test.entries, ""
			}
			if test.drawing != "" {
				look = "/AP<</N 5 0 R>>"
			}
			var file bytes.Buffer
			file.WriteString("%PDF-1.7\n")
			var table strings.Builder
			objects := []string{
				"<</Type/Catalog/Pages 2 0 R>>",
				"<</Type/Pages/Count 1/Kids[3 0 R]>>",
				"<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 400]/Annots[4 0 R]/Resources<<>>>>",
				"<</Type/Annot/Subtype/FreeText/F 4/Rect[100 200 260 260]/DA(/Helv 12 Tf 0 g)/Contents(a)" + test.entries + look + ">>",
				fmt.Sprintf("<</Type/XObject/Subtype/Form/%s/Resources<<>>/Length %d>>\nstream\n%s\nendstream", area, len(test.drawing), test.drawing),
			}
			for i, object := range objects {
				fmt.Fprintf(&table, "%010d 00000 n \n", file.Len())
				fmt.Fprintf(&file, "%d 0 obj\n%s\nendobj\n", i+1, object)
			}
			fmt.Fprintf(&file, "xref\n0 6\n0000000000 65535 f \n%strailer\n<</Size 6/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", table.String(), file.Len())
			readDoc(t, file.Bytes(), "", func(d Doc) error {
				annots, err := d.Annots(0)
				require.NoError(t, err)
				a := annots[0]
				// Scaled drawings are read within a hundredth of a point.
				got := box{a.Fill, a.BorderColor, a.Border, a.Radius, a.Padding, a.Rect}
				for _, n := range []*float64{&got.border, &got.radius, &got.rect[0], &got.rect[1], &got.rect[2], &got.rect[3]} {
					*n = math.Round(*n*100) / 100
				}
				assert.Equal(t, test.want, got)
				assert.Equal(t, "#000000", a.Color)
				return nil
			})
		})
	}
}
