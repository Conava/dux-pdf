package redact

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// everythingOf is a result as a text, without the objects of the file that it refers to.
func everythingOf(t *testing.T, result Result) string {
	t.Helper()
	var out strings.Builder
	out.Write(result.Content)
	numbers := map[*Stream]int{}
	show := func(value any) string {
		text := string(appendValue(nil, withNumbers(value, numbers)))
		return text
	}
	for i, stream := range result.New {
		numbers[stream] = i + 1
		data, _ := newRun(t.Context(), Page{}).decode(stream.Dict, stream.Data, 1<<20)
		fmt.Fprintf(&out, "\n%s\n%s", show(kept(stream.Dict, sortedKeys(stream.Dict)...)), data)
	}
	out.WriteString(show(result.Resources))
	return out.String()
}

func withNumbers(value any, numbers map[*Stream]int) any {
	switch v := value.(type) {
	case *Stream:
		return Name(fmt.Sprintf("Stream%d", numbers[v]))
	case Dict:
		d := Dict{}
		for key, entry := range v {
			if key != "Length" {
				d[key] = withNumbers(entry, numbers)
			}
		}
		return d
	case Array:
		list := make(Array, len(v))
		for i := range v {
			list[i] = withNumbers(v[i], numbers)
		}
		return list
	}
	return value
}

