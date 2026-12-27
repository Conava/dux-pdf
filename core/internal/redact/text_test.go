package redact

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fixture(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name + ".pdf")
	require.NoError(t, err)
	return data
}

// Every program that writes PDFs has its own way to store text and fonts.
func TestMarkedWordsGoFromRealFiles(t *testing.T) {
	shareEngine(t)
	letter := "DearOfficeofRecords,ourfileonWilhelminaOffenfluffisfinished.Theaccountnumberis47110815andthedifferenceto" +
		"lastyearisefficient,affineandflawless."
	for name, words := range map[string][]string{
		"latex":       {"WilhelminaOffenfluff", "47110815", "affine", "Zebediah"},
		"ghostscript": {"WilhelminaOffenfluff", "47110815", "affine", "Zebediah"},
		"typst":       {"WilhelminaOffenfluff", "47110815", "affine", "QX-77"},
		"office":      {"WilhelminaOffenfluff", "47110815", "affine", "Zebediah"},
		"matplotlib":  {"WilhelminaOffenfluff", "4711"},
	} {
		t.Run(name, func(t *testing.T) {
			file := fixture(t, name)
			text := read(t, file)
			if name != "matplotlib" {
				require.Contains(t, text, letter)
			}
			want := text
			for _, word := range words {
				require.Contains(t, text, word)
				want = strings.ReplaceAll(want, word, "")
			}
			areas := around(t, file, words...)
			difference := 24
			if name == "latex" {
				// PDFium cuts the fractions of its widths, so text behind a gap moves by up to a tenth of a point.
				difference = 100
			}
			out, result := checkUpTo(t, difference, file, want, areas...)
			assert.True(t, result.Removed)
			picture := drawn(t, out, 2)
			for _, area := range areas {
				assert.Less(t, darkest(picture, 2, area.bounds()), 30, "nothing is left to see")
			}
		})
	}
}

const (
	// Courier has letters of 6 points at size 10, so the S of Smith is at 136 and the space behind it at 166.
	start  = "BT /F2 10 Tf 100 200 Td "
	helloS = start + "(Hello Smith there) Tj ET"
)

var smith = Box(136, 197, 166, 208)

