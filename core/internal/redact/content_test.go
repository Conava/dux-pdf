package redact

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// Everything here repeats the marked word at a place that no page shows.
func TestHiddenCopiesOfTheWordGo(t *testing.T) {
	shareEngine(t)
	for name, s := range map[string]sheet{
		"comment":                                       plain("% Smith\n" + start + "(Hello Smith there) % Smith\n Tj ET %Smith"),
		"comment between operands":                      plain("BT /F2 10 Tf 100 % Smith\n200 Td (Hello Smith there) Tj ET"),
		"operands without an operator":                  plain(helloS + " (Smith) 1 2"),
		"text for screen readers":                       plain("/Span <</ActualText (Smith)>> BDC " + helloS + " EMC"),
		"text for screen readers around everything":     plain("/P <</MCID 0/ActualText (Hello Smith there)>> BDC /Span BMC " + helloS + " EMC EMC"),
		"text for screen readers without letters":       plain(helloS + " /Span <</ActualText (Smith)>> BDC EMC"),
		"far more text for screen readers than letters": plain(helloS + " /Span <</ActualText (Hello Smith)>> BDC BT /F2 10 Tf 100 100 Td (a) Tj ET EMC"),
		"descriptions":                                  plain("/Figure <</Alt (Smith)/E (Smith)/T (Smith)>> BDC " + helloS + " EMC /Note <</Contents (Smith)>> DP"),
		"named properties": {bothFonts + "/Properties<</P1 10 0 R>>", []string{"/Span /P1 BDC " + helloS + " EMC"},
			[]string{"<</MCID 3/ActualText(Smith)>>"}},
		"a sequence that never ends": plain("/Span <</ActualText (Smith)>> BDC " + helloS),
		"an image that isn't drawn": {bothFonts + "/XObject<</X 10 0 R>>", []string{helloS},
			[]string{object("/Type/XObject/Subtype/Form/BBox[0 0 9 9]", "(Smith) pop")}},
		"a font that isn't used":          {bothFonts + "/Font2<</F9 <</Smith 1>>>>", []string{helloS}, nil},
		"a font that is set and not used": {bothFonts[:len(bothFonts)-2] + "/F9<</Type/Font/Subtype/Type1/BaseFont/Smith>>>>", []string{"BT /F9 9 Tf ET " + helloS}, nil},
		"data behind an inline image":     plain(helloS + " q 9 0 0 9 10 10 cm BI /W 1 /H 1 /BPC 8 /CS /G /F /AHx ID 00> EI Q"),
	} {
		t.Run(name, func(t *testing.T) {
			file := s.file()
			require.True(t, hides(t, file, "Smith"))
			out, _ := redacted(t, file, smith)
			assert.False(t, hides(t, out, "Smith"))
			assert.True(t, strings.HasPrefix(read(t, out), "Hellothere"))
		})
	}
}

// Text for screen readers is also what gets selected, for hyphens and ligatures.
func TestTextForScreenReadersStaysWhereNothingWasRemoved(t *testing.T) {
	shareEngine(t)
	s := plain(helloS + " /Span <</ActualText (fi)>> BDC BT /F2 10 Tf 100 100 Td (x) Tj ET EMC")
	out, _ := redacted(t, s.file(), smith)
	assert.Contains(t, everything(t, out), "ActualText")
	empty, _ := redacted(t, plain("/Span <</ActualText (fi)>> BDC EMC").file(), smith)
	assert.NotContains(t, everything(t, empty), "ActualText", "nobody can see where it is")
	assert.Equal(t, read(t, s.file())[len("HelloSmiththere"):], read(t, out)[len("Hellothere"):])
}

func TestAPageWithoutAnythingInTheAreasStaysAsItIs(t *testing.T) {
	shareEngine(t)
	for _, name := range []string{"latex", "typst", "office", "ghostscript", "matplotlib"} {
		file := fixture(t, name)
		out, result := check(t, file, read(t, file), Box(1, 1, 20, 20))
		assert.False(t, result.Removed)
		assert.Empty(t, result.Changed)
		assert.Empty(t, result.New)
		assert.NotEmpty(t, out)
	}
	nothing, err := Strip(t.Context(), Page{}, []Area{smith})
	require.NoError(t, err)
	assert.Equal(t, "q\nQ\n", string(nothing.Content))
}