// Whatever a word was, what stays of the page is the same. Programs write its letters in many ways.
func TestWhatStaysDoesNotTellHowLongAWordWas(t *testing.T) {
	const size = 6.0 // the width of a letter
	each := func(word string, letter func(i int, at float64, c string) string) string {
		out := ""
		for i, c := range word {
			out += letter(i, 100+size*float64(i), string(c)) + "\n"
		}
		return out
	}
	wide := func(word string) float64 { return size * float64(len(word)) }
	form := func(dict, content string) string {
		return object("/Type/XObject/Subtype/Form/Resources<<"+bothFonts+">>"+dict, content)
	}
	behind := "BT /F2 10 Tf 300 200 Td (behind) Tj 0 -30 Td (below) Tj ET"
	lines := "BT /F2 10 Tf 40 200 Td (Name: ) Tj "
	for name, page := range map[string]func(word string) sheet{
		"a move for each letter": func(word string) sheet {
			return plain(lines + each(word, func(i int, _ float64, c string) string {
				if i == 0 {
					return "60 0 Td (" + c + ") Tj"
				}
				return fmt.Sprintf("%g 0 Td (%s) Tj", size, c)
			}) + fmt.Sprintf("%g 0 Td (behind) Tj 0 -30 Td (below) Tj ET", 200-wide(word)+size))
		},
		"a matrix for each letter": func(word string) sheet {
			return plain(lines + each(word, func(_ int, at float64, c string) string {
				return fmt.Sprintf("1 0 0 1 %g 200 Tm (%s) Tj", at, c)
			}) + "1 0 0 1 300 200 Tm (behind) Tj ET")
		},
		"a block for each letter": func(word string) sheet {
			return plain("q 1 0 0 1 9 9 cm q 1 0 0 1 5 5 cm Q q 1 0 0 1 3 3 cm 5 5 5 5 re f Q Q " + each(word, func(_ int, at float64, c string) string {
				return fmt.Sprintf("q BT /F2 10 Tf %g 200 Td (%s) Tj ET Q", at, c)
			}) + behind)
		},
		"a transformation for each letter": func(word string) sheet {
			return plain("q 1 0 0 1 100 200 cm " + each(word, func(_ int, _ float64, c string) string {
				return fmt.Sprintf("BT /F2 10 Tf (%s) Tj ET 1 0 0 1 %g 0 cm", c, size)
			}) + fmt.Sprintf("1 0 0 1 %g 0 cm BT /F2 10 Tf (behind) Tj ET Q", 200-wide(word)))
		},
		"a gap for each letter": func(word string) sheet {
			return plain(lines[:len(lines)-len("(Name: ) Tj ")] + "[(Name: ) -2400 " + each(word, func(_ int, _ float64, c string) string { return "(" + c + ") 0" }) +
				fmt.Sprintf(" %g (behind)] TJ ET", -100*(200-wide(word))))
		},
		"gaps between the operators": func(word string) sheet {
			return plain(lines + "[-2400] TJ " + each(word, func(_ int, _ float64, c string) string { return "[(" + c + ") -50] TJ" }) +
				fmt.Sprintf("[%g (behind)] TJ ET", -100*(200-wide(word)-0.5*float64(len(word)))))
		},
		"spacing and stretching": func(word string) sheet {
			return plain("BT /F2 10 Tf " + each(word, func(i int, at float64, c string) string {
				return fmt.Sprintf("%d Tz %g Tc %d Tw %d Ts %d Tr 1 0 0 1 %g 200 Tm (%s) Tj", 90+i, 0.1*float64(i), i, i%3, i%3, at, c)
			}) + "100 Tz 0 Tc 0 Tw 0 Ts 0 Tr ET " + behind)
		},
		"colors and lines": func(word string) sheet {
			return plain(each(word, func(i int, at float64, c string) string {
				return fmt.Sprintf("0.%d g /DeviceRGB CS 0 0.%d 0 SC %d w %d J [%d] 0 d /P%d gs BT /F2 10 Tf %g 200 Td (%s) Tj ET", i, i, i, i%3, i+1, i, at, c)
			}) + "0 g 0 G 1 w 0 J [] 0 d " + behind)
		},
		"a clip around the word": func(word string) sheet {
			return plain(fmt.Sprintf("q 95 190 %g 20 re W n BT /F2 10 Tf 100 200 Td (%s) Tj ET Q ", wide(word)+10, word) + behind)
		},
		"a clip around the line": func(word string) sheet {
			return plain(fmt.Sprintf("q 35 190 %g 20 re W n BT /F2 10 Tf 40 200 Td (Name:) Tj 60 0 Td (%s) Tj ET Q ", wide(word)+70, word) + behind)
		},
		"a background as wide as the word": func(word string) sheet {
			return plain(fmt.Sprintf("1 1 0 rg 98 194 %g 17 re f 0 g BT /F2 10 Tf 100 200 Td (%s) Tj ET ", wide(word)+4, word) + behind)
		},
		"a sequence for each letter": func(word string) sheet {
			return plain(each(word, func(_ int, at float64, c string) string {
				return fmt.Sprintf("/Artifact <</Type/Layout/BBox[%g 195 %g 210]>> BDC BT /F2 10 Tf %g 200 Td (%s) Tj ET EMC /Span MP", at, at+size, at, c)
			}) + behind)
		},
		"a sequence around the line": func(word string) sheet {
			return plain(fmt.Sprintf("/Artifact <</Type/Layout/BBox[40 195 %g 210]>> BDC BT /F2 10 Tf 40 200 Td (Name: ) Tj 60 0 Td (%s) Tj ET EMC ", 100+wide(word), word) + behind)
		},
		"a drawing for each letter": func(word string) sheet {
			return plain(each(word, func(_ int, at float64, _ string) string {
				return fmt.Sprintf("q 1 0 0 1 %g 200 cm 0 0 m 3 7 l 5 0 l S 0 0 4 5 re f Q", at)
			}) + behind)
		},
		"an image for each letter": func(word string) sheet {
			return plain(each(word, func(_ int, at float64, _ string) string {
				return fmt.Sprintf("q %g 195 5 10 re W n q 5 0 0 10 %g 220 cm BI /W 1 /H 1 /BPC 8 /CS /G ID \x55 EI Q Q", at, at)
			}) + behind)
		},
		"a form for each letter": func(word string) sheet {
			s := sheet{resources: bothFonts, objects: []string{form("/BBox[0 -3 6 8]", "BT /F2 10 Tf (A) Tj ET")}}
			s.resources += "/XObject<</X 10 0 R>>"
			s.contents = []string{each(word, func(_ int, at float64, _ string) string { return fmt.Sprintf("q 1 0 0 1 %g 200 cm /X Do Q", at) }) + behind}
			return s
		},
		"a form as large as the word": func(word string) sheet {
			return sheet{bothFonts + "/XObject<</X 10 0 R>>", []string{"/X Do " + behind}, []string{
				form(fmt.Sprintf("/BBox[35 190 %g 210]", 105+wide(word)), fmt.Sprintf("BT /F2 10 Tf 40 200 Td (Name:) Tj 60 0 Td (%s) Tj ET", word))}}
		},
		"no text at all": func(word string) sheet {
			return plain(fmt.Sprintf("BT /F2 10 Tf 100 200 Td (%s) Tj ET", word))
		},
	} {
		t.Run(name, func(t *testing.T) {
			var all []string
			for _, word := range []string{"Annemarie", "Bo", "Quavondrel iq"} {
				o := openFile(t, page(word).file(), 1)
				before, err := MovesOf(t.Context(), o.pageOf())
				require.NoError(t, err)
				result, err := o.strip(t, Box(90, 196, 190, 209))
				require.NoError(t, err)
				assert.True(t, result.Removed)
				made := o.pageOf()
				made.Contents, made.Resources = &Stream{Dict: Dict{}, Data: result.Content}, result.Resources
				require.NoError(t, CheckIdle(t.Context(), made, []Area{Box(90, 196, 190, 209)}, result.Words, before), "%s", result.Content)
				all = append(all, everythingOf(t, result))
			}
			assert.Equal(t, all[0], all[1])
			assert.Equal(t, all[0], all[2])
			if name != "no text at all" {
				assert.Regexp(t, `behind|626568696e64`, all[0])
			}
		})
	}
}

