package typeset

import (
	"bytes"
	"encoding/binary"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/image/font/gofont/goregular"
)

// be writes numbers in the size of their type, and byte slices as they are.
func be(values ...any) []byte {
	var out bytes.Buffer
	for _, v := range values {
		if err := binary.Write(&out, binary.BigEndian, v); err != nil {
			panic(err)
		}
	}
	return out.Bytes()
}

func readTables(font []byte) map[string][]byte {
	tables := map[string][]byte{}
	for i := range int(binary.BigEndian.Uint16(font[4:])) {
		entry := font[12+16*i:]
		at := binary.BigEndian.Uint32(entry[8:])
		tables[string(entry[:4])] = font[at : at+binary.BigEndian.Uint32(entry[12:])]
	}
	return tables
}

func writeFont(tables map[string][]byte) []byte {
	head := be(uint32(0x10000), uint16(len(tables)), uint16(0), uint16(0), uint16(0))
	at := 12 + 16*len(tables)
	var body []byte
	for _, name := range slices.Sorted(maps.Keys(tables)) {
		head = append(head, be([]byte(name), uint32(0), uint32(at+len(body)), uint32(len(tables[name])))...)
		body = append(body, tables[name]...)
	}
	return append(head, body...)
}

func testFont(t testing.TB, name string) map[string][]byte {
	data, err := os.ReadFile(filepath.Join(testFonts(t), name))
	require.NoError(t, err)
	return readTables(data)
}

func folderWith(t testing.TB, fonts ...map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	for i, font := range fonts {
		require.NoError(t, os.WriteFile(filepath.Join(dir, string(rune('a'+i))+".ttf"), writeFont(font), 0o644))
	}
	return dir
}

func typesetterIn(t testing.TB, dir string) *typesetter {
	return newTypesetter(func() []string { return []string{dir} }, filepath.Join(t.TempDir(), "fonts"), "en")
}

func typesetterWith(t testing.TB, fonts ...map[string][]byte) *typesetter {
	t.Helper()
	return typesetterIn(t, folderWith(t, fonts...))
}

// oneCharacter maps 中 to the given glyph and a to glyph 2.
func oneCharacter(glyph uint32) []byte {
	groups := be(uint32('a'), uint32('a'), uint32(2), uint32('中'), uint32('中'), glyph)
	return be(uint16(0), uint16(1), uint16(3), uint16(10), uint32(12), uint16(12), uint16(0), uint32(16+len(groups)), uint32(0), uint32(2), groups)
}

// removing is a GSUB table that replaces glyph 1 by glyph 0 in all text.
func removing() []byte {
	return substitution(1, be(uint16(1), uint16(6), int16(-1), uint16(1), uint16(1), uint16(1)))
}

// callingItself is a GSUB table with a rule for glyph 40 that applies the same rule again.
func callingItself() []byte {
	return substitution(5, be(uint16(3), uint16(1), uint16(1), uint16(12), uint16(0), uint16(0), uint16(1), uint16(1), uint16(40)))
}

// substitution is a GSUB table with one rule for all text.
func substitution(kind uint16, rule []byte) []byte {
	scripts := be(uint16(1), []byte("DFLT"), uint16(8), uint16(4), uint16(0), uint16(0), uint16(0xffff), uint16(1), uint16(0))
	features := be(uint16(1), []byte("ccmp"), uint16(8), uint16(0), uint16(1), uint16(0))
	lookups := be(uint16(1), uint16(4), kind, uint16(0), uint16(1), uint16(8), rule)
	return be(uint32(0x10000), uint16(10), uint16(10+len(scripts)), uint16(10+len(scripts)+len(features)), scripts, features, lookups)
}

func cffIndex(items ...[]byte) []byte {
	out := be(uint32(len(items)))
	if len(items) == 0 {
		return out
	}
	out = append(out, 4)
	at := uint32(1)
	for _, item := range items {
		out = append(out, be(at)...)
		at += uint32(len(item))
	}
	return slices.Concat(out, be(at), slices.Concat(items...))
}

var square = []byte{139, 139, 21, 239, 6, 239, 7, 39, 6} // rmoveto, hlineto, vlineto, hlineto