// What an app adds behind the content has to land where it says.
func TestTheContentLeavesTheStateAsItWas(t *testing.T) {
	shareEngine(t)
	o := openFile(t, plain("q 3 0 0 3 0 0 cm 0 0 5 5 re W n q BT /F2 10 Tf 20 60 Td (Smith) Tj").file(), 1)
	result, err := o.strip(t, Box(60, 180, 160, 215))
	require.NoError(t, err)
	result.Content = append(result.Content, "0 g 100 100 50 50 re f"...)
	assert.Equal(t, 255, darkest(drawn(t, o.with(t, result), 1), 1, [4]float64{101, 101, 149, 149}))
}

func TestWhatCannotBeUnderstoodIsRefused(t *testing.T) {
	font := func(dict string, more ...string) sheet {
		return sheet{"/Font<</F2<<" + dict + ">>>>", []string{helloS}, more}
	}
	image := func(dict string) sheet {
		return sheet{"/XObject<</X 10 0 R>>", []string{"60 0 0 20 130 195 cm /X Do"},
			[]string{object("/Type/XObject/Subtype/Image/Width 2/Height 2"+dict, "\x00\xff\xff\x00")}}
	}
	for name, test := range map[string]struct {
		sheet
		why string
	}{
		"an unknown operator":     {plain(helloS + " 5 foo"), "an unknown operator"},
		"a word in two parts":     {sheet{bothFonts, []string{start + "(Hello Smith) T", "j ET"}, nil}, "an unknown operator"},
		"a string in two parts":   {sheet{bothFonts, []string{start + "(Hello Sm", "ith) Tj ET"}, nil}, "a string in two parts of the content"},
		"a number in two parts":   {sheet{bothFonts, []string{"1 0 0 1 1", "0 0 cm " + helloS}, nil}, "wrong operands"},
		"a damaged number":        {plain("1 0 0 1 --5 0 cm " + helloS), "a damaged number"},
		"a string without an end": {plain(start + "(Hello Smith"), "a string without an end"},
		"wrong operands":          {plain(helloS + " (x) gs"), "wrong operands"},
		"text outside of text":    {plain("/F2 10 Tf (Smith) Tj"), "without a place"},
		"text inside of text":     {plain("BT " + helloS), "text inside of text"},
		"a place that depends on the program": {
			plain("BT /F2 10 Tf 100 200 Td q (Hello ) Tj Q (Smith) Tj ET"), "depends on the program"},
		"clipping letters": {plain(start + "7 Tr (Hello Smith there) Tj ET"), "letters that clip"},
		"writing from top to bottom": {
			font("/Type/Font/Subtype/Type0/Encoding/Identity-V/DescendantFonts[<</Subtype/CIDFontType0>>]"), "top to bottom"},
		"codes that can't be split": {
			font("/Type/Font/Subtype/Type0/Encoding/90ms-RKSJ-H/DescendantFonts[<</Subtype/CIDFontType0>>]"), "an unknown width"},
		"no widths": {font("/Type/Font/Subtype/TrueType/BaseFont/Whatever"), "an unknown width"},
		"a font that can't be read": {
			font("/Type/Font/Subtype/TrueType/FirstChar 32/Widths["+strings.Repeat("300 ", 95)+"]/FontDescriptor<</FontFile2 10 0 R>>",
				object("", "broken")), "a font that can't be read"},
		"a fancy pattern": {
			sheet{bothFonts + "/Pattern<</P 10 0 R>>", []string{"/Pattern cs /P scn 100 100 200 200 re f"},
				[]string{object("/Type/Pattern/PatternType 1/PaintType 1/TilingType 1/BBox[0 0 99 99]/XStep 99/YStep 99/Resources<<"+bothFonts+">>", helloS)}},
			"a pattern in an area"},
		"a shading that can hold a picture": {
			sheet{"/Shading<</S 10 0 R>>", []string{"/S sh"}, []string{object("/ShadingType 4/ColorSpace/DeviceGray/BitsPerCoordinate 8/BitsPerComponent 8/BitsPerFlag 8/Decode[0 1 0 1 0 1]", "0000")}},
			"a shading in an area"},
		"an unknown kind of image":   {image("/ColorSpace/DeviceGray/BitsPerComponent 8/Filter/JPXDecode"), "can't be changed"},
		"an image in unknown colors": {image("/ColorSpace/Foo/BitsPerComponent 8"), "an unknown color space"},
		"an image that is cut off":   {image("/ColorSpace/DeviceRGB/BitsPerComponent 8"), "cut off"},
		"an image that says it is huge": {
			sheet{"/XObject<</X 10 0 R>>", []string{"60 0 0 20 130 195 cm /X Do"},
				[]string{object("/Type/XObject/Subtype/Image/Width 99999/Height 99999/ColorSpace/DeviceRGB/BitsPerComponent 8", "")}},
			"too large"},
		"PostScript": {sheet{"/XObject<</X 10 0 R>>", []string{"/X Do"}, []string{object("/Type/XObject/Subtype/PS", "")}}, "no image and no form"},
		"a form in itself": {
			sheet{"/XObject<</X 10 0 R>>", []string{"/X Do"}, []string{object("/Type/XObject/Subtype/Form/BBox[0 0 9 9]", "/X Do")}},
			"too many forms"},
	} {
		t.Run(name, func(t *testing.T) { assert.Contains(t, refused(t, test.sheet, smith), test.why) })
	}
}

