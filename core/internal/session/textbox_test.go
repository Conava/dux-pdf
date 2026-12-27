package session

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"image"
	"image/png"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/typeset"
)

func reopened(t *testing.T, st *Store, path string) *Session {
	t.Helper()
	s, _, err := st.Open(t.Context(), copyOf(t, path), "")
	require.NoError(t, err)
	require.NoError(t, s.SetMode(Edit))
	return s
}

func firstAnnot(t *testing.T, st *Store, s *Session) Annot {
	t.Helper()
	annots := pageOne(t, s)
	require.NotEmpty(t, annots)
	return annots[0]
}

// pageOne has the annotations of the first page.
func pageOne(t *testing.T, s *Session) []Annot {
	t.Helper()
	info, err := s.PageInfo(t.Context(), s.Snapshot().State.Pages[0].ID)
	require.NoError(t, err)
	return info.Annots
}

// Fields that aren't named are at their defaults.
func assertFrame(t *testing.T, fields string, a Annot) {
	t.Helper()
	want := struct {
		Fill, BorderColor string
		Border, Radius    float64
	}{BorderColor: "#000000"}
	got := want
	require.NoError(t, json.Unmarshal([]byte("{"+fields+"}"), &want, json.MatchCaseInsensitiveNames(true)))
	got.Fill, got.BorderColor, got.Border, got.Radius = *a.Fill, *a.BorderColor, *a.Border, *a.Radius
	assert.Equal(t, want, got)
}

func TestBackgroundAndBorderSurviveAnyNumberOfSaves(t *testing.T) {
	st := saveStore(t)
	for _, frame := range []string{
		`"fill":"","border":0`, `"fill":"#ffffff","border":0`, `"fill":"","border":1`, `"fill":"#ffd54a","border":2.5`,
		`"fill":"#07815f","border":0,"radius":4`, `"fill":"#fdf3d9","border":1,"borderColor":"#c1272d","radius":4`,
		`"fill":"","border":0,"borderColor":"#c1272d","radius":7.25`, `"fill":"","border":1.5,"borderColor":"#0b7f3a","radius":200`,
	} {
		for _, rotation := range []string{"", "/Rotate 90", "/Rotate 180", "/Rotate 270"} {
			t.Run(frame+rotation, func(t *testing.T) {
				s := openEditing(t, st, overlapping(rotation), "")
				edit(t, s, `{"type":"annot.delete","ids":["P0a0","P0a1"]}`)
				// The j sticks out of the box, and the text just fits into one line.
				edit(t, s, `{"type":"annot.add","annots":[{"page":"P0","kind":"textbox","color":"#000000","fontSize":14,"text":"just one line","rect":[60,60,82,20]}]}`)
				added := s.Snapshot().State.Pages[0].Added[0].ID
				bare := pagePicture(t, st, s, 0)
				edit(t, s, `{"type":"annot.update","id":"`+added+`",`+frame+`}`)
				want, picture := firstAnnot(t, st, s), pagePicture(t, st, s, 0)
				assertFrame(t, frame, want)
				if *want.Fill != "" || *want.Border > 0 {
					edit(t, s, `{"type":"annot.update","id":"`+added+`","fill":"","border":0,"borderColor":"#000000","radius":0}`)
					assert.True(t, bytes.Equal(bare, pagePicture(t, st, s, 0)), "off again")
					_, err := s.Undo(s.Snapshot().Rev)
					require.NoError(t, err)
				}
				assert.Equal(t, want, firstAnnot(t, st, s), "undone")
				assert.True(t, bytes.Equal(picture, pagePicture(t, st, s, 0)), "undone")

				for round := range 3 {
					path := save(t, s, SaveOptions{}).Path
					s = reopened(t, st, path)
					got := firstAnnot(t, st, s)
					assert.InDeltaSlice(t, want.Rect[:], got.Rect[:], 0.01, "round %d", round+1)
					assert.Equal(t, []any{want.Color, *want.Fill, *want.BorderColor, want.Text}, []any{got.Color, *got.Fill, *got.BorderColor, got.Text}, "round %d", round+1)
					assert.InDeltaSlice(t, []float64{want.FontSize, *want.Border, *want.Radius, *want.Padding}, []float64{got.FontSize, *got.Border, *got.Radius, *got.Padding}, 0.001, "round %d", round+1)
					assert.Zero(t, differentColors(picture, pagePicture(t, st, s, 0)), "round %d", round+1)
					// Drawn anew each time, and back at the old place.
					edit(t, s, `{"type":"annot.update","id":"P0a0","move":[5,0]}`)
					edit(t, s, `{"type":"annot.update","id":"P0a0","move":[-5,0]}`)
				}
			})
		}
	}
}

// The picture has one pixel per point.
func inPoppler(t *testing.T, path string) image.Image {
	t.Helper()
	out := filepath.Join(t.TempDir(), "page")
	poppler(t, "pdftoppm", "-r", "72", "-png", "-singlefile", path, out)
	picture, err := png.Decode(bytes.NewReader(contents(t, out+".png")))
	require.NoError(t, err)
	return picture
}

