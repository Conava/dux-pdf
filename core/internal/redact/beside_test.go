package redact

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Letters are 6 wide here, a word starts at 100, and the area is from 196 to 209.
func stretchesOf(word string) (list [][2]float64) {
	at := 100.0
	for part := range strings.SplitSeq(word, "-") {
		wide := 6 * float64(len(part))
		list = append(list, [2]float64{at, wide})
		at += wide
	}
	return list
}

func besideWord(word string, draw func(at, wide float64) string) sheet {
	out := "BT /F2 10 Tf 40 200 Td (Name: ) Tj 60 0 Td (" + strings.ReplaceAll(word, "-", "") + ") Tj ET "
	for _, s := range stretchesOf(word) {
		out += draw(s[0], s[1]) + "\n"
	}
	return plain(out + "BT /F2 10 Tf 300 200 Td (behind) Tj ET")
}

const dot = "%g 193 m %[1]g 194 l %g 194 l %[2]g 193 l h f*"

// Some programs draw something for each syllable or letter below the area or above it.
func TestDrawingsNextToAWordDoNotTellWhereItsLettersWere(t *testing.T) {
	below := func(at, wide float64) string {
		return fmt.Sprintf("q 1 0 0 1 %g 194 cm []0 d 0 J .4 w 0 0 m %g 0 l S Q", at-0.2, wide+0.5)
	}
	for name, draw := range map[string]func(at, wide float64) string{
		"lines":      below,
		"thin boxes": func(at, wide float64) string { return fmt.Sprintf("%g 193 %g .5 re f", at, wide) },
		"lines with gaps": func(at, wide float64) string {
			return fmt.Sprintf("%g 193 m %g 193 l S", at, at+wide-2)
		},
		"dots below":  func(at, wide float64) string { return fmt.Sprintf(dot, at+wide/2-0.7, at+wide/2+0.7) },
		"dots above":  func(at, wide float64) string { return fmt.Sprintf("%g 211 1.4 1.4 re f", at+wide/2) },
		"backgrounds": func(at, wide float64) string { return fmt.Sprintf("0 0 1 0 k %g 192 %g 21 re f 0 g", at, wide) },
		"backgrounds with their own place": func(at, wide float64) string {
			return fmt.Sprintf("0 0 1 0 k q 1 0 0 1 %g 194 cm 0 0 %g 16 re f Q 0 g", at-0.2, wide+0.5)
		},
		"boxes with a line": func(at, wide float64) string { return fmt.Sprintf("1 0 0 rg %g 192 %g 1 re B", at, wide-1) },
	} {
		t.Run(name, func(t *testing.T) {
			for _, test := range []struct {
				area  Area
				words []string
			}{
				{Box(90, 196, 190, 209), []string{"Qua-von-drel", "An-ne-ma-rie", "Bo-bo", "Q-u-a-v-o-n-d-r-e-l"}},
				{Box(100, 196, 160, 209), []string{"Qua-von-drel", "Anne-ma-rien", "Bo-bobobobo", "Qu-a-v-o-n-d-r-e-l"}},
			} {
				var all []string
				for _, word := range test.words {
					o := openFile(t, besideWord(word, draw).file(), 1)
					from := o.pageOf()
					before, err := MovesOf(t.Context(), from)
					require.NoError(t, err)
					result, err := o.strip(t, test.area)
					require.NoError(t, err)
					require.NoError(t, result.checked(t, from, []Area{test.area}, before), "%s", result.Content)
					all = append(all, everythingOf(t, result))
				}
				for i := range all {
					assert.Equal(t, all[0], all[i], test.words[i])
				}
			}
		})
	}
}

