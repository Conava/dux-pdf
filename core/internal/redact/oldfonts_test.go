package redact

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOperatorsThatDoNothingAreAccepted(t *testing.T) {
	number := func(n int) byte { return byte(n + 139) }
	const hsbw, oldMove, move, across, up, end = 13, 15, 21, 6, 7, 14
	for name, test := range map[string]struct {
		program []byte
		type1   bool
		damaged bool
	}{
		"dotsection":       {[]byte{number(10), number(20), move, 12, 0, number(5), across, number(6), up, end}, false, false},
		"a logical and":    {[]byte{number(10), number(20), move, number(1), number(1), 12, 3, number(5), across, end}, false, true},
		"15 at the start":  {[]byte{number(0), number(50), hsbw, number(0), number(0), oldMove, number(10), number(20), move, number(5), across, number(6), up, end}, true, false},
		"15 to a place":    {[]byte{number(0), number(50), hsbw, number(7), number(0), oldMove, number(10), number(20), move, number(5), across, number(6), up, end}, true, true},
		"15 with one more": {[]byte{number(0), number(50), hsbw, number(0), number(0), number(0), oldMove, number(5), across, end}, true, true},
	} {
		r := &run{ctx: t.Context(), work: maxWork}
		box, err := outlined(r, test.program, nil, nil, test.type1, nil, nil)
		if test.damaged {
			assert.Error(t, err, name)
			continue
		}
		require.NoError(t, err, name)
		assert.Equal(t, rect{10, 20, 15, 26}, box, name)
	}
}

func TestOnlyDefinitionsAreSkippedInTablesOfMeanings(t *testing.T) {
	const entry = " 1 beginbfchar <41> <0042> endbfchar "
	for text, readable := range map[string]bool{
		"/CIDSystemInfo <</Registry (A) def/Ordering (B) def/Supplement 0 def>> def" + entry: true,
		"/CIDSystemInfo << >> def" + entry:                                                   true,
		"/CIDSystemInfo <</Registry (A) def" + entry:                                         false,
		"/CIDSystemInfo <</Registry (A) put>> def" + entry:                                   false,
		"<<" + entry + ">>" + entry:                                                          false,
		"<</Registry (A) def" + entry + ">>" + entry:                                         false,
		"<</Registry (A) def/WMode 1 def>> def" + entry:                                      false,
		"<</Registry 1 def>> def" + entry:                                                    false,
		"<</Registry [<41>] def>> def" + entry:                                               false,
	} {
		r := &run{ctx: t.Context(), work: maxWork}
		found, ok := r.meanings([]byte(text))
		require.Equal(t, readable, ok, text)
		if readable {
			assert.Equal(t, map[int]String{0x41: {0, 0x42}}, found, text)
		}
	}
}

// A def between << and >> holds for the whole map, so text could go down although the font says across.
func TestADirectionBetweenDefinitionsIsNotSkipped(t *testing.T) {
	r := &run{ctx: t.Context(), work: maxWork}
	c, err := r.characterMap(&Stream{Dict{}, []byte("/CIDSystemInfo <</Registry (A) def /WMode 1 def>> def " +
		"1 begincodespacerange <00> <ff> endcodespacerange 1 begincidrange <00> <ff> 0 endcidrange")}, 0)
	assert.True(t, err != nil || c.vertical)
}

// The table of codes of such a font lists what the font once had, so nobody may take it for a new one.
func TestAFontWithItsOwnTableOfCodesIsNotANewOne(t *testing.T) {
	font := "<</Type/Font/Subtype/Type0/BaseFont/Other/Encoding 11 0 R/DescendantFonts[<</Type/Font/Subtype/CIDFontType2/BaseFont/Other/DW 600" +
		"/CIDSystemInfo<</Registry(Adobe)/Ordering(Identity)/Supplement 0>>>>]>>"
	codes := object("/Type/CMap", "begincmap 1 begincodespacerange <00> <ff> endcodespacerange 2 begincidrange <41> <42> 7 <51> <51> 9 endcidrange endcmap")
	before := openFile(t, sheet{"/Font<</F 10 0 R>>", []string{"BT /F 40 Tf 95 200 Td (AB) Tj ET"}, []string{font, codes}}.file(), 1).document()
	made, err := Renew(t.Context(), before)
	require.NoError(t, err)
	require.Len(t, made.Stuck, 1)
	seen, err := See(t.Context(), made.after(before), true)
	require.NoError(t, err)
	assert.Len(t, seen.Odd, 1)
}