// framed has a text box as another app writes it, with a yellow background and a line of 2 pt.
func framed(attributes, rect, matrix string, w, h int) []byte {
	return written(
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 400]"+attributes+"/Annots[4 0 R]/Resources<<>>>>",
		"<</Type/Annot/Subtype/FreeText/F 4/Rect"+rect+"/NM(a)/C[1 1 0]/BS<</W 2/S/D/D[3 3]>>/DA(/Helv 12 Tf 0 0 1 rg)/Contents(Look here)/AP<</N 5 0 R>>>>",
		stream(fmt.Sprintf("/Type/XObject/Subtype/Form/BBox[0 0 %d %d]%s/Resources<</Font<</Helv 6 0 R>>>>", w, h, matrix),
			fmt.Sprintf("1 1 0 rg 0 0 1 RG 2 w 1 1 %d %d re B BT 0 0 1 rg /Helv 12 Tf 5 %d Td (Look here) Tj ET", w-2, h-2, h-14)),
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
	)
}

func TestATextBoxOfAnotherAppKeepsItsBackgroundBorderAndSize(t *testing.T) {
	st := saveStore(t)
	for name, file := range map[string]struct {
		data []byte
		area [4]float64 // x, y, width, height on the page
	}{
		"roomy":       {framed("", "[100 200 260 260]", "", 160, 60), [4]float64{100, 140, 160, 60}},
		"tight":       {framed("", "[100 200 260 220]", "", 160, 20), [4]float64{100, 180, 160, 20}},
		"turned page": {framed("/Rotate 90", "[100 200 160 360]", "/Matrix[0 1 -1 0 0 0]", 160, 60), [4]float64{200, 100, 160, 60}},
	} {
		t.Run(name, func(t *testing.T) {
			s := openEditing(t, st, file.data, "")
			area := file.area
			for round := range 3 {
				got := firstAnnot(t, st, s)
				assert.Equal(t, "#ffff00", *got.Fill, "round %d", round+1)
				assert.InDelta(t, 2, *got.Border, 0.001)
				assert.Equal(t, "#0000ff", *got.BorderColor, "round %d", round+1)
				outer := *got.Padding + *got.Border/2
				assert.InDeltaSlice(t, area[:], []float64{got.Rect[0] - outer, got.Rect[1] - outer, got.Rect[2] + 2*outer, got.Rect[3] + 2*outer}, 0.01, "round %d", round+1)

				edit(t, s, `{"type":"annot.update","id":"P0a0","move":[10,20]}`)
				edit(t, s, fmt.Sprintf(`{"type":"annot.update","id":"P0a0","color":"#%02x0000"}`, 0x80+round))
				area[0], area[1] = area[0]+10, area[1]+20
				path := save(t, s, SaveOptions{}).Path
				picture := inPoppler(t, path)
				at := func(x, y float64) [3]uint32 {
					r, g, b, _ := picture.At(int(area[0]+x), int(area[1]+y)).RGBA()
					return [3]uint32{r >> 8, g >> 8, b >> 8}
				}
				w, h := area[2], area[3]
				line, back, paper := [3]uint32{0, 0, 255}, [3]uint32{255, 255, 0}, [3]uint32{255, 255, 255}
				assert.Equal(t, [][3]uint32{line, line, line, line}, [][3]uint32{at(0.5, h/2), at(w-0.5, h/2), at(w/2, 0.5), at(w/2, h-0.5)}, "round %d", round+1)
				assert.Equal(t, [][3]uint32{back, back}, [][3]uint32{at(2.5, 2.5), at(w-3.5, h-3.5)}, "round %d", round+1)
				assert.Equal(t, [][3]uint32{paper, paper, paper, paper}, [][3]uint32{at(-1.5, h/2), at(w+1.5, h/2), at(w/2, -1.5), at(w/2, h+1.5)}, "round %d", round+1)
				s = reopened(t, st, path)
			}
		})
	}
}

// plainFrame is a box of another app with a rounded frame and no text, 160 by 60 from 100, 140 on.
func plainFrame(area, before string, unit float64) []byte {
	n := func(points float64) string { return strconv.FormatFloat(points*unit, 'f', 3, 64) + " " }
	at := func(points ...float64) (list string) {
		for _, p := range points {
			list += n(p)
		}
		return list
	}
	const h = 8 * 0.5523
	frame := "1 1 0 rg 0 0 1 RG " + n(2) + "w " + at(9, 1) + "m " + at(151, 1) + "l " + at(151+h, 1, 159, 9-h, 159, 9) + "c " +
		at(159, 51) + "l " + at(159, 51+h, 151+h, 59, 151, 59) + "c " + at(9, 59) + "l " + at(9-h, 59, 1, 51+h, 1, 51) + "c " +
		at(1, 9) + "l " + at(1, 9-h, 9-h, 1, 9, 1) + "c h B"
	return written(
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 400]/Annots[4 0 R]/Resources<<>>>>",
		"<</Type/Annot/Subtype/FreeText/F 4/Rect[100 200 260 260]/NM(a)/DA(/Helv 12 Tf 0 g)/Contents()/AP<</N 5 0 R>>>>",
		stream("/Type/XObject/Subtype/Form/BBox["+area+"]/Resources<<>>", before+frame),
	)
}