func (o *opened) pageOf() Page {
	return Page{Contents: fromFile(o.page["Contents"]), Resources: fromFile(o.page["Resources"]), Object: o.object}
}

// A form that names more than it uses is written anew as well.
func TestAFormWithoutAnythingMarkedHasNoIdleSettings(t *testing.T) {
	s := sheet{bothFonts + "/XObject<</X 10 0 R>>", []string{helloS + " 14 TL 2 w /X Do"}, []string{
		object("/Type/XObject/Subtype/Form/BBox[0 0 600 400]/Resources<<"+bothFonts+"/ExtGState<</Gone<</CA .5>>>>>>",
			"1 0 0 rg 0 1 0 rg BT /F1 9 Tf /F2 10 Tf 5 5 Td 100 95 Td (one) Tj T* (two) Tj ET 0 0 50 50 re S"),
	}}
	o := openFile(t, s.file(), 1)
	moves, err := MovesOf(t.Context(), o.pageOf())
	require.NoError(t, err)
	result, err := o.strip(t, smith)
	require.NoError(t, err)
	require.NoError(t, result.checked(t, o.pageOf(), []Area{smith}, moves))
	text := everythingOf(t, result)
	assert.NotContains(t, text, "Gone")
	assert.NotContains(t, text, "Helvetica")
	out := o.with(t, result)
	shareEngine(t)
	assert.Equal(t, "Hellothereonetwo", read(t, out))
}