func TestFormsThatMultiplyEndInTime(t *testing.T) {
	pdftest.TooSlowWithRace(t)
	s := sheet{resources: "/XObject<</X 10 0 R>>", contents: []string{"/X Do"}}
	for i := range 8 {
		s.objects = append(s.objects, object("/Type/XObject/Subtype/Form/BBox[0 0 9 9]/Resources<</XObject<</X "+string(rune('1'+(i+1)/10))+string(rune('0'+(i+1)%10))+" 0 R>>>>",
			strings.Repeat("/X Do ", 1000)))
	}
	s.objects = append(s.objects, object("/Type/XObject/Subtype/Form/BBox[0 0 9 9]", ""))
	assert.Contains(t, refused(t, s, smith), "too")

	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	o := openFile(t, plain(helloS).file(), 1)
	_, err := Strip(stopped, Page{Contents: fromFile(o.page["Contents"]), Object: o.object}, []Area{smith})
	assert.ErrorIs(t, err, context.Canceled)
}

func TestAnAreaWithoutAnInsideIsAnError(t *testing.T) {
	for _, area := range []Area{{}, Box(1, 1, 5, 1), {0, 0, 1, 1, 2, 2, 3, 3}} {
		_, err := Strip(t.Context(), Page{}, []Area{area})
		require.Error(t, err)
		assert.NotErrorIs(t, err, ErrUnsure)
	}
}

// Many programs give every form on a page the same list of resources.
func TestNothingElseLeadsToWhatWasRemoved(t *testing.T) {
	shareEngine(t)
	image := object("/Type/XObject/Subtype/Image/Width 1/Height 1/ColorSpace/DeviceGray/BitsPerComponent 8/Filter/ASCIIHexDecode", "534D495448>")
	s := sheet{"/XObject 10 0 R/Font<</F2 " + courier + ">>", []string{"q 50 0 0 50 130 190 cm /X Do Q /Y Do"}, []string{
		"<</X 11 0 R/Y 12 0 R>>", image, object("/Type/XObject/Subtype/Form/BBox[0 0 600 400]/Resources<</XObject 10 0 R"+"/Font<</F2 "+courier+">>>>", start+"100 -99 Td (Other) Tj ET"),
	}}
	assert.True(t, hides(t, s.file(), "534D495448"))
	out, result := redacted(t, s.file(), smith)
	assert.False(t, hides(t, out, "534D495448"))
	assert.Equal(t, "Other", read(t, out))
	assert.Equal(t, []Ref{{11, 0}}, result.Replaced)

	// Shown a second time, outside of the areas, it stays.
	s.contents = append(s.contents, "9 0 0 9 9 9 cm /X Do")
	out, result = redacted(t, s.file(), smith)
	assert.True(t, hides(t, out, "534D495448"))
	assert.Equal(t, []Ref{{11, 0}}, result.Replaced)

	// The table of a font has the word too, and the second font leads to it as well.
	font := "/Type/Font/Subtype/Type1/BaseFont/Courier/ToUnicode 10 0 R>>"
	s = sheet{"/Font<</F1<<" + font + "/F2<</Name/Other" + font + ">>", []string{start + "(A) Tj /F1 10 Tf (S) Tj ET"},
		[]string{meaning("1 beginbfchar <53> <" + wideSmith + "> endbfchar")}}
	assert.Contains(t, refused(t, s, Box(106, 197, 112, 208)), "something else uses")
}