func TestAnotherAppsBoxWithARoundedOrOddFrameCanBeChanged(t *testing.T) {
	t.Run("rounded keeps its shape", func(t *testing.T) {
		st := saveStore(t)
		for name, data := range map[string][]byte{
			"in points":         plainFrame("0 0 160 60", "", 1),
			"in a smaller unit": plainFrame("0 0 160 60", ".1 0 0 .1 0 0 cm ", 10),
			"in a larger area":  plainFrame("0 0 1600 600", "", 10),
		} {
			t.Run(name, func(t *testing.T) {
				s := openEditing(t, st, data, "")
				before := pagePicture(t, st, s, 0)
				edit(t, s, `{"type":"annot.update","id":"P0a0","move":[10,20]}`)
				edit(t, s, `{"type":"annot.update","id":"P0a0","color":"#800000"}`)
				assert.NotZero(t, differentColors(before, pagePicture(t, st, s, 0)))
				edit(t, s, `{"type":"annot.update","id":"P0a0","move":[-10,-20]}`)
				assert.Zero(t, differentColors(before, pagePicture(t, st, s, 0)))
				s = reopened(t, st, save(t, s, SaveOptions{}).Path)
				assert.Zero(t, differentColors(before, pagePicture(t, st, s, 0)), "saved")
				got := firstAnnot(t, st, s)
				assert.InDeltaSlice(t, []float64{2, 8}, []float64{*got.Border, *got.Radius}, 0.02)
			})
		}
	})
	t.Run("odd frame", func(t *testing.T) {
		huge := "1" + strings.Repeat("0", 30) + ".0" // PDFium reads one without a point as 0
		for name, data := range map[string][]byte{
			"a radius of 20000": plainFrame("0 0 160 60", "", 2500),
			"no end":            plainFrame("0 0 160 60", huge+" 0 0 "+huge+" 0 0 cm ", 1e6),
			"a line of no end":  plainFrame("0 0 160 60", huge+" w 1 1 158 58 re S ", 1),
			"no size":           plainFrame("0 0 160 60", "0 0 0 0 0 0 cm ", 1),
			"too many dashes":   plainFrame("0 0 160 60", "[1 2 3 4 5 6 7 8 9] 0 d ", 1),
			"negative dashes":   plainFrame("0 0 160 60", "[-3 5] 0 d ", 1),
			"empty dashes":      plainFrame("0 0 160 60", "[0 0] 0 d ", 1),
			"only gaps":         plainFrame("0 0 160 60", "[0 3] 0 d ", 1),
			"tiny dashes":       plainFrame("0 0 160 60", "[0.001 0.001] 0 d ", 1),
			"endless dashes":    plainFrame("0 0 160 60", "["+huge+" 1] 0 d ", 1),
			"tiny area":         plainFrame("0 0 0.0001 0.0001", "", 1),
			"endless area":      plainFrame("0 0 "+huge+" "+huge, "", 1),
		} {
			t.Run(name, func(t *testing.T) {
				st := saveStore(t)
				s := openEditing(t, st, data, "")
				got := firstAnnot(t, st, s)
				assert.LessOrEqual(t, *got.Radius, 30.0)
				assert.LessOrEqual(t, *got.Border, 60.0)
				assert.Nil(t, stored(t, s).Dash)
				for _, change := range []string{`"move":[5,5]`, `"rect":[20,20,100,40]`, `"color":"#800000"`, `"text":"a"`, `"fill":"#ffffff"`, `"radius":4`, `"border":1`} {
					edit(t, s, `{"type":"annot.update","id":"P0a0",`+change+`}`)
				}
				reopened(t, st, save(t, s, SaveOptions{}).Path)
			})
		}
	})
}

// stored is the first text box as it is kept, in the units of the file.
func stored(t *testing.T, s *Session) doc.Annot {
	t.Helper()
	page := s.Snapshot().State.Pages[0]
	file, err := s.filePage(t.Context(), engine.Interactive, page)
	require.NoError(t, err)
	for _, a := range page.Annots(file.annots) {
		if a.Kind == doc.TextBox {
			return a
		}
	}
	require.Fail(t, "no text box")
	return doc.Annot{}
}

// boxOf has a text box of another app on a page of 400 by 400.
func boxOf(page, entries, form, drawing string) []byte {
	return written(
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 400]"+page+"/Annots[4 0 R]/Resources<<>>>>",
		"<</Type/Annot/Subtype/FreeText/F 4/NM(a)/C[1 1 0]/DA(/Helv 12 Tf 0 g)/Contents(Look here)/AP<</N 5 0 R>>"+entries+">>",
		stream("/Type/XObject/Subtype/Form"+form+"/Resources<</Font<</Helv 6 0 R>>>>", "1 1 0 rg 0 0 1 RG "+drawing),
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
	)
}

