package typeset

import (
	"bytes"
	"encoding/binary"
	"maps"
	"os"
	"path/filepath"
	"slices"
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
	scripts := be(uint16(1), []byte("DFLT"), uint16(8), uint16(4), uint16(0), uint16(0), uint16(0xffff), uint16(1), uint16(0))
	features := be(uint16(1), []byte("ccmp"), uint16(8), uint16(0), uint16(1), uint16(0))
	lookups := be(uint16(1), uint16(4), uint16(1), uint16(0), uint16(1), uint16(8),
		uint16(1), uint16(6), int16(-1), uint16(1), uint16(1), uint16(1))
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
// one local and one global program to call, and variations of one region if asked for.
func cff2Table(glyphs int, program []byte, variable bool) []byte {
	programs := slices.Repeat([][]byte{square}, glyphs)
	programs[1] = program
	number := func(v int) []byte { return be(byte(29), uint32(v)) }

	const dictSize = 19
	global, chars := cffIndex(square), cffIndex(programs...)
	private := append(number(6), 19) // the local programs follow right behind it
	charsAt := 5 + dictSize + len(global)
	privateAt := charsAt + len(chars)
	body := slices.Concat(global, chars, private, cffIndex(square))
	fontsAt := 5 + dictSize + len(body)
	body = append(body, cffIndex(slices.Concat(number(len(private)), number(privateAt), []byte{18}))...)
	variationsAt := 0
	if variable {
		variationsAt = 5 + dictSize + len(body)
		regions := be(uint16(1), uint16(1), int16(0), int16(1<<14), int16(1<<14))
		store := be(uint16(1), uint32(12), uint16(1), uint32(12+len(regions)), regions, uint16(0), uint16(0), uint16(1), uint16(0))
		body = append(body, be(uint16(len(store)), store)...)
	}
	dict := slices.Concat(number(charsAt), []byte{17}, number(fontsAt), []byte{12, 36}, number(variationsAt), []byte{24})
	return slices.Concat(be(byte(2), byte(0), byte(5), uint16(len(dict))), dict, body)
}

func TestAFontThatWouldLosePartsOfLettersIsNotUsed(t *testing.T) {
	const zero, hstem, hintmask, blend, callLocal, callGlobal = 139, 1, 19, 16, 10, 29
	// 5 hints with one delta for each of their 10 numbers. Their mask, 28, would read the call as part of a number.
	blended := append(bytes.Repeat([]byte{zero}, 20), zero+10, blend, hstem)
	for _, tc := range []struct {
		name    string
		program []byte
		blends  bool   // only a variable font can
		family  string // Go is the built-in font
	}{
		{"no call", square, false, "Roboto"},
		{"local call", []byte{zero - 107, callLocal}, false, "Go"},
		{"global call", []byte{zero - 107, callGlobal}, false, "Go"},
		{"hint mask that looks like a call", slices.Concat([]byte{zero, zero, hstem, hintmask, callLocal}, square), false, "Roboto"},
		{"call behind the mask of blended hints", slices.Concat(blended, []byte{hintmask, 28, callLocal}, square), true, "Go"},
		{"variable font without a call", square, true, "Roboto"},
		{"blended hints without a call", slices.Concat(blended, []byte{hintmask, 28}, square), true, "Roboto"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			font := testFont(t, "Roboto-Regular.ttf")
			font["CFF2"] = cff2Table(int(binary.BigEndian.Uint16(font["maxp"][4:])), tc.program, tc.blends)
			font["cmap"] = oneCharacter(1)
			for _, table := range []string{"glyf", "loca", "GSUB", "GPOS"} {
				delete(font, table)
			}
			r, err := typesetterWith(t, font).layout("a", 10, 100)
			require.NoError(t, err)
			assert.Equal(t, tc.family, r.Family)
			// The made-up variable fonts have no axes, and nothing of them gets drawn.
			if !tc.blends || tc.family == "Go" {
				assert.Contains(t, string(r.Path), "f\n")
			}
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