// Settings, groups and moves are written in another order, and what stays has to look as before.
func TestWhatStaysKeepsItsSettings(t *testing.T) {
	shareEngine(t)
	const states = "/ExtGState<</Y<</LW 1/LC 1>>/X<</LW 8/ca .5>>/Z<</LW 3/LC 0>>/T<</TR/Identity>>/H<</HT/Default>>>>"
	const more = " 200 100 m 300 120 l S"
	form := func(content string) []string {
		return []string{object("/Type/XObject/Subtype/Form/BBox[0 0 600 400]", content)}
	}
	for name, test := range map[string]struct {
		sheet
		want string
	}{
		"colors with a space of their own": {plain("/DeviceRGB cs 0 1 0 sc " + helloS + " 0 0 1 sc 200 100 50 50 re f"), ""},
		"a color space from before":        {plain("q /DeviceRGB cs 0 1 0 sc " + helloS + " q 1 0 0 sc 200 100 50 50 re f Q 300 100 50 50 re f Q"), ""},
		"a line width that a later setting has": {
			sheet{bothFonts + states, []string{helloS + " /Y gs /X gs 200 50 50 20 re f" + more}, nil}, ""},
		"another one in a group": {
			sheet{bothFonts + states, []string{helloS + " /Y gs /X gs q /Z gs 200 50 50 20 re f Q" + more}, nil}, ""},
		"settings that nobody knows": {
			sheet{bothFonts + states, []string{helloS + " /T gs /H gs" + more}, nil}, ""},
		"a form that takes the height of lines from outside": {
			sheet{bothFonts + "/XObject<</F 10 0 R>>", []string{"14 TL /F2 10 Tf " + helloS + " /F Do"}, form("BT 300 200 Td (one) Tj T* (two) Tj ET")}, "onetwo"},
		"a line behind one that lost its start": {
			plain("BT /F2 10 Tf 136 200 Td (Smith goes) Tj 0 -40 Td (below) Tj T* ET BT 12 TL 300 300 TD (a) Tj 0 -9 TD (b) Tj T* (c) Tj ET"), "goesbelowabc"},
		"a group inside of text": {
			plain("BT /F2 10 Tf 136 200 Td (Smith) Tj 0 -40 Td q 1 0 0 rg (red) Tj Q ET BT q /F2 20 Tf 0 0 1 rg 300 50 Td (blue) Tj Q ET"), "redblue"},
		"a matrix and a line inside of text": {
			plain("BT /F2 10 Tf 136 200 Td (Smith) Tj 60 0 Td (one) Tj 1 0 0 1 0 -50 cm (two) Tj 200 60 m 300 60 l S (three) Tj ET"), "onetwothree"},
		"a clip that is larger than what it has": {
			plain("1 0 0 1 9 9 cm 80 180 300 40 re W n 1 0 0 1 -9 -9 cm " + helloS), ""},
		"a clip that cuts something": {
			plain("80 180 100 40 re W n " + helloS + " 1 0 0 rg 150 150 100 60 re f"), "Helloth"},
		"marked content around everything": {
			plain("/P <</MCID 0>> BDC BT /F2 10 Tf 136 200 Td (Smith) Tj /Span BMC 0 -30 Td (one) Tj EMC ET q 1 0 0 rg /P <</MCID 1>> BDC 200 50 50 20 re f Q EMC"), "one"},
	} {
		t.Run(name, func(t *testing.T) {
			o := openFile(t, test.file(), 1)
			moves, err := MovesOf(t.Context(), o.pageOf())
			require.NoError(t, err)
			want := test.want
			if strings.Contains(strings.Join(test.contents, ""), helloS) && !strings.HasPrefix(want, "Hello") {
				want = "Hellothere" + want
			}
			_, result := check(t, test.file(), want, smith)
			require.NoError(t, result.checked(t, o.pageOf(), []Area{smith}, moves))
			switch name {
			case "settings that nobody knows":
				assert.Contains(t, string(result.Content), "/T gs\n/H gs")
			case "a form that takes the height of lines from outside":
				assert.Contains(t, string(result.Content), "14 TL\n/F Do") // PDFium doesn't give it to forms
			}
			for _, part := range strings.Split(string(result.Content), "BT\n")[1:] {
				text, _, _ := strings.Cut(part, "ET\n")
				assert.NotRegexp(t, `(?m)^q$| cm$| re$|W n$`, text, "not allowed inside of text")
			}
		})
	}
}

// The check doesn't know what was removed, only that the content has more than it needs.
func TestContentThatSetsMoreThanItNeedsIsNoticed(t *testing.T) {
	const before = "q 1 0 0 1 5 5 cm 1 0 0 1 9 9 cm 0 0 5 5 re f Q BT /F2 10 Tf 9 0 Td 3 0 Td (a) Tj ET"
	from := openFile(t, plain(before).file(), 1).pageOf()
	moves, err := MovesOf(t.Context(), from)
	require.NoError(t, err)
	for content, fine := range map[string]bool{
		before: true,
		"BT /F2 10 Tf 1 0 0 1 9 9 Tm (a) Tj 3 0 Td (b) Tj [(c) -9 (d)] TJ ET":   true,
		"q 0 1 0 rg 1 1 5 5 re f 0 g 2 2 5 5 re f 0 G 3 w 1 1 m 5 5 l S Q":      true,
		"0 0 50 50 re W n /DeviceRGB cs 0 1 0 sc BT /F2 10 Tf 9 9 Td (a) Tj ET": true,
		"BT /F2 10 Tf 9 0 Td 4 0 Td (a) Tj ET":                                  false,
		"BT /F2 10 Tf 9 0 Td (a) Tj 4 0 Td ET":                                  false,
		"BT /F2 10 Tf 9 0 Td [(a) -300] TJ ET":                                  false,
		"BT /F2 10 Tf 9 0 Td (a) Tj ET BT 5 5 Td ET":                            false,
		"q 1 0 0 1 5 5 cm 1 0 0 1 8 9 cm 0 0 5 5 re f Q":                        false,
		"q 1 0 0 1 5 5 cm Q 0 0 5 5 re f":                                       false,
		"q 0 0 5 5 re f 1 0 0 1 5 5 cm Q":                                       false,
		"q 0 0 5 5 re W n Q 0 0 5 5 re f":                                       false,
		"1 g 0 g 0 0 5 5 re f":                                                  false,
		"q 0 0 5 5 re f 1 g Q":                                                  false,
		"BT /F2 10 Tf /F1 10 Tf 9 0 Td (a) Tj ET":                               false,
		"3 w 0 0 5 5 re f":                                                      false,
		"/Span BMC EMC 0 0 5 5 re f":                                            false,
		"/Span MP 0 0 5 5 re f":                                                 false,
		"0 0 5 5 re n 0 0 5 5 re f":                                             false,
		"BT /F2 10 Tf 9 TL 9 0 Td (a) Tj T* (b) Tj ET":                          false,
	} {
		made := from
		made.Contents = &Stream{Dict: Dict{}, Data: []byte(content)}
		err := CheckIdle(t.Context(), made, []Area{smith}, nil, moves)
		if fine {
			require.NoError(t, err, content)
		} else {
			require.ErrorIs(t, err, ErrTells, content)
		}
	}
}