func TestDashesCalloutsAndScaledFramesOfOtherAppsStay(t *testing.T) {
	const (
		text     = " 0 g BT /Helv 12 Tf 5 40 Td (Look here) Tj ET"
		half     = " 0 g BT /Helv 6 Tf 2 20 Td (Look here) Tj ET"
		callout  = "/IT/FreeTextCallout/CL[42 152 70 230 100 230]/LE/OpenArrow/RD[60 50 0 0]"
		inside   = " 0 g BT /Helv 12 Tf 65 90 Td (Look here) Tj ET"
		pointing = "2 w 2 2 m 30 80 l 60 80 l S 8 2 m 2 2 l 2 8 l S "
	)
	upright, turned := [4]float64{100, 140, 160, 60}, [4]float64{200, 100, 160, 60}
	st := saveStore(t)
	for name, file := range map[string]struct {
		data []byte
		area [4]float64  // x, y, width, height on the page
		dash []float64   // nil for a plain line
		tip  *[2]float64 // on the page
	}{
		"dashed":      {boxOf("", "/Rect[100 200 260 260]", "/BBox[0 0 160 60]", "2 w [6 3] 0 d 1 1 158 58 re B"+text), upright, []float64{6, 3}, nil},
		"one length":  {boxOf("", "/Rect[100 200 260 260]", "/BBox[0 0 160 60]", "2 w [6] 0 d 1 1 158 58 re B"+text), upright, []float64{6}, nil},
		"half size":   {boxOf("", "/Rect[100 200 260 260]", "/BBox[0 0 80 30]", "1 w [3 1.5] 0 d .5 .5 79 29 re B"+half), upright, []float64{6, 3}, nil},
		"double size": {boxOf("", "/Rect[100 200 260 260]", "/BBox[0 0 320 120]", "4 w [12 6] 0 d 2 2 316 116 re B"+text), upright, []float64{6, 3}, nil},
		"turned": {boxOf("/Rotate 90", "/Rect[100 200 160 360]", "/BBox[0 0 80 30]/Matrix[0 1 -1 0 0 0]", "1 w [3 1.5] 0 d .5 .5 79 29 re B"+half),
			turned, []float64{6, 3}, nil},
		"callout": {boxOf("", "/Rect[40 150 260 260]"+callout, "/BBox[0 0 220 110]", pointing+"61 51 158 58 re B"+inside), upright, nil, &[2]float64{42, 248}},
		"callout, background and border apart": {boxOf("", "/Rect[40 150 260 260]"+callout, "/BBox[0 0 220 110]", "60 50 160 60 re f "+pointing+"61 51 158 58 re S"+inside),
			upright, nil, &[2]float64{42, 248}},
		"callout, room around": {boxOf("", "/Rect[36 146 264 264]"+callout, "/BBox[36 146 264 264]", "2 w 42 152 m 70 230 l 100 230 l S 101 201 158 58 re B 0 g BT /Helv 12 Tf 105 240 Td (Look here) Tj ET"),
			upright, nil, &[2]float64{42, 248}},
		"callout, room around, at zero": {boxOf("", "/Rect[36 146 264 264]"+callout, "/BBox[0 0 228 118]", "1 0 0 1 4 4 cm "+pointing+"61 51 158 58 re B"+inside),
			upright, nil, &[2]float64{42, 248}},
		"callout, one path": {boxOf("", "/Rect[40 150 260 260]"+callout, "/BBox[0 0 220 110]", "2 w 61 51 158 58 re 2 2 m 30 80 l 60 80 l B"+inside),
			upright, nil, &[2]float64{42, 248}},
		"callout, double size": {boxOf("", "/Rect[40 150 260 260]"+callout, "/BBox[0 0 440 220]", "2 0 0 2 0 0 cm "+pointing+"[6 3] 0 d 61 51 158 58 re B"+inside),
			upright, []float64{6, 3}, &[2]float64{42, 248}},
		"callout, turned": {boxOf("/Rotate 90", "/Rect[100 140 210 360]"+callout, "/BBox[0 0 220 110]/Matrix[0 1 -1 0 0 0]", pointing+"61 51 158 58 re B"+inside),
			turned, nil, &[2]float64{142, 208}},
	} {
		t.Run(name, func(t *testing.T) {
			s := openEditing(t, st, file.data, "")
			area := file.area
			check := func(what string) {
				t.Helper()
				got, kept := firstAnnot(t, st, s), stored(t, s)
				assert.Equal(t, []string{"#ffff00", "#0000ff"}, []string{*got.Fill, *got.BorderColor}, what)
				assert.InDelta(t, 2, *got.Border, 0.001, what)
				outer := *got.Padding + *got.Border/2
				assert.InDeltaSlice(t, area[:], []float64{got.Rect[0] - outer, got.Rect[1] - outer, got.Rect[2] + 2*outer, got.Rect[3] + 2*outer}, 0.02, what)
				assert.Equal(t, file.dash, kept.Dash, what)
				if len(file.dash) == 1 {
					assert.Equal(t, []float64{file.dash[0], file.dash[0]}, got.Dash, what)
				} else {
					assert.Equal(t, file.dash, got.Dash, what)
				}
				require.Equal(t, file.tip != nil, kept.Tip != nil, what)
				if file.tip != nil {
					x, y := kept.Tip[0], 400-kept.Tip[1]
					if strings.Contains(name, "turned") {
						x, y = kept.Tip[1], kept.Tip[0]
					}
					assert.InDeltaSlice(t, file.tip[:], []float64{x, y}, 0.02, what)
				}
			}
			check("as another app wrote it")
			for round := range 3 {
				what := fmt.Sprintf("round %d", round+1)
				edit(t, s, `{"type":"annot.update","id":"P0a0","move":[10,20]}`)
				edit(t, s, fmt.Sprintf(`{"type":"annot.update","id":"P0a0","color":"#%02x0000"}`, 0x80+round))
				area[0], area[1] = area[0]+10, area[1]+20
				check(what)
				path := save(t, s, SaveOptions{}).Path
				picture := inPoppler(t, path)
				at := func(x, y float64) [3]uint32 {
					r, g, b, _ := picture.At(int(x), int(y)).RGBA()
					return [3]uint32{r >> 8, g >> 8, b >> 8}
				}
				line, back, paper := [3]uint32{0, 0, 255}, [3]uint32{255, 255, 0}, [3]uint32{255, 255, 255}
				right, bottom := area[0]+area[2], area[1]+area[3]
				assert.Equal(t, [][3]uint32{back, back}, [][3]uint32{at(area[0]+3, area[1]+3), at(right-4, bottom-4)}, what)
				assert.Equal(t, [][3]uint32{paper, paper, paper}, [][3]uint32{at(right+1.5, bottom-10), at(right-30, area[1]-1.5), at(right-30, bottom+1.5)}, what)
				full := 0
				for x := area[0] + 5; x < right-5; x++ {
					if c := at(x, area[1]+0.5); c == line {
						full++
					}
				}
				if file.dash == nil {
					assert.Equal(t, 150, full, "%s: a plain line", what)
				} else {
					assert.InDelta(t, 85, full, 25, "%s: a dashed line", what)
				}
				if file.tip != nil {
					// It leads to its knee first.
					knee := [2]float64{70, 170}
					if strings.Contains(name, "turned") {
						knee = [2]float64{170, 130} // its /CL lies outside of /Rect, so the drawing counts
					}
					x, y := (file.tip[0]+knee[0])/2, (file.tip[1]+knee[1])/2
					dark := false
					for dy := -2.0; dy <= 2; dy++ {
						c := at(x, y+dy)
						dark = dark || c[2] > 200 && c[0] < 100
					}
					assert.True(t, dark, "%s: a line to the tip", what)
				}
				s = reopened(t, st, path)
				check(what + ", reopened")
			}
		})
	}
}

