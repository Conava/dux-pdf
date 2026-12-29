package redact

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// In Helvetica of 10 points "Signed by " ends at 107.25, and "Thompson" is 47.24 wide.
var signedName = Box(107.4, 197, 154.3, 209)

func TestSpacesThatOnlyShowHowWideARemovedWordWasGoToo(t *testing.T) {
	const start = "BT /F1 10 Tf 60 200 Td "
	for name, content := range map[string]string{
		"behind it in one string":                 "(Signed by Thompson ) Tj",
		"several":                                 "(Signed by Thompson   ) Tj",
		"in a list":                               "[(Signed by Thompson) -20 ( )] TJ",
		"shown on their own":                      "(Signed by ) Tj (Thompson) Tj ( ) Tj",
		"with spacing of its own":                 "(Signed by ) Tj 1 Tw 0.5 Tc (Thompson ) Tj",
		"placed by a move":                        "(Signed by ) Tj 47.25 0 Td (Thompson) Tj 47.24 0 Td ( ) Tj",
		"placed by a matrix":                      "(Signed by Thompson) Tj 1 0 0 1 154.49 200 Tm ( ) Tj",
		"in a text of their own":                  "(Signed by Thompson) Tj ET BT /F1 10 Tf 154.49 200 Td ( ) Tj",
		"in front of a word placed on the line":   "(Signed by Thompson ) Tj 200 0 Td (today) Tj",
		"in front of a word in a text of its own": "(Signed by Thompson ) Tj ET BT /F1 10 Tf 300 200 Td (today) Tj",
		"in front of the next line":               "(Signed by Thompson ) Tj 0 -14 Td (next line) Tj",
		"in front of a line with leading":         "14 TL (Signed by Thompson ) Tj (next line) '",
	} {
		t.Run(name, func(t *testing.T) {
			result, err := openFile(t, plain(start+content+" ET").file(), 1).strip(t, signedName)
			require.NoError(t, err)
			out := string(result.Content)
			for _, telling := range []string{"-47", "47.24", "154.49", "<20", "( )", " Tw", " Tc"} {
				assert.NotContains(t, out, telling)
			}
		})
	}
}

func TestSpacesStayWhereSomethingIsBehindThem(t *testing.T) {
	const start = "BT /F1 10 Tf 60 200 Td "
	for name, content := range map[string]string{
		"a full stop":             "(Signed by Thompson.) Tj",
		"a word":                  "(Signed by Thompson of Leeds ) Tj",
		"a word shown on its own": "(Signed by Thompson ) Tj (today) Tj",
	} {
		t.Run(name, func(t *testing.T) {
			result, err := openFile(t, plain(start+content+" ET").file(), 1).strip(t, signedName)
			require.NoError(t, err)
			assert.Contains(t, string(result.Content), "-4724")
		})
	}
}

func TestSpacesElsewhereStay(t *testing.T) {
	content := "BT /F1 10 Tf 60 230 Td (above ) Tj 0 -30 Td (Signed by Thompson) Tj 0 -30 Td (below ) Tj ET BT /F1 10 Tf 20 200 Td (in front ) Tj ET"
	result, err := openFile(t, plain(content).file(), 1).strip(t, signedName)
	require.NoError(t, err)
	for _, kept := range []string{"(above ) Tj", "(below ) Tj", "(in front ) Tj"} {
		assert.Contains(t, string(result.Content), kept)
	}
}

// Office programs write their fonts into the file and number the letters, so only the table of meanings names a space.
func TestASpaceOfAFontWithNumberedLettersGoesWhenItsMeaningIsKnown(t *testing.T) {
	font := "<</Type/Font/Subtype/Type0/BaseFont/Go/Encoding/Identity-H/ToUnicode 11 0 R/DescendantFonts[<</Type/Font/Subtype/CIDFontType2" +
		"/BaseFont/Go/DW 500/CIDSystemInfo<</Registry(Adobe)/Ordering(Identity)/Supplement 0>>/CIDToGIDMap/Identity" + goDescriptor + ">>]>>"
	table := object("", "begincmap 1 begincodespacerange <0000> <FFFF> endcodespacerange 2 beginbfchar <0003> <0020> <003A> <0057> endbfchar endcmap")
	// "W ", a word of eight letters from 70 to 110, and a space.
	content := "BT /F 10 Tf 60 200 Td <003A0003> Tj <0037004B0052005000530056005200 51> Tj <0003> Tj ET"
	s := sheet{"/Font<</F 12 0 R>>", []string{content}, []string{goFile, table, font}}
	result, err := openFile(t, s.file(), 1).strip(t, Box(70.5, 197, 109.5, 209))
	require.NoError(t, err)
	out := string(result.Content)
	assert.NotContains(t, out, "-4000")
	assert.Equal(t, 1, strings.Count(out, "0003"), out)
}

func TestASpaceLeftOfARemovedWordThatIsReadFromTheRightGoes(t *testing.T) {
	table := object("", "begincmap 1 begincodespacerange <00> <FF> endcodespacerange 1 beginbfrange <61> <63> <05D0> endbfrange endcmap")
	s := sheet{"/Font<</F2 11 0 R>>", []string{"BT /F2 10 Tf 60 200 Td ( abc) Tj ET"}, []string{table, courierTo}}
	result, err := openFile(t, s.file(), 1).strip(t, Box(66.2, 197, 83.8, 209))
	require.NoError(t, err)
	assert.NotContains(t, string(result.Content), "<20")
}