// cff2Table makes a CFF2 table in which glyph 1 has the given program and the others are squares. There is
// one local and one global program to call.
func cff2Table(glyphs int, program []byte) []byte {
	programs := slices.Repeat([][]byte{square}, glyphs)
	programs[1] = program
	number := func(v int) []byte { return be(byte(29), uint32(v)) }

	const dictSize = 13
	global, chars := cffIndex(square), cffIndex(programs...)
	private := append(number(6), 19) // the local programs follow right behind it
	charsAt := 5 + dictSize + len(global)
	privateAt := charsAt + len(chars)
	body := slices.Concat(global, chars, private, cffIndex(square))
	fontsAt := 5 + dictSize + len(body)
	body = append(body, cffIndex(slices.Concat(number(len(private)), number(privateAt), []byte{18}))...)
	dict := slices.Concat(number(charsAt), []byte{17}, number(fontsAt), []byte{12, 36})
	return slices.Concat(be(byte(2), byte(0), byte(5), uint16(len(dict))), dict, body)
}

// drawnWith is Roboto with one letter, a, whose CFF2 program is the given one.
func drawnWith(t testing.TB, program []byte) map[string][]byte {
	font := testFont(t, "Roboto-Regular.ttf")
	font["CFF2"] = cff2Table(int(binary.BigEndian.Uint16(font["maxp"][4:])), program)
	font["cmap"] = oneCharacter(1)
	binary.BigEndian.PutUint32(font["cmap"][12+16+8:], 1)
	for _, table := range []string{"glyf", "loca", "GSUB", "GPOS"} {
		delete(font, table)
	}
	return font
}

const zero, callLocal, callGlobal = 139, 10, 29

func TestLettersAreDrawnWhole(t *testing.T) {
	for name, tc := range map[string]struct {
		program []byte
		squares int
	}{
		"no call":     {square, 1},
		"local call":  {slices.Concat(square, []byte{zero - 107, callLocal}, square), 3},
		"global call": {slices.Concat(square, []byte{zero - 107, callGlobal}, square), 3},
		"empty":       {nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			r, err := typesetterWith(t, drawnWith(t, tc.program)).layout("a", 10, 100)
			require.NoError(t, err)
			assert.Equal(t, []string{"Roboto"}, r.Families)
			assert.Equal(t, tc.squares, strings.Count(string(r.Path), "m\n")-strings.Count(string(r.Path), "cm\n"))
		})
	}
}

// go-text reports the first of these when the letter is drawn, and leaves out the others without a word.
func TestAFontWithALetterThatCannotBeReadGivesWay(t *testing.T) {
	// glyphs makes a font whose only letter, a, is glyph 1 and has the given data. Glyph 2 has the second one.
	glyphs := func(first, second []byte) map[string][]byte {
		font := drawnWith(t, nil)
		delete(font, "CFF2")
		font["head"][51] = 1 // long offsets
		font["glyf"] = slices.Concat(first, second)
		font["loca"] = be(uint32(0), uint32(0), uint32(len(first)))
		for range binary.BigEndian.Uint16(font["maxp"][4:]) - 2 {
			font["loca"] = append(font["loca"], be(uint32(len(font["glyf"])))...)
		}
		return font
	}
	cut := be(int16(1), make([]byte, 8), uint16(200)) // one contour of 201 points that aren't there
	for name, font := range map[string]map[string][]byte{
		"CFF2":      drawnWith(t, []byte{callLocal}),
		"glyf":      glyphs(cut, nil),
		"component": glyphs(be(int16(-1), make([]byte, 8), uint16(2), uint16(2), uint16(0)), cut),
	} {
		t.Run(name, func(t *testing.T) {
			r, err := typesetterWith(t, font).layout("a", 10, 100)
			require.NoError(t, err)
			assert.Equal(t, []string{"Go"}, r.Families)
			assert.Contains(t, string(r.Path), "f\n")
		})
	}
}