func TestATipUnderItsBoxIsKept(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, boxOf("", "/Rect[40 150 260 260]/CL[42 152 100 230]", "/BBox[0 0 220 110]", "2 w 2 2 m 60 80 l S 61 51 158 58 re B"), "")
	before := inked(t, copyOf(t, s.Snapshot().Path), 0, 40, 200, 60, 50)
	require.NotZero(t, before)
	edit(t, s, `{"type":"annot.update","id":"P0a0","move":[-80,80]}`)
	s = reopened(t, st, save(t, s, SaveOptions{}).Path)
	assert.InDeltaSlice(t, []float64{42, 152}, stored(t, s).Tip[:], 0.01)
	edit(t, s, `{"type":"annot.update","id":"P0a0","border":0}`)
	s = reopened(t, st, save(t, s, SaveOptions{}).Path)
	edit(t, s, `{"type":"annot.update","id":"P0a0","move":[80,-80],"border":2}`)
	s = reopened(t, st, save(t, s, SaveOptions{}).Path)
	assert.InDeltaSlice(t, []float64{42, 152}, stored(t, s).Tip[:], 0.01)
	assert.InDelta(t, before, inked(t, save(t, s, SaveOptions{}).Path, 0, 40, 200, 60, 50), 40)
}

func TestDashesAndCalloutsComeBackAfterACrash(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openEditing(t, st, boxOf("", "/Rect[40 150 260 260]/CL[42 152 100 230]", "/BBox[0 0 220 110]", "2 w 2 2 m 60 80 l S [6 3] 0 d 61 51 158 58 re B"), "")
	edit(t, s, `{"type":"annot.update","id":"P0a0","move":[10,20]}`)
	want, picture := stored(t, s), pagePicture(t, st, s, 0)
	require.Equal(t, []float64{6, 3}, want.Dash)
	require.NotNil(t, want.Tip)
	s, _ = cameBack(t, st, root)
	assert.Equal(t, want, stored(t, s))
	assert.Zero(t, differentColors(picture, pagePicture(t, s.store, s, 0)))
}

func drawnInk(rect, strokes, area, drawing string) []byte {
	return written(
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 400]/Annots[4 0 R]/Resources<<>>>>",
		"<</Type/Annot/Subtype/Ink/F 4/Rect"+rect+"/InkList["+strokes+"]/BS<</W 2>>/C[1 0 0]/AP<</N 5 0 R>>>>",
		stream("/Type/XObject/Subtype/Form/BBox"+area, "1 0 0 RG "+drawing),
	)
}