func TestAnImageWithSomethingHiddenIsNoticed(t *testing.T) {
	image := func(name, pixels string) string {
		return object("/Type/XObject/Subtype/Image/Width 2/Height 40/ColorSpace/DeviceGray/BitsPerComponent 8/Name/"+name, pixels)
	}
	shown := strings.Repeat("ab", 20)
	for name, pixels := range map[string]string{"hidden": shown + strings.Repeat("xyzw", 10), "gone": shown + strings.Repeat("ab", 20)} {
		s := sheet{"/XObject<</I 10 0 R>>", []string{"q 100 190 100 50 re W n 100 0 0 100 100 140 cm /I Do Q"}, []string{image(name, pixels)}}
		from := openFile(t, s.file(), 1).pageOf()
		err := CheckIdle(t.Context(), from, []Area{smith}, nil, nil)
		if name == "gone" {
			require.NoError(t, err)
		} else {
			require.ErrorIs(t, err, ErrTells)
		}
		require.NoError(t, CheckIdle(t.Context(), from, []Area{Box(1, 1, 9, 9)}, nil, nil), "nothing of it is marked")
	}
}

// A photo is never exactly the same after it is packed, so a few dark strokes on white must count more than on average.
func TestSomethingHiddenIsNoticedWhereverItIs(t *testing.T) {
	const side = 64
	photo := func(strokes bool, seen func(x, y int) bool) string {
		drawn := image.NewGray(image.Rect(0, 0, side, side))
		for i := range drawn.Pix {
			x, y := i%side, i/side
			drawn.Pix[i] = 255
			if strokes && !seen(x, y) && y > 40 && y < 56 && x > 36 && x%8 < 2 {
				drawn.Pix[i] = 0
			}
		}
		var b bytes.Buffer
		require.NoError(t, jpeg.Encode(&b, drawn, &jpeg.Options{Quality: 90}))
		return b.String()
	}
	upper := func(_, y int) bool { return y < side/2 }
	corner := func(x, y int) bool { return x+y < side+4 }
	soft := make([]byte, side*side)
	for i := range soft {
		if i/side < side/2 {
			soft[i] = 255
		} else {
			soft[i] = 12
		}
	}
	const dict = "/Type/XObject/Subtype/Image/Width 64/Height 64/ColorSpace/DeviceGray/BitsPerComponent 8"
	for name, test := range map[string]struct {
		clip, mask string
		seen       func(x, y int) bool
	}{
		"a box":      {"100 150 100 50 re W n", "", upper},
		"a triangle": {"100 200 m 210 200 l 100 90 l h W n", "", corner},
		"its mask":   {"", "/SMask 11 0 R", upper},
	} {
		for _, strokes := range []bool{false, true} {
			s := sheet{"/XObject<</I 10 0 R>>", []string{"q " + test.clip + " 100 0 0 100 100 100 cm /I Do Q"}, []string{
				object(dict+"/Filter/DCTDecode"+test.mask, photo(strokes, test.seen)), object(dict, string(soft)),
			}}
			from := openFile(t, s.file(), 1).pageOf()
			err := CheckIdle(t.Context(), from, []Area{Box(110, 180, 130, 195)}, nil, nil)
			if strokes {
				assert.ErrorIs(t, err, ErrTells, name)
			} else {
				assert.NoError(t, err, name)
			}
		}
	}
}
