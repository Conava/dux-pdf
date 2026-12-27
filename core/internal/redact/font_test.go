package redact

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/image/font/gofont/goregular"
)

var goFile = object("/Length1 "+fmt.Sprint(len(goregular.TTF)), string(goregular.TTF))

const goDescriptor = "/FontDescriptor<</Type/FontDescriptor/FontName/Go/Flags 32/FontFile2 10 0 R/Ascent 900/Descent -200/FontBBox[0 0 1 1]/ItalicAngle 0/CapHeight 700/StemV 80>>"

// goFont is the font in object 10 with the same width for every letter.
func goFont(width int) string {
	return "<</Type/Font/Subtype/TrueType/BaseFont/Go/Encoding/WinAnsiEncoding/FirstChar 32/LastChar 126/Widths[" +
		strings.Repeat(fmt.Sprint(width, " "), 95) + "]" + goDescriptor + ">>"
}

// The width in the file only says where the next letter starts. What is drawn can be much wider, or somewhere else.
func TestLettersGoByWhatIsDrawn(t *testing.T) {
	shareEngine(t)
	all := goFont
	composite := "<</Type/Font/Subtype/Type0/BaseFont/Go/Encoding/Identity-H/DescendantFonts[<</Type/Font/Subtype/CIDFontType2/BaseFont/Go/DW 10" +
		"/CIDSystemInfo<</Registry(Adobe)/Ordering(Identity)/Supplement 0>>/CIDToGIDMap/Identity" + goDescriptor + ">>]>>"
	for name, test := range map[string]struct {
		font, content string
	}{
		"narrow":          {all(10), "BT /F 40 Tf 95 200 Td (W) Tj 200 0 Td (W) Tj ET"},
		"without a width": {all(0), "BT /F 40 Tf 95 200 Td (W) Tj 200 0 Td (W) Tj ET"},
		"to the left":     {all(-300), "BT /F 40 Tf 95 200 Td (W) Tj 200 0 Td (W) Tj ET"},
		"far too wide":    {all(9000), "BT /F 40 Tf 95 200 Td (W) Tj 200 0 Td (W) Tj ET"},
		"glyph by number": {composite, "BT /F 40 Tf 95 200 Td <003A> Tj 200 0 Td <003A> Tj ET"},
	} {
		t.Run(name, func(t *testing.T) {
			s := sheet{"/Font<</F 11 0 R>>", []string{test.content}, []string{goFile, test.font}}
			// The letter reaches from 95 to 133.
			for _, area := range [][4]float64{{112, 200, 125, 230}, {122, 200, 140, 230}} {
				out, result := redacted(t, s.file(), Box(area[0], area[1], area[2], area[3]))
				assert.True(t, result.Removed)
				assert.Greater(t, darkest(drawn(t, s.file(), 2), 2, area), 200)
				assert.Zero(t, darkest(drawn(t, out, 2), 2, area))
				assert.Greater(t, darkest(drawn(t, out, 2), 2, [4]float64{295, 200, 330, 230}), 200, "the other one stays")
			}
		})
	}
}

// meaning is a table that says what the codes of a font with one byte mean.
func meaning(entries string) string {
	return object("", "begincmap 1 begincodespacerange <00> <FF> endcodespacerange "+entries+" endcmap")
}

const (
	wideSmith = "0053006D006900740068"
	courierTo = "<</Type/Font/Subtype/Type1/BaseFont/Courier/Encoding/WinAnsiEncoding/ToUnicode 10 0 R>>"
)

// A code can stand for a whole word, and its font says for which.
func TestWhatRemovedCodesMeanGoesToo(t *testing.T) {
	shareEngine(t)
	s := sheet{"/Font<</F2 11 0 R>>", []string{start + "(Hello S there) Tj ET"}, []string{
		meaning("1 beginbfrange <20> <7E> <0020> endbfrange 1 beginbfchar <53> <" + wideSmith + "> endbfchar"), courierTo,
	}}
	file := s.file()
	assert.True(t, hides(t, file, "Smith"))
	out, _ := redacted(t, file, Box(136, 197, 142, 208))
	assert.False(t, hides(t, out, "Smith"))
	assert.Equal(t, "Hellothere", read(t, out))

	// Even a small part of the glyph is a letter.
	out, _ = redacted(t, file, Box(136, 197, 137, 208))
	assert.Equal(t, "Hellothere", read(t, out))

	// The table has to be there for the codes that stay, also in a form that is drawn elsewhere.
	assert.Contains(t, everything(t, out), "beginbfchar")
}