// Unless it is certain that a drawing is enlarged, its width is the one it was written with.
func TestTheWidthOfADrawingOfAnotherAppIsNotGuessed(t *testing.T) {
	st := saveStore(t)
	const rect, corner = "[100 100 300 300]", "190 190 m 200 215 l 205 190 l S"
	var strokes, lines strings.Builder
	for i := range 3000 {
		x, y := 110+i%180, 110+9*(i/180)
		fmt.Fprintf(&strokes, "[%d %d %d %d]", x, y, x, y+5)
		fmt.Fprintf(&lines, "%d %d m %d %d l S ", x, y, x, y+5)
	}
	for name, file := range map[string]struct {
		area, strokes, drawing string // the area is Rect unless given
		want                   float64
	}{
		"many strokes":           {"", strokes.String(), "2 w " + lines.String(), 2},
		"sharp corner":           {"", "[190 190 200 215 205 190]", "10 w " + corner, 10},
		"sharp corner, round":    {"", "[190 190 200 215 205 190]", "10 w 1 J 1 j " + corner, 10},
		"smooth curve":           {"", "[120 200 160 240 200 200]", "2 w 120 200 m 120 280 200 280 200 200 c S", 2},
		"smooth curve, at 0":     {"[0 0 200 200]", "[120 200 160 240 200 200]", "2 w 20 100 m 20 180 100 180 100 100 c S", 2},
		"dot":                    {"", "[200 200 200.5 200]", "8 w 1 J 200 200 m 201 200 l S", 8},
		"dot, at 0":              {"[0 0 200 200]", "[200 200 200.5 200]", "8 w 1 J 100 100 m 101 100 l S", 8},
		"a stroke isn't drawn":   {"", "[120 200 280 200][120 280 280 280]", "2 w 120 200 m 280 200 l S", 2},
		"the longer isn't, at 0": {"[0 0 200 200]", "[120 200 160 200][120 200 280 200]", "2 w 20 100 m 60 100 l S", 2},
		"a clip of its own":      {"[0 0 200 200]", "[120 200 280 200]", "10 90 100 20 re W n 2 w 20 100 m 180 100 l S", 2},
		"half size, turned":      {"[0 0 100 100]", "[120 200 280 200 280 280]", "2 w 50 10 m 50 90 l 10 90 l S", 4},
		"double size":            {"[0 0 400 400]", "[120 200 280 200 280 280]", "8 w 40 200 m 360 200 l 360 360 l S", 4},
	} {
		t.Run(name, func(t *testing.T) {
			area := file.area
			if area == "" {
				area = rect
			}
			s := openEditing(t, st, drawnInk(rect, file.strokes, area, file.drawing), "")
			assert.InDelta(t, file.want, pageOne(t, s)[0].Width, 0.05)
		})
	}
}

func TestACalloutWithoutABorderKeepsItsLine(t *testing.T) {
	st := saveStore(t)
	for name, file := range map[string]struct {
		drawing string
		fill    string
	}{
		"background":        {"60 50 160 60 re f 1 0 0 RG 2 2 m 60 80 l S", "#ffff00"},
		"line first":        {"1 0 0 RG 2 2 m 60 80 l S 60 50 160 60 re f", "#ffff00"},
		"no border, bigger": {"60 50 160 60 re f 1 0 0 RG 2 2 m 30 100 l 215 105 l S", "#ffff00"},
	} {
		t.Run(name, func(t *testing.T) {
			s := openEditing(t, st, boxOf("", "/Rect[40 150 260 260]/CL[42 152 100 230]", "/BBox[0 0 220 110]", file.drawing), "")
			for round := range 3 {
				got := firstAnnot(t, st, s)
				assert.Equal(t, []any{file.fill, 0.0, "#ff0000"}, []any{*got.Fill, *got.Border, *got.BorderColor}, "round %d", round)
				require.NotEmpty(t, got.Callout, "round %d", round)
				assert.InDeltaSlice(t, []float64{42, 248}, got.Callout[:2], 0.02)
				edit(t, s, fmt.Sprintf(`{"type":"annot.update","id":"P0a0","color":"#%02x0000"}`, 0x80+round))
				path := save(t, s, SaveOptions{}).Path
				assert.Greater(t, inked(t, path, 0, 45, 175, 50, 70), 40, "round %d", round)
				s = reopened(t, st, path)
			}
		})
	}
}

// The interface covers the old line while the box is dragged.
func TestACalloutTellsHowItsLineIsDrawn(t *testing.T) {
	s := openEditing(t, saveStore(t), boxOf("/Rotate 90", "/Rect[40 150 260 260]/CL[42 152 70 230 100 230]", "/BBox[0 0 220 110]",
		"2 w 60 80 m 30 80 l 2 2 l S 61 51 158 58 re B 0 g BT 0 12 -12 0 110 60 Tm /Helv 1 Tf (a) Tj ET"), "")
	got := pageOne(t, s)[0]
	assert.InDeltaSlice(t, []float64{152, 42, 230, 70, 230, 100}, got.Drawn, 0.02)
	assert.InDeltaSlice(t, []float64{152, 42, 230, 70}, got.Callout, 0.02, "the tip and the knee")
	edit(t, s, `{"type":"annot.update","id":"P0a0","move":[5,0]}`)
	got = pageOne(t, s)[0]
	assert.Empty(t, got.Drawn, "it is drawn here now")
	assert.InDeltaSlice(t, []float64{152, 42, 230, 70}, got.Callout, 0.02)
}

func TestAnEnlargedDrawingOfAnotherAppKeepsItsWidth(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, drawnInk("[100 200 300 300]", "[120 250 280 250]", "[0 0 100 50]", "2 w 10 25 m 90 25 l S"), "")
	before := pageOne(t, s)[0]
	assert.InDelta(t, 4, before.Width, 0.001)
	was := inked(t, copyOf(t, s.Snapshot().Path), 0, 150, 130, 100, 40)
	require.Equal(t, 400, was)
	edit(t, s, `{"type":"annot.update","id":"P0a0","move":[10,0]}`)
	path := save(t, s, SaveOptions{}).Path
	assert.Equal(t, was, inked(t, path, 0, 150, 130, 100, 40))
	assert.InDelta(t, 4, pageOne(t, reopened(t, st, path))[0].Width, 0.001)
}