// go-text panics over each of these, when fonts are listed, loaded or laid out.
func TestADamagedFontGivesWayToAnother(t *testing.T) {
	for name, damage := range map[string]func(font map[string][]byte){
		"cmap": func(font map[string][]byte) {
			// One segment for a, with an odd distance to its glyphs that lies before the table.
			font["cmap"] = be(uint16(0), uint16(1), uint16(3), uint16(1), uint32(12),
				uint16(4), uint16(32), uint16(0), uint16(4), uint16(0), uint16(0), uint16(0),
				uint16('a'), uint16(0xffff), uint16(0), uint16('a'), uint16(0xffff), uint16(0), uint16(1), uint16(2), uint16(0))
		},
		"loca": func(font map[string][]byte) { font["loca"][4] = 0x7f },   // a glyph that ends before it starts
		"GSUB": func(font map[string][]byte) { font["GSUB"][133] = 0xff }, // the number of a rule that does not exist
		"GPOS": func(font map[string][]byte) { font["GPOS"][45] = 0xff },
		// An installed Go font must not stand in for the built-in one: it can be broken or disappear.
		"an installed Go font": func(font map[string][]byte) {
			clear(font)
			maps.Copy(font, readTables(goregular.TTF))
			font["head"] = font["head"][:4] // enough to be listed, not to be loaded
		},
	} {
		t.Run(name, func(t *testing.T) {
			font := testFont(t, "Roboto-Regular.ttf")
			damage(font)
			ts := typesetterWith(t, font)
			for _, text := range []string{"office other text", "office other text", "more"} {
				r, err := ts.layout(text, 10, 100)
				require.NoError(t, err)
				assert.Equal(t, []string{"Go"}, r.Families)
				assert.Contains(t, string(r.Path), "f\n")
			}
		})
	}
}

func TestARuleThatCallsItselfEnds(t *testing.T) {
	font := testFont(t, "Roboto-Regular.ttf")
	font["cmap"] = oneCharacter(40)
	font["GSUB"] = callingItself()
	r, err := typesetterWith(t, font).layout("中中中", 10, 100)
	require.NoError(t, err)
	assert.Equal(t, []string{"Roboto"}, r.Families)
	assert.Equal(t, 3, strings.Count(string(r.Path), "f\n"))
}

func TestAnInvisibleCharacterDoesNotCostAFontWithoutASpace(t *testing.T) {
	font := testFont(t, "Roboto-Regular.ttf")
	font["cmap"] = oneCharacter(40)
	r, err := typesetterWith(t, font).layout("中\u200d中", 10, 100)
	require.NoError(t, err)
	assert.Equal(t, []string{"Roboto"}, r.Families)
	assert.Equal(t, 2, strings.Count(string(r.Path), "f\n"))
}

func TestAFontWithoutAGlyphForACharacterGivesWay(t *testing.T) {
	second := testFont(t, "UbuntuMono-R.ttf")
	second["cmap"] = oneCharacter(40)
	delete(second, "GSUB")
	for name, change := range map[string]func(font map[string][]byte){
		"listed but missing": func(font map[string][]byte) { font["cmap"] = oneCharacter(0) },
		"removed by a rule":  func(font map[string][]byte) { font["GSUB"] = removing() },
	} {
		t.Run(name, func(t *testing.T) {
			first := testFont(t, "Roboto-Regular.ttf")
			first["cmap"] = oneCharacter(1)
			delete(first, "GSUB")
			change(first)
			r, err := typesetterWith(t, first, second).layout("中", 10, 100)
			require.NoError(t, err)
			assert.Contains(t, r.Families, "Ubuntu Mono")
			assert.Contains(t, string(r.Path), "f\n")
		})
	}
}

func TestTrimFreesTheFontsAndTriesUnreadableOnesAgain(t *testing.T) {
	t.Run("frees", func(t *testing.T) {
		ts := newTestTypesetter(t, "testdata")
		want, err := ts.layout("abc شمس 😀", 10, 100)
		require.NoError(t, err)
		ts.trim()
		assert.Empty(t, ts.recent)
		for _, f := range ts.fonts.families {
			assert.Nil(t, f.face, f.name)
		}
		got, err := ts.layout("abc شمس 😀", 10, 100)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	})
	t.Run("tries again", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can read everything")
		}
		dir := folderWith(t, testFont(t, "Roboto-Regular.ttf"))
		ts, path := typesetterIn(t, dir), filepath.Join(dir, "a.ttf")
		family := func(text string) string {
			r, err := ts.layout(text, 10, 100)
			require.NoError(t, err)
			return r.Family
		}
		require.Equal(t, "Roboto", family("a"))
		ts.trim()
		require.NoError(t, os.Chmod(path, 0))
		require.Equal(t, "Go", family("b"))
		require.NoError(t, os.Chmod(path, 0o644))
		ts.trim()
		assert.Equal(t, "Roboto", family("c"))
	})
}