// A small program draws each letter of such a font.
func TestLettersThatAreDrawings(t *testing.T) {
	shareEngine(t)
	font := func(wide int, procs ...string) sheet {
		return sheet{"/Font<</F 10 0 R>>", []string{"BT /F 10 Tf 100 200 Td (abcab) Tj ET"}, []string{
			fmt.Sprintf("<</Type/Font/Subtype/Type3/FontBBox[0 0 0 0]/FontMatrix[.01 0 0 .01 0 0]/FirstChar 97/Widths[100 %d 100]/Resources<<>>"+
				"/Encoding<</Differences[97/one/two/three]>>/CharProcs<</one 11 0 R/two 12 0 R/three 13 0 R>>/ToUnicode 14 0 R>>", wide),
			object("", procs[0]), object("", procs[1]), object("", procs[2]), meaning("1 beginbfrange <61> <63> <0061> endbfrange"),
		}}
	}
	s := font(100, "100 0 d0 0 0 80 80 re f", "100 0 0 0 80 80 d1 % Smith\n.5 0 0 .5 0 0 cm 0 0 m 160 0 l 80 160 l f",
		"100 0 0 0 1 1 d1 q 80 0 0 80 0 0 cm BI /W 2 /H 2 /IM true ID \xaa\x55 EI Q")
	for name, test := range map[string]struct {
		area Area
		want string
	}{
		"square":        {Box(100, 200, 108, 208), "bcab"},
		"image":         {Box(120, 200, 128, 208), "abab"},
		"every second":  {Box(109, 199, 119, 209), "acab"},
		"both of a":     {Box(130, 199, 139, 209), "abcb"},
		"all triangles": {Box(110, 199, 149, 209), "a"},
	} {
		t.Run(name, func(t *testing.T) {
			out, _ := check(t, s.file(), test.want, test.area)
			assert.Equal(t, strings.Contains(test.want, "b"), hides(t, out, "Smith"), "the drawing goes with the last letter")
		})
	}
	wide := font(5000, "0 0 d0", "0 0 d0 0 0 5000 80 re f", "0 0 d0")
	assert.Contains(t, refused(t, wide, Box(120, 200, 130, 208)), "a whole word")
	strange := font(100, "0 0 d0", "0 0 d0 BT (x) Tj ET", "0 0 d0")
	assert.Contains(t, refused(t, strange, Box(121, 200, 124, 208)), "can't be read")
}

// An area for a line is as high as the font says, which can be more than the distance to the next line.
func TestLinesNextToAnAreaStay(t *testing.T) {
	shareEngine(t)
	s := plain("BT /F1 10 Tf 10 TL 100 220 Td (Agility pays) Tj T* (Smithy Quality) Tj T* (Bridges \\(hj\\)) Tj ET")
	check(t, s.file(), "AgilitypaysBridges(hj)", Box(95, 207.5, 200, 219))
	check(t, s.file(), "AgilitypaysSmithyBridges(hj)", around(t, s.file(), "Quality")...)
}

// The part of a p below the line can reach into the area for the next one.
func TestALetterStaysWhenOnlyItsEdgeIsCovered(t *testing.T) {
	r := &run{ctx: t.Context(), work: maxWork}
	p := r.parsed(goregular.TTF)
	index := p.candidates(r, 'p', "p", false, true)
	box, err := p.box(r, index[0])
	require.NoError(t, err)
	s := sheet{"/Font<</F 11 0 R>>", []string{"BT /F 100 Tf 100 200 Td (p) Tj ET"}, []string{goFile, goFont(600)}}
	at := func(x, y float64) (float64, float64) {
		return 100 + 100*(box.x0+x*(box.x1-box.x0)), 200 + 100*(box.y0+y*(box.y1-box.y0))
	}
	for name, part := range map[string]struct {
		rect
		gone bool
	}{"from below": {rect{-1, -1, 2, .23}, false}, "from the side": {rect{-1, -1, .23, 2}, true}} {
		x0, y0 := at(part.x0, part.y0)
		x1, y1 := at(part.x1, part.y1)
		result, err := openFile(t, s.file(), 1).strip(t, Box(x0, y0, x1, y1))
		require.NoError(t, err)
		assert.Equal(t, part.gone, result.Removed, name)
	}
}

func TestKernedNeighborsStay(t *testing.T) {
	shareEngine(t)
	file := plain("BT /F1 20 Tf 100 200 Td [(MILLER) 60 (, V) 80 (A) 80 (V)] TJ ET").file()
	check(t, file, ",VAV", around(t, file, "MILLER")...)
	check(t, file, "MILLER,VV", around(t, file, "A")...)
}

func TestCodesOfDifferentLengths(t *testing.T) {
	shareEngine(t)
	s := sheet{"/Font<</F 10 0 R>>", []string{"BT /F 10 Tf 100 200 Td (a\x81bc\x81\x40da) Tj ET"}, []string{
		"<</Type/Font/Subtype/Type0/BaseFont/X/Encoding 11 0 R/DescendantFonts[<</Type/Font/Subtype/CIDFontType0/BaseFont/X/DW 1000" +
			"/W[1 1 500 2 [600 700]]/CIDSystemInfo<</Registry(Adobe)/Ordering(Identity)/Supplement 0>>>>]/ToUnicode 12 0 R>>",
		object("/Type/CMap/CMapName/Own", "1 begincodespacerange <00> <80> endcodespacerange 1 begincodespacerange <8140> <9FFC> endcodespacerange "+
			"2 begincidrange <61> <61> 1 <63> <64> 2 endcidrange 1 begincidchar <8162> 77 endcidchar"),
		object("", "begincmap 4 beginbfchar <61> <0061> <8162> <0062> <63> <0063> <8140> <0065> endbfchar 1 beginbfchar <64> <0064> endbfchar endcmap"),
	}}
	result, err := openFile(t, s.file(), 1).strip(t, Box(105, 198, 115, 208))
	assert.NoError(t, err)
	assert.Contains(t, string(result.Content), "[<61> -1000 <6381406461>] TJ")
	result, err = openFile(t, s.file(), 1).strip(t, Box(115, 198, 121, 208))
	assert.NoError(t, err)
	assert.Contains(t, string(result.Content), "[<618162> -600 <81406461>] TJ")
	result, err = openFile(t, s.file(), 1).strip(t, Box(131, 198, 138, 208))
	assert.NoError(t, err)
	assert.Contains(t, string(result.Content), "[<618162638140> -700 <61>] TJ")
}