// start and end are in the direction the lines follow each other. The page is 400 by 400.
func alongText(a Annot) (start, end, width float64) {
	left, top, right, bottom := a.Rect[0], a.Rect[1], a.Rect[0]+a.Rect[2], a.Rect[1]+a.Rect[3]
	switch *a.Turns {
	case 1:
		return 400 - right, 400 - left, bottom - top
	case 2:
		return 400 - bottom, 400 - top, right - left
	case 3:
		return left, right, bottom - top
	}
	return top, bottom, right - left
}

func placed(turns int, start, height, width float64) string {
	box := [][4]float64{
		{100, start, width, height}, {400 - start - height, 100, height, width},
		{100, 400 - start - height, width, height}, {start, 100, height, width},
	}[turns]
	return fmt.Sprintf("[%f,%f,%f,%f]", box[0], box[1], box[2], box[3])
}

// The page is turned by its file and then turned further here, after a text box is there.
func everyTurn(t *testing.T, test func(t *testing.T, st *Store, s *Session, id string, turns int)) {
	st := saveStore(t)
	for _, file := range []int{0, 90, 180, 270} {
		for turns := range 4 {
			t.Run(fmt.Sprintf("%d and %d", file, 90*turns), func(t *testing.T) {
				s := openEditing(t, st, overlapping(fmt.Sprintf("/Rotate %d", file)), "")
				edit(t, s, `{"type":"annot.delete","ids":["P0a0"]}`)
				edit(t, s, `{"type":"annot.add","annots":[{"page":"P0","kind":"textbox","color":"#000000","fontSize":14,"text":"one line","rect":[100,100,150,2]}]}`)
				added := lastAnnot(t, s)
				assert.Equal(t, 0, *added.Turns)
				assert.InDeltaSlice(t, []float64{100, 100, 150, textHeight(t, "one line", 14, 150)}, added.Rect[:], 0.001, "a new box has room for its text")
				if turns > 0 {
					edit(t, s, fmt.Sprintf(`{"type":"pages.rotate","pages":["P0"],"by":%d}`, 90*turns))
				}
				test(t, st, s, added.ID, turns)
			})
		}
	}
}

func lastAnnot(t *testing.T, s *Session) Annot {
	t.Helper()
	annots := pageOne(t, s)
	return annots[len(annots)-1]
}

func textHeight(t *testing.T, text string, size, width float64) float64 {
	t.Helper()
	laidOut, err := typeset.Layout(text, size, width)
	require.NoError(t, err)
	return laidOut.Height
}

func TestATextBoxSaysHowItsTextIsTurned(t *testing.T) {
	everyTurn(t, func(t *testing.T, st *Store, s *Session, _ string, turns int) {
		box := lastAnnot(t, s)
		assert.Equal(t, turns, *box.Turns)
		stamp := firstAnnot(t, st, s)
		require.NotEqual(t, doc.TextBox, stamp.Kind)
		assert.Nil(t, stamp.Turns)

		picture := pagePicture(t, st, s, 0)
		s = reopened(t, st, save(t, s, SaveOptions{}).Path)
		saved := lastAnnot(t, s)
		assert.Equal(t, turns, *saved.Turns, "saved")
		assert.InDeltaSlice(t, box.Rect[:], saved.Rect[:], 0.01, "saved")
		edit(t, s, `{"type":"annot.update","id":"`+saved.ID+`","move":[5,0]}`)
		edit(t, s, `{"type":"annot.update","id":"`+saved.ID+`","move":[-5,0]}`)
		assert.Zero(t, differentColors(picture, pagePicture(t, st, s, 0)), "drawn anew after saving")
	})
}

func TestATextBoxIsNeverLowerThanItsText(t *testing.T) {
	const long = "a much longer text that needs several lines"
	everyTurn(t, func(t *testing.T, _ *Store, s *Session, id string, turns int) {
		update := func(fields string) {
			t.Helper()
			edit(t, s, `{"type":"annot.update","id":"`+id+`",`+fields+`}`)
		}
		check := func(start, height, width float64, what string) {
			t.Helper()
			from, to, line := alongText(lastAnnot(t, s))
			assert.InDeltaSlice(t, []float64{start, start + height, width}, []float64{from, to, line}, 0.001, what)
		}
		before := lastAnnot(t, s)
		update(`"text":"` + long + `"`)
		check(100, textHeight(t, long, 14, 150), 150, "a longer text")
		_, err := s.Undo(s.Snapshot().Rev)
		require.NoError(t, err)
		assert.Equal(t, before, lastAnnot(t, s), "undone")
		_, err = s.Redo(s.Snapshot().Rev)
		require.NoError(t, err)
		check(100, textHeight(t, long, 14, 150), 150, "redone")

		update(`"rect":` + placed(turns, 50, 3, 60))
		check(50, textHeight(t, long, 14, 60), 60, "narrower")
		update(`"rect":` + placed(turns, 50, 300, 60))
		check(50, 300, 60, "room to spare stays")
		update(`"text":"one line"`)
		check(50, 300, 60, "also with less text")
		update(`"rect":` + placed(turns, 50, 3, 60) + `,"text":"` + long + `"`)
		update(`"fontSize":20`)
		check(50, textHeight(t, long, 20, 60), 60, "larger letters")

		height := textHeight(t, long, 20, 60)
		update(`"rect":` + placed(turns, 390, 10, 60))
		check(400-height, height, 60, "back onto the page")
		update(`"rect":` + placed(turns, 390, 30, 60))
		check(420-height, height, 60, "no further back than it was")
	})
}

