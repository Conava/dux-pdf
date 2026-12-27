package redact

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func TestDrawingsAreCutAtTheAreas(t *testing.T) {
	shareEngine(t)
	area := [4]float64{150, 100, 250, 160}
	const (
		wave   = "90 110 m 120 300 180 -60 201.37 131.43 c 230 200 260 80 320 130 c "
		star   = "200 60 m 230 200 l 130 100.5 l 240 111.11 l 160 190 l h "
		ring   = "100 80 m 300 80 l 300 180 l 100 180 l h 170 90 m 170 140 l 270 140 l 270 90 l h "
		letter = "160 110 m 160 150 l 180 150 l 180 110 l 173.21 110 l 173.21 130.5 l 166 130 l 166 110 l h "
	)
	for name, test := range map[string]struct {
		content string
		kept    bool // what is in the area follows from what is outside
	}{
		"line":                       {"5 w 100 120 m 200 125 l S", false},
		"line from the inside":       {"5 w 200 125 m 100 120 l S", false},
		"line in both directions":    {"3 w 100 120 m 240 125 l 100 140 l 200 90 l S", false},
		"curve":                      {"2 w " + wave + "S", false},
		"closed curve":               {"2 w " + wave + "s", false},
		"frame that starts outside":  {"4 w 120 80 60 60 re S", false},
		"frame that starts inside":   {"4 w 160 110 60 80 re S", false},
		"dashes":                     {"4 w [10 6] 3 d 100 120 m 200 140 l 300 125 l S", false},
		"dot":                        {"9 w 1 J 200 130 m 200 130 l S 0 0 0 RG 260 130 m h S", false},
		"bent lines of another size": {"q .1 0 0 .2 0 0 cm 30 w 1000 600 m 1800 700 l 2030 641.7 l 2900 610 l S Q", false},
		"filled curve":               {wave + "f", false},
		"filled star":                {star + "f", false},
		"star with a hole":           {star + "f*", false},
		"ring":                       {ring + "f", false},
		"ring with even and odd":     {ring + "f*", false},
		"filled and with a line":     {"1 .5 0 RG 3 w " + star + "B*", false},
		"closed and filled":          {"3 w 120 90 m 170 150 l 220 90 l b", false},
		"letter":                     {letter + "f", false},
		"letters in one path":        {letter + "100 110 20 40 re 300 110 20 40 re f", false},
		"box at an angle":            {"q .8 .6 -.6 .8 60 -60 cm 200 60 50 40 re f Q", false},
		"slanted square":             {"q 1 .2 .3 1 0 0 cm 100 80 80 50 re f Q", false},
		"letters to clip with":       {"q " + letter + star + "W n 1 0 0 rg 0 0 600 400 re f Q", false},
		"clip that ends in the area": {"q " + letter + "W n 1 0 0 rg 0 0 600 400 re f Q", false},
		"box to clip with":           {"q 120 80 60 60 re W n 1 0 0 rg 0 0 160 400 re f Q", true},
		"filled and clipped":         {"q " + star + "W* f 1 0 0 rg 100 60 50 60 re f Q", false},
		"lines through it":           {"5 w 100 120 m 300 125 l 130 90 l [4 2] 0 d 200 90 m 210 190 l S", true},
		"row of a table":             {".8 g 50 110 400 20 re f 1 0 0 rg 50 110 400 1 re f", true},
		"end of a row":               {".8 g 50 110 150 20 re f", false},
		"corner of a table":          {".5 g 200 120 100 100 re f*", false},
		"see-through box":            {"/G gs .5 g 200 120 100 100 re f", false},
		"background":                 {".8 g 0 0 600 400 re f", true},
		"clip around it":             {"q 10 10 m 590 10 l 300 390 l h W n .7 g 0 0 600 400 re f Q", true},
	} {
		t.Run(name, func(t *testing.T) {
			s := plain(test.content)
			s.resources += "/ExtGState<</G<</ca .5>>>>"
			file := s.file()
			// A curve in two parts is drawn with other steps, which moves its edge a little.
			out, _ := checkUpTo(t, 40, file, "", Box(area[0], area[1], area[2], area[3]))
			inside := [4]float64{area[0] + 3, area[1] + 3, area[2] - 3, area[3] - 3}
			before, after := colors(drawn(t, file, 2), 2, inside), colors(drawn(t, out, 2), 2, inside)
			if test.kept {
				assert.Equal(t, before, after)
			} else {
				assert.NotEqual(t, before, after)
				assert.Len(t, after, 1, "nothing can be seen in the area")
				for _, number := range []string{"131.43", "173.21", "130.5", "641.7", "111.11"} {
					assert.NotContains(t, everything(t, out), number)
				}
			}
		})
	}
}

func TestADrawingThatIsNeverPaintedGoes(t *testing.T) {
	result, err := openFile(t, plain("160.77 131 m 200 150 l n 1 2 m 3 4 l S").file(), 1).strip(t, smith)
	require.NoError(t, err)
	assert.Equal(t, "q\n1 2 m\n3 4 l\nS\nQ\n", string(result.Content))
}

func TestADrawingInSlantedAreasIsCut(t *testing.T) {
	shareEngine(t)
	file := plain("2 w 100 100 m 150 160 l 200 100 l 250 160 l 300 100 l S .5 g 120 200 100 60 re f").file()
	areas := []Area{{135, 150, 160, 145, 140, 170, 165, 175}, {200, 250, 230, 240, 210, 280, 240, 270}}
	result, err := openFile(t, file, 1).strip(t, areas...)
	require.NoError(t, err)
	out := openFile(t, file, 1).with(t, result)
	before, after := drawn(t, file, 2), drawn(t, out, 2)
	for i := 0; i < len(before); i += 4 {
		if before[i] == 255 && after[i] == 255 {
			continue
		}
		at := point{(float64(i/4%1200) + 0.5) / 2, 400 - (float64(i/4800)+0.5)/2}
		inside, near := false, false
		for _, area := range areas {
			m, _ := newMark(area)
			inside = inside || m.shrunk(2).has(at)
			near = near || m.shrunk(-1).has(at)
		}
		if inside && after[i] != 255 || !near && max(before[i], after[i])-min(before[i], after[i]) > 24 {
			require.Fail(t, "wrong", "%v: %d and then %d", at, before[i], after[i])
		}
	}
}

// A page that is one drawing, with many areas.
func TestManyAreasOnALargeDrawingEndInTime(t *testing.T) {
	pdftest.TooSlowWithRace(t)
	content := []byte("0 0 m ")
	for i := range 200_000 {
		content = append(appendNumber(append(appendNumber(content, float64(i%600), 0), ' '), float64(i*7%400), 0), " l "...)
	}
	var areas []Area
	for i := range 5000 {
		areas = append(areas, Box(float64(i%600), float64(i%400), float64(i%600+5), float64(i%400+5)))
	}
	assert.Contains(t, refused(t, plain(string(content)+"S"), areas...), "too much")
}