func TestOnlyTheMarkedLettersGo(t *testing.T) {
	shareEngine(t)
	inForm := func(dict, content string) string {
		return object("/Type/XObject/Subtype/Form/BBox[0 0 600 400]"+dict, content)
	}
	for name, test := range map[string]struct {
		sheet
		areas []Area
		want  string // without spaces
	}{
		"one operator":           {plain(helloS), []Area{smith}, "Hellothere"},
		"moves between letters":  {plain(start + "[(Hello S) -20 (m) 20 (it) 0 (h th) -100 (ere)] TJ ET"), []Area{smith}, "Hellothere"},
		"several operators":      {plain(start + "(Hello ) Tj (S) Tj (mi) Tj [(t)] TJ <68> Tj ( there) Tj ET"), []Area{smith}, "Hellothere"},
		"next line":              {plain("BT /F2 10 Tf 12 TL 100 212 Td (Hello Smith there) ' ET"), []Area{smith}, "Hellothere"},
		"next line with spacing": {plain("BT /F2 10 Tf 12 TL 100 212 Td 3 -1 (Hello Smith there) \" (Hello) ' ET"), []Area{Box(133, 197, 158, 208)}, "HellothereHello"},
		"spacing": {
			plain("BT /F2 10 Tf 2 Tc 4 Tw 50 Tz 30 Ts 100 170 Td (Hello Smith there) Tj ET"),
			[]Area{Box(126, 200, 145, 211)}, "Hellothere",
		},
		"negative size":         {plain("BT /F2 -10 Tf -1 0 0 -1 100 200 Tm (Hello Smith there) Tj ET"), []Area{smith}, "Hellothere"},
		"stretched to the left": {plain("BT /F2 10 Tf -100 Tz 400 200 Td (Hello Smith there) Tj ET"), []Area{Box(334, 197, 364, 208)}, "Hellothere"},
		"upside down matrix":    {plain("1 0 0 -1 0 400 cm BT /F2 10 Tf 1 0 0 -1 100 200 Tm (Hello Smith there) Tj ET"), []Area{smith}, "Hellothere"},
		"small size":            {plain("BT /F2 .1 Tf 100 0 0 100 100 200 Tm (Hello Smith there) Tj ET"), []Area{smith}, "Hellothere"},
		"matrix inside of text": {
			plain("BT /F2 10 Tf 50 100 Td (Hello) Tj 2 0 0 2 0 0 cm ( Smith there) Tj ET"),
			[]Area{Box(172, 197, 230, 216)}, "Hellothere",
		},
		"turned":    {plain("0 1 -1 0 0 0 cm BT /F2 10 Tf 100 -200 Td (Hello Smith there) Tj ET"), []Area{Box(192, 136, 203, 166)}, "Hellothere"},
		"invisible": {plain(start + "3 Tr (Hello Smith there) Tj ET"), []Area{smith}, "Hellothere"},
		"drawn twice": {
			plain(helloS + "\n1 g BT /F2 10 Tf 100.2 200 Td (Hello Smith there) Tj ET"), []Area{smith}, "Hellothere", // PDFium reads such letters once
		},
		"no size":                        {plain(start + "(Hello ) Tj 40 0 Td /F2 0 Tf (Smith) Tj /F2 10 Tf 32 0 Td (there) Tj ET"), []Area{smith}, "Hellothere"},
		"no width":                       {plain(start + "0 Tz 40 0 Td (Smith) Tj 100 Tz 30 0 Td (there) Tj ET"), []Area{smith}, "there"},
		"two areas over half of it each": {plain(helloS), []Area{Box(136, 197, 166, 202), Box(136, 202, 166, 208)}, "Hellothere"},
		"split between operands": {
			sheet{resources: bothFonts, contents: []string{"BT /F2 10", "Tf 100 200", "Td (Hello Smith there)", "Tj ET"}},
			[]Area{smith}, "Hellothere",
		},
		"in a form with its fonts": {
			sheet{"/XObject<</X 10 0 R>>", []string{"1 0 0 1 50 0 cm /X Do"}, []string{inForm("/Resources<<"+bothFonts+">>/Matrix[1 0 0 1 -50 0]", helloS)}},
			[]Area{smith}, "Hellothere",
		},
		"in a form with the fonts of the page": {
			sheet{bothFonts + "/XObject<</X 10 0 R>>", []string{"/X Do"}, []string{inForm("", helloS)}},
			[]Area{smith}, "Hellothere",
		},
		"in a form in a form": {
			sheet{bothFonts + "/XObject<</X 10 0 R>>", []string{"/X Do"}, []string{
				inForm("/Resources<</XObject<</Y 11 0 R>>>>", "q /Y Do Q"), inForm("/Resources<<"+bothFonts+">>", helloS),
			}},
			[]Area{smith}, "Hellothere",
		},
		"in one of two uses of a form": {
			sheet{bothFonts + "/XObject<</X 10 0 R>>", []string{"/X Do 1 0 0 1 0 -50 cm /X Do"}, []string{inForm("", helloS)}},
			[]Area{smith}, "HellothereHelloSmiththere",
		},
		"in a form with the font set before it": {
			sheet{bothFonts + "/XObject<</X 10 0 R>>", []string{"/F2 10 Tf /X Do"}, []string{inForm("/Resources<<>>", "BT 100 200 Td (Hello Smith there) Tj ET")}},
			[]Area{smith}, "Hellothere",
		},
		"outside of where a form is visible": {
			sheet{bothFonts + "/XObject<</X 10 0 R>>", []string{"/X Do"}, []string{object("/Type/XObject/Subtype/Form/BBox[0 0 130 400]", helloS)}},
			[]Area{smith}, "Hellothere",
		},
		"the widths of the file": {
			sheet{"/Font<</F2<</Type/Font/Subtype/Type1/BaseFont/Other/FirstChar 32/Widths[300" + strings.Repeat(" 300", 94) + "]>>>>", []string{helloS}, nil},
			[]Area{Box(118, 197, 133, 208)}, "Hellothere",
		},
		"in a soft mask": {
			sheet{bothFonts + "/ExtGState<</G<</SMask<</S/Alpha/G 10 0 R>>>>>>", []string{"/G gs 0 0 600 400 re f " + helloS},
				[]string{inForm("/Group<</S/Transparency>>", helloS)}},
			[]Area{smith}, "Hellothere",
		},
		"no widths that could be true": {
			sheet{"/Font<</F2<</Type/Font/Subtype/Type1/BaseFont/Courier/FirstChar 32/Widths[0" + strings.Repeat(" 0", 94) + "]>>>>",
				[]string{start + "(H) Tj 36 0 Td (S) Tj 30 0 Td (t) Tj ET"}, nil},
			[]Area{Box(138, 197, 166, 208)}, "Ht",
		},
		"a slanted line": {
			plain("BT /F2 10 Tf .8 .6 -.6 .8 100 100 Tm (Hello Smith there) Tj ET BT /F2 10 Tf .8 .6 -.6 .8 92.8 109.6 Tm (Hello Smith there) Tj ET"),
			[]Area{{127.12, 129.6, 151.12, 147.6, 133.9, 120.4, 157.9, 138.4}}, "HellothereHelloSmiththere",
		},
	} {
		t.Run(name, func(t *testing.T) {
			out, result := check(t, test.file(), test.want, test.areas...)
			assert.True(t, result.Removed)
			assert.Equal(t, strings.Contains(test.want, "Smith"), hides(t, out, "Smith"))
		})
	}
}

// The S has its space from 136 to 142 and from 198 to 207.5. What stays can be read next to a black area as well.
func TestHowMuchOfALetterHasToBeCovered(t *testing.T) {
	for name, test := range map[string]struct {
		areas []Area
		gone  bool
	}{
		"a little from the side":    {[]Area{Box(120, 190, 137.4, 220)}, false},
		"more from the side":        {[]Area{Box(120, 190, 137.7, 220)}, true},
		"a little from above":       {[]Area{Box(120, 205.2, 150, 220)}, false},
		"more from above":           {[]Area{Box(120, 204.8, 150, 220)}, true},
		"a little from below":       {[]Area{Box(120, 180, 150, 200.3)}, false},
		"more from below":           {[]Area{Box(120, 180, 150, 200.7)}, true},
		"from above and below":      {[]Area{Box(120, 205.5, 150, 220), Box(120, 180, 150, 200)}, true},
		"a line through the middle": {[]Area{Box(120, 202.5, 150, 203)}, true},
		"many small areas":          {[]Area{Box(136, 198, 137, 203), Box(137, 203, 138, 208), Box(140, 198, 141, 203), Box(141, 203, 142, 208)}, true},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := openFile(t, plain("BT /F2 10 Tf 136 200 Td (S) Tj ET").file(), 1).strip(t, test.areas...)
			require.NoError(t, err)
			assert.Equal(t, test.gone, result.Removed)
			assert.Equal(t, test.gone, strungTogether(result.Content) == "")
		})
	}
}