func TestATextBoxOfAnotherAppGrowsOnlyWithItsTextOrSize(t *testing.T) {
	st := saveStore(t)
	low := bytes.Replace(overlapping(""), []byte("[100 100 200 200]"), []byte("[100 190 200 200]"), 1)
	s := openEditing(t, st, low, "")
	want := firstAnnot(t, st, s).Rect
	want[0] += 10
	for _, fields := range []string{`"move":[10,0]`, `"color":"#800000"`, `"fill":"#ffffff"`, `"text":"XXXXX"`} {
		edit(t, s, `{"type":"annot.update","id":"P0a0",`+fields+`}`)
		got := firstAnnot(t, st, s)
		assert.InDeltaSlice(t, want[:], got.Rect[:], 0.001, fields)
	}
	edit(t, s, `{"type":"annot.update","id":"P0a0","text":"XX"}`)
	got := firstAnnot(t, st, s)
	want[3] = textHeight(t, "XX", 60, want[2])
	assert.Greater(t, want[3], 50.0)
	assert.InDeltaSlice(t, want[:], got.Rect[:], 0.001)
}

// Text boxes of other apps don't say how their text is turned.
func TestATextBoxWithoutADirectionKeepsItWhenItsPageIsTurned(t *testing.T) {
	st := saveStore(t)
	own := openEditing(t, st, overlapping("/Rotate 90"), "")
	edit(t, own, `{"type":"annot.delete","ids":["P0a0","P0a1"]}`)
	edit(t, own, `{"type":"annot.add","annots":[{"page":"P0","kind":"textbox","color":"#000000","fontSize":14,"text":"a line without a direction","rect":[60,60,200,20],"border":1}]}`)
	undirected := bytes.ReplaceAll(contents(t, save(t, own, SaveOptions{}).Path), []byte(engine.UprightKey), []byte("DuxPDFNothing"))
	require.Len(t, "DuxPDFNothing", len(engine.UprightKey))
	unusable := bytes.ReplaceAll(undirected, []byte("DuxPDFNothing(1)"), []byte(engine.UprightKey+"(7)"))
	require.NotEqual(t, undirected, unusable)
	upright := framed("", "[100 200 260 220]", "", 160, 20)
	for name, data := range map[string][]byte{
		"another app":              upright,
		"another app, turned page": framed("/Rotate 90", "[100 200 160 360]", "/Matrix[0 1 -1 0 0 0]", 160, 60),
		"another app, in the list": inList(upright),
		"without a direction":      undirected,
		"an unusable direction":    unusable,
	} {
		for _, turns := range []int{1, 2, 3} {
			for _, other := range []string{"", `{"type":"annot.add","annots":[{"page":"P0","kind":"note","color":"#00ff00","rect":[5,5,20,20]}]}`} {
				t.Run(fmt.Sprintf("%s, %d, touched %v", name, 90*turns, other != ""), func(t *testing.T) {
					const recolor = `{"type":"annot.update","id":"P0a0","color":"#800000"}`
					s := openEditing(t, st, data, "")
					if other != "" {
						edit(t, s, other)
					}
					edit(t, s, fmt.Sprintf(`{"type":"pages.rotate","pages":["P0"],"by":%d}`, 90*turns))
					path := save(t, s, SaveOptions{}).Path
					edit(t, s, recolor)
					want, picture := firstBox(t, s), pagePicture(t, st, s, 0)

					s = reopened(t, st, path)
					assert.Equal(t, turns, *firstBox(t, s).Turns)
					edit(t, s, recolor)
					assert.Zero(t, differentColors(picture, pagePicture(t, st, s, 0)), "drawn anew")
					s = reopened(t, st, save(t, s, SaveOptions{}).Path)
					got := firstBox(t, s)
					assert.Equal(t, turns, *got.Turns, "added to the file")
					assert.InDeltaSlice(t, want.Rect[:], got.Rect[:], 0.01)
					assert.Zero(t, differentColors(picture, pagePicture(t, st, s, 0)), "added to the file")
				})
			}
		}
	}
}

// The box of framed moves from an object of its own into the page's list.
func inList(file []byte) []byte {
	return written(
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 400]/Annots["+object(file, 4)+"]/Resources<<>>>>",
		"null",
		object(file, 5), object(file, 6),
	)
}

func object(file []byte, number int) string {
	_, rest, _ := bytes.Cut(file, fmt.Appendf(nil, "\n%d 0 obj\n", number))
	found, _, _ := bytes.Cut(rest, []byte("\nendobj"))
	return string(found)
}

func firstBox(t *testing.T, s *Session) Annot {
	t.Helper()
	for _, a := range pageOne(t, s) {
		if a.Kind == doc.TextBox {
			return a
		}
	}
	require.Fail(t, "no text box")
	return Annot{}
}