// What has nothing to do with the letters looks the same as before.
func TestDrawingsThatGoOnPastAnAreaStay(t *testing.T) {
	shareEngine(t)
	area := Box(100, 196, 160, 209)
	row := func(count int, step float64, draw string) (out string) {
		for i := range count {
			at := 50 + step*float64(i)
			out += fmt.Sprintf(draw, at, at+step) + " "
		}
		return out
	}
	for name, drawing := range map[string]string{
		"an underline":             "40 194 m 250 194 l S",
		"the underline of a word":  "100 193.5 60 .5 re f",
		"a table line":             "1 w 20 192.5 m 400 192.5 l S 20 211 m 400 211 l S",
		"a frame":                  "95 193 70 19 re S",
		"a row of cells":           "20 193 m 120 193 l S 120 193 m 150 193 l S 150 193 m 300 193 l S",
		"cells with lines below":   "20 193 100 .5 re f 120 193 30 .5 re f 150 193 150 .5 re f",
		"a dotted line":            row(80, 3, "%g 193 1 1 re f %% %g\n"),
		"a dashed line":            "[4 3] 0 d 40 193 m 250 193 l S",
		"dashes one by one":        row(30, 7, "%g 193 4 .5 re f %% %g\n"),
		"the line of a word above": "110 211 m 140 211 l S",
		"marks of a scale":         "110 191.5 m 110 195 l S 131 191.5 m 131 195 l S 150 191.5 m 150 195 l S",
		"a single sign":            "120 192 2 2 re f",
		"a line behind a clip":     "q 0 185 300 9 re W n 6 w 1 0 0 RG 20 192.5 m 250 192.5 l S Q",
		"cells behind a clip":      "q 0 192.2 300 9 re W n 4 w 20 193 m 120 193 l S 120 193 m 150 193 l S 150 193 m 300 193 l S Q",
		"a chart":                  "110 150 10 44 re f 130 150 10 40 re f",
	} {
		t.Run(name, func(t *testing.T) {
			file := besideWord("Qua-von-drel", func(float64, float64) string { return "" })
			file.contents = append(file.contents, drawing)
			o := openFile(t, file.file(), 1)
			moves, err := MovesOf(t.Context(), o.pageOf())
			require.NoError(t, err)
			result, err := o.strip(t, area)
			require.NoError(t, err)
			require.NoError(t, result.checked(t, o.pageOf(), []Area{area}, moves), "%s", result.Content)
			out := o.with(t, result)
			assert.LessOrEqual(t, largestDifference(drawn(t, file.file(), 2), drawn(t, out, 2), 2, 0, area.bounds()), 8, "%s", result.Content)
		})
	}
}

// The check finds what a cut that went wrong would leave.
func TestDrawingsForAPartOfAWordAreNoticed(t *testing.T) {
	area := Box(100, 196, 160, 209)
	for content, fine := range map[string]bool{
		"40 194 m 250 194 l S":                                            true,
		"99.5 194 m 160.5 194 l S":                                        true,
		"100 194 m 130 194 l S":                                           false,
		"100 194 m 130 193 l S":                                           true,
		"60 193 m 60 200 l 130 193 l S":                                   true,
		"60 192 60 1 re f":                                                false,
		"100 192 18 21 re f":                                              false,
		"110 192 1.5 1.5 re f 116 192 1.5 1.5 re f":                       false,
		"110 212 1.5 1.5 re f 116 212 1.5 1.5 re f":                       false,
		"110 192 1.5 1.5 re f":                                            true,
		"110 190 m 110 194 l S 116 190 m 116 194 l S":                     true,
		"110 180 1.5 1.5 re f 116 180 1.5 1.5 re f 100 180 m 130 180 l S": true,
		"q 1 0 0 1 60 192 cm 2 0 0 1 0 0 cm 0 0 m 30 0 l S Q":             false,
		"99 193 m 104 193 l 109 193 m 114 193 l 119 193 m 124 193 l 129 193 m 134 193 l 139 193 m 144 193 l S": false,
	} {
		page := openFile(t, plain(content).file(), 1).pageOf()
		moves, err := MovesOf(t.Context(), page)
		require.NoError(t, err)
		assert.NoError(t, CheckIdle(t.Context(), page, []Area{area}, nil, moves), "an area without text")
		err = CheckIdle(t.Context(), page, []Area{area}, []Words{{Area: area}}, moves)
		if fine {
			assert.NoError(t, err, content)
		} else {
			assert.ErrorIs(t, err, ErrTells, content)
		}
	}
}

// Where one area cuts something, another one next to it has no reason to cut it again.
func TestAnAreaDoesNotMindWhereAnotherOneEnds(t *testing.T) {
	file := besideWord("Qua-von-drel", func(float64, float64) string { return "" })
	file.contents = append(file.contents, "BT /F2 10 Tf 130 214 Td (over) Tj ET 50 209.5 100 4.5 re f")
	o := openFile(t, file.file(), 1)
	areas := []Area{Box(100, 196, 160, 209), Box(130, 209, 156, 222)}
	moves, err := MovesOf(t.Context(), o.pageOf())
	require.NoError(t, err)
	result, err := o.strip(t, areas...)
	require.NoError(t, err)
	require.NoError(t, result.checked(t, o.pageOf(), areas, moves), "%s", result.Content)
	assert.Contains(t, string(result.Content), "50 209.5 m\n130 209.5 l\n130 214 l\n50 214 l", "the left part of the background")
}
