package typeset

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"go/build"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf16"

	"github.com/go-text/typesetting/font"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// testFonts is where go-text keeps Roboto and Amiri for its own tests.
func testFonts(t testing.TB) string {
	t.Helper()
	pkg, err := build.Import("github.com/go-text/typesetting/font", ".", build.FindOnly)
	require.NoError(t, err)
	return filepath.Join(pkg.Dir, "testdata")
}

// fakeFont has the shapes of Ubuntu Mono under another name and draws an H for every character in the ranges, which
// have to be in order.
func fakeFont(t testing.TB, name string, ranges ...[2]rune) map[string][]byte {
	t.Helper()
	tables := testFont(t, "UbuntuMono-R.ttf")
	face, err := font.ParseTTF(bytes.NewReader(writeFont(tables)))
	require.NoError(t, err)
	h, ok := face.NominalGlyph('H')
	require.True(t, ok)
	var groups []byte
	for _, r := range ranges {
		groups = append(groups, be(uint32(r[0]), uint32(r[1]), uint32(h))...)
	}
	tables["cmap"] = be(uint16(0), uint16(1), uint16(3), uint16(10), uint32(12),
		uint16(13), uint16(0), uint32(16+len(groups)), uint32(0), uint32(len(ranges)), groups)
	wide := be(utf16.Encode([]rune(name)))
	tables["name"] = be(uint16(0), uint16(2), uint16(30),
		uint16(3), uint16(1), uint16(0x409), uint16(1), uint16(len(wide)), uint16(0),
		uint16(3), uint16(1), uint16(0x409), uint16(4), uint16(len(wide)), uint16(0), wide)
	return tables
}

// newTestTypesetter knows Roboto, Amiri, the fonts in more and one that draws an H for every Chinese and
// Hebrew letter and for some emoji.
func newTestTypesetter(t testing.TB, more ...string) *typesetter {
	t.Helper()
	squares := folderWith(t, fakeFont(t, "Squares",
		[2]rune{0x5d0, 0x5ea}, [2]rune{'。', '。'}, [2]rune{0x4e00, 0x9fff}, [2]rune{0x1f400, 0x1f4be}, [2]rune{'😀', '😀'}))
	dir := testFonts(t)
	return newTypesetter(func() []string { return append(more, dir, squares) }, filepath.Join(t.TempDir(), "fonts"), "en")
}

func visual(l line) string {
	var out strings.Builder
	last := -1
	for _, g := range l.glyphs {
		if g.cluster != last {
			out.WriteRune(g.char)
		}
		last = g.cluster
	}
	return out.String()
}

// The exported functions keep the font list in the user's cache.
func TestMain(m *testing.M) {
	cache, err := os.MkdirTemp("", "typeset")
	if err == nil {
		err = os.Setenv("XDG_CACHE_HOME", cache)
	}
	if err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(cache)
	os.Exit(code)
}

func TestTextIsWrappedAndOrderedAsItIsRead(t *testing.T) {
	ts := newTestTypesetter(t)
	for _, tc := range []struct {
		name, text string
		fit        string // the box is exactly as wide as this text
		want       []string
	}{
		{"nothing typed yet", "", "x", []string{""}},
		{"between words", "one two three", "one two", []string{"one two", "three"}},
		{"spaces at the end of a line take no room", "one two    three", "one two", []string{"one two", "three"}},
		{"a word wider than the box", "abcdefgh ij", "abc", []string{"abc", "def", "gh", "ij"}},
		{"a box narrower than a letter", "WW", "i", []string{"W", "W"}},
		{"Chinese between any characters", "中文字符测试好的", "中文字符", []string{"中文字符", "测试好的"}},
		{"a Chinese full stop never starts a line", "中文字符。测试", "中文字符", []string{"中文字", "符。测试"}},
		{"empty lines, any kind of line end", "a\n\nb\r\nc\r", "xxx", []string{"a", "", "b", "c", ""}},
		{"a mark stays on its letter", "e\u0301e\u0301", "e\u0301", []string{"e", "e"}},
		{"Arabic in Latin text", "abc شمس ورد xyz", "", []string{"abc درو سمش xyz"}},
		{"numbers inside Arabic", "abc شمس 123 ورد xyz", "", []string{"abc درو 123 سمش xyz"}},
		{"numbers after Arabic", "call شمس 050 now", "", []string{"call 050 سمش now"}},
		{"a price after Hebrew", "abc שלום $50, 10% off", "", []string{"abc 10% ,$50 םולש off"}},
		{"a percentage after Arabic", "abc شمس 10% off", "", []string{"abc 10 سمش% off"}},
		{"a ligature is never cut", "ffiffi", "i", []string{"f", "f"}},
		{"Latin in Arabic text", "شمس abc def ورد", "", []string{"درو abc def سمش"}},
		{"Arabic wraps from the right", "شمس abc ورد", "شمس abc", []string{"abc سمش", "درو"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			width := 1e6
			if tc.fit != "" {
				fit, _, err := ts.arrange(tc.fit, 1e6)
				require.NoError(t, err)
				width = fit[0].width
			}
			lines, _, err := ts.arrange(tc.text, width)
			require.NoError(t, err)
			var got []string
			for _, l := range lines {
				got = append(got, visual(l))
			}
			assert.Equal(t, tc.want, got)
		})
	}
	t.Run("right-to-left paragraphs start at the right edge", func(t *testing.T) {
		// Each paragraph of one text goes by its own direction.
		r, err := ts.layout("abc\nشمس abc   ", 10, 200)
		require.NoError(t, err)
		assert.InDelta(t, 0.5, r.Bounds[0], 1.5)
		assert.InDelta(t, 199, r.Bounds[2], 2)
	})
}

func TestHeightAndBoundsFollowTheText(t *testing.T) {
	t.Run("a line covers every font in it and the main one", func(t *testing.T) {
		ts := newTestTypesetter(t)
		height := func(text string) float64 {
			r, err := ts.layout(text, 10, 1000)
			require.NoError(t, err)
			assert.Equal(t, "Roboto", r.Family)
			return r.Height
		}
		// Roboto rises 0.927 and drops 0.244 of the font size, Amiri 1.124 and 0.634.
		latin := 10 * (1900.0 + 500) / 2048
		assert.InDelta(t, latin, height(""), 0.01)
		assert.InDelta(t, latin, height("abc"), 0.01)
		assert.InDelta(t, 3*latin, height("a\n\nb"), 0.01)
		assert.InDelta(t, latin, height("中文"), 0.01, "a smaller font does not shrink the line")
		assert.InDelta(t, 10*(1.124+0.634), height("abc شمس"), 0.01)

		// As in Qt, a line of nothing but emoji is only as high as they are.
		ts = newTestTypesetter(t, "testdata")
		emoji := 10 * (2400.0 / 2048) * 109 / 128
		assert.InDelta(t, emoji, height("😀😀"), 0.01)
		assert.InDelta(t, latin, height("😀 "), 0.01)
		assert.InDelta(t, latin, height("a😀"), 0.01)
	})
	t.Run("bounds reach as far as the letters", func(t *testing.T) {
		ts := newTestTypesetter(t)
		bounds := func(text string) [4]float64 {
			r, err := ts.layout(text, 100, 1000)
			require.NoError(t, err)
			return r.Bounds
		}
		// The j of Roboto sticks out to the left and the H stands on the baseline, 92.8 below the top.
		j, h := bounds("j"), bounds("H")
		assert.Less(t, j[0], -2.0)
		assert.Less(t, j[1], h[1]-15)
		assert.InDelta(t, -100*1900.0/2048, h[1], 0.1)
		assert.InDelta(t, h[1]+100*1456.0/2048, h[3], 0.1)
		assert.Positive(t, h[0])
		both := bounds("j\nHHH")
		assert.InDelta(t, j[0], both[0], 0.01)
		assert.Greater(t, both[2], h[2]+100)
		assert.InDelta(t, h[1]-100*2400.0/2048, both[1], 0.1)
		assert.Zero(t, bounds(" \n "))
	})
}

// The same Chinese character is drawn differently in each region.
func TestTheRegionOfChineseCharactersComesFromTheTextThenTheSystem(t *testing.T) {
	var fonts []map[string][]byte
	for _, region := range []string{"SC", "TC", "HK", "JP", "KR"} {
		fonts = append(fonts, fakeFont(t, "Noto Sans CJK "+region,
			[2]rune{'か', 'か'}, [2]rune{'な', 'な'}, [2]rune{'カ', 'カ'}, [2]rune{'ㄅ', 'ㄅ'}, [2]rune{'漢', '漢'}, [2]rune{'한', '한'}))
	}
	dir := folderWith(t, fonts...)
	for _, tc := range []struct{ text, lang, want string }{
		{"漢かな", "zh_TW", "JP"},
		{"漢カ", "ko", "JP"},
		{"漢한", "ja", "KR"},
		{"漢ㄅ", "en", "TC"},
		{"漢", "ja_JP.UTF-8", "JP"},
		{"漢", "ko_KR.UTF-8", "KR"},
		{"漢", "zh_HK", "HK"},
		{"漢", "zh_MO", "HK"},
		{"漢", "zh_TW", "TC"},
		{"漢", "zh_Hant", "TC"},
		{"漢", "zh_CN", "SC"},
		{"漢", "en_US.UTF-8", "SC"},
	} {
		r, err := newTypesetter(func() []string { return []string{dir} }, filepath.Join(t.TempDir(), "fonts"), tc.lang).layout(tc.text, 10, 100)
		require.NoError(t, err)
		// Go is the built-in font, the main one here.
		assert.Equal(t, []string{"Go", "Noto Sans CJK " + tc.want}, r.Families, "%q with %q", tc.text, tc.lang)
	}
}

func TestWhatCannotBeLaidOutIsRefused(t *testing.T) {
	ts := newTestTypesetter(t)
	var missing *MissingError
	_, err := ts.layout("abc 中ไทย", 10, 100)
	require.ErrorAs(t, err, &missing)
	assert.Equal(t, 'ไ', missing.Char)

	// Invisible characters need no font.
	_, err = ts.layout("a\u200d\ufe0f\u2003\u3000\u00ad\u202bb\tc\x07", 10, 100)
	assert.NoError(t, err)

	nan, inf := math.NaN(), math.Inf(1)
	for _, box := range [][2]float64{{0, 100}, {-1, 100}, {nan, 100}, {1e9, 100}, {10, 0}, {10, nan}, {10, -5}, {0.001, 100}, {inf, 100}, {10, inf}, {10, 1e7}} {
		_, err := ts.layout("a", box[0], box[1])
		assert.Error(t, err, box)
	}
	_, err = ts.layout(strings.Repeat("a", MaxRunes+1), 10, 100)
	assert.ErrorIs(t, err, ErrTooLong)
}

func TestTheFontListIsKeptAndFollowsInstalledFonts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, cache := t.TempDir(), filepath.Join(t.TempDir(), "dpdf", "fonts")
		folders := func() []string { return []string{dir} }
		install := func(name string, mode os.FileMode) {
			data, err := os.ReadFile(filepath.Join(testFonts(t), name))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(dir, name), data, mode))
		}
		require.NoError(t, os.WriteFile(filepath.Join(dir, "broken.ttf"), []byte("OTTO\x00\x10 no font"), 0o644))

		ts := newTypesetter(folders, cache, "en")
		r, err := ts.layout("abc", 10, 100)
		require.NoError(t, err)
		assert.Equal(t, "Go", r.Family, "the built-in font when nothing is installed")

		install("Amiri-Regular.ttf", 0)
		time.Sleep(scanInterval)
		_, err = ts.layout("شمس", 10, 100)
		if os.Geteuid() != 0 {
			require.Error(t, err, "a font that can't be read")
		}
		require.NoError(t, os.Chmod(filepath.Join(dir, "Amiri-Regular.ttf"), 0o644))
		_, err = newTypesetter(folders, cache, "en").layout("شمس", 10, 100)
		require.NoError(t, err, "it can be read after a restart")
		time.Sleep(scanInterval)
		_, err = ts.layout("شمس", 10, 100)
		require.NoError(t, err, "and while the app runs")

		install("Roboto-Regular.ttf", 0o644)
		r, err = newTypesetter(folders, cache, "en").layout("abc", 10, 100)
		require.NoError(t, err)
		assert.Equal(t, "Roboto", r.Family)
		require.NoError(t, os.Remove(filepath.Join(dir, "Roboto-Regular.ttf")))
		_, err = newTypesetter(folders, cache, "en").layout("abc شمس", 10, 100)
		require.NoError(t, err)
	})
}

func TestADamagedFontListIsBuiltAgain(t *testing.T) {
	dir, index := testFonts(t), filepath.Join(t.TempDir(), "fonts")
	try := func() (Result, error) {
		return newTypesetter(func() []string { return []string{dir} }, index, "en").layout("abc شمس", 10, 100)
	}
	want, err := try()
	require.NoError(t, err)
	good, err := os.ReadFile(index)
	require.NoError(t, err)

	damaged := map[string][]byte{"empty": {}, "text": []byte("garbage"), "cut off": good[:len(good)/2]}
	for i := range 40 {
		data := bytes.Clone(good)
		data[i*len(data)/40] ^= 0x15
		damaged[fmt.Sprintf("byte %d", i*len(data)/40)] = data
	}
	for name, data := range damaged {
		require.NoError(t, os.WriteFile(index, data, 0o600))
		got, err := try()
		require.NoError(t, err, name)
		assert.Equal(t, want, got, name)
		repaired, err := os.ReadFile(index)
		require.NoError(t, err)
		assert.Equal(t, good, repaired, name)
	}

	require.NoError(t, os.Remove(index))
	require.NoError(t, os.Mkdir(index, 0o700))
	got, err := try()
	require.NoError(t, err, "a list that can be neither read nor written")
	assert.Equal(t, want, got)
}

// Which picture of testdata/emoji.ttf it is can be told by its amount of green.
var testPictures = map[uint8]string{
	30: "1", 50: "©", 60: "❤", 70: "😀", 80: "👍", 100: "👩", 110: "👧", 140: "🖥", 170: "1️⃣", 180: "👍🏽", 190: "👩‍👧", 200: "🇩🇪",
}

func TestEmojiAreShownAsPictures(t *testing.T) {
	ts := newTestTypesetter(t, "testdata")
	for _, tc := range []struct {
		name, text string
		pictures   []string
		outlines   bool
	}{
		{"even if a font has an outline", "😀", []string{"😀"}, false},
		{"signs and digits stay text", "a©1", nil, true},
		{"unless the emoji selector follows", "©️1️", []string{"©", "1"}, false},
		{"keycap", "1️⃣", []string{"1️⃣"}, false},
		{"skin tone", "👍👍🏽", []string{"👍", "👍🏽"}, false},
		{"family", "👩‍👧👩👧", []string{"👩‍👧", "👩", "👧"}, false},
		{"joined emoji the font has only one by one", "👍‍👧", []string{"👍", "👧"}, false},
		{"flag", "🇩🇪", []string{"🇩🇪"}, false},
		{"the text selector asks for the outline", "😀\ufe0e", nil, true},
		{"a text character that only exists as a picture", "🖥", []string{"🖥"}, false},
		{"an unusable picture gives way to the outline", "💩💾", nil, true},
		{"in Hebrew text", "ש 👩‍👧👍 ש", []string{"👍", "👩‍👧"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := ts.layout(tc.text, 10, 1000)
			require.NoError(t, err)
			var got []string
			for _, p := range r.Pictures {
				img, err := png.Decode(bytes.NewReader(p.PNG))
				require.NoError(t, err)
				got = append(got, testPictures[color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA).G])
			}
			assert.Equal(t, tc.pictures, got)
			assert.Equal(t, tc.outlines, bytes.Contains(r.Path, []byte("f\n")))
		})
	}
	var missing *MissingError
	for _, text := range []string{"👍🦊", "👍\u200d🦊"} {
		_, err := ts.layout(text, 10, 1000)
		require.ErrorAs(t, err, &missing, text)
		assert.Equal(t, '🦊', missing.Char)
	}

	// Without a color font the outline is used, and it has no skin tone.
	ts = newTestTypesetter(t)
	plain, err := ts.layout("👍a", 10, 1000)
	require.NoError(t, err)
	toned, err := ts.layout("👍🏽a", 10, 1000)
	require.NoError(t, err)
	assert.Equal(t, plain, toned)
	assert.Empty(t, plain.Pictures)
}

func TestPicturesStandOnTheBaselineAndAreStoredOnce(t *testing.T) {
	ts := newTestTypesetter(t, "testdata")
	alone, err := ts.layout("😀", 100, 1000)
	require.NoError(t, err)
	r, err := ts.layout("a😀😀\nשa", 100, 1000)
	require.NoError(t, err)
	assert.Equal(t, []string{"Roboto", "Squares", "Test Emoji"}, r.Families)
	require.Len(t, r.Pictures, 2)
	a, b := r.Pictures[0], r.Pictures[1]
	assert.Same(t, &a.PNG[0], &b.PNG[0])
	// 136 by 128 pixels, 101 of them above the baseline, drawn as high as the font size.
	// The a before it is 1114 of 2048 wide.
	assert.InDelta(t, alone.Pictures[0].X+100*1114.0/2048, a.X, 0.01)
	assert.InDelta(t, 106.25, a.W, 0.01)
	assert.InDelta(t, 100, a.H, 0.01)
	assert.InDelta(t, -100*1900.0/2048-100*27.0/128, a.Y, 0.01)
	assert.InDelta(t, a.W, b.X-a.X, 0.5)

	size := func(fontSize float64) int {
		r, err := ts.layout("😀", fontSize, 1000)
		require.NoError(t, err)
		config, err := png.DecodeConfig(bytes.NewReader(r.Pictures[0].PNG))
		require.NoError(t, err)
		return config.Width
	}
	assert.Equal(t, 40, size(8), "the small picture is sharp enough for small text")
	assert.Equal(t, 136, size(12))
	assert.Equal(t, 136, size(500), "the largest there is")

	_, err = ts.layout(strings.Repeat("😀", maxPictures), 10, 1000)
	require.NoError(t, err)
	_, err = ts.layout(strings.Repeat("😀", maxPictures+1), 10, 1000)
	assert.ErrorIs(t, err, ErrTooManyPictures)
}

// colorFont is testdata/color.ttf, the only font besides the built-in one.
func colorFont(t testing.TB) map[string][]byte {
	data, err := os.ReadFile("testdata/color.ttf")
	require.NoError(t, err)
	return readTables(data)
}

func picture(t *testing.T, r Result) image.Image {
	t.Helper()
	require.Len(t, r.Pictures, 1)
	img, err := png.Decode(bytes.NewReader(r.Pictures[0].PNG))
	require.NoError(t, err)
	return img
}

func TestLayersOfPaintAreDrawnAsPictures(t *testing.T) {
	ts := typesetterWith(t, colorFont(t))
	type at struct {
		x, y int
		want color.NRGBA
	}
	var (
		red    = color.NRGBA{255, 0, 0, 255}
		blue   = color.NRGBA{0, 0, 255, 255}
		green  = color.NRGBA{0, 255, 0, 255}
		yellow = color.NRGBA{255, 255, 0, 255}
		purple = color.NRGBA{127, 0, 128, 255}
		none   = color.NRGBA{}
	)
	for _, tc := range []struct {
		name, text string
		points     []at
	}{
		{"layers", "😀", []at{{40, 120, blue}, {120, 40, red}, {40, 40, red}}},
		{"linear gradient", "😁", []at{{0, 80, red}, {80, 20, purple}, {159, 140, blue}}},
		{"radial gradient", "😂", []at{{80, 80, color.NRGBA{253, 253, 253, 255}}, {80, 40, color.NRGBA{126, 126, 126, 255}}, {2, 2, color.NRGBA{0, 0, 0, 255}}}},
		{"sweep gradient", "😃", []at{{155, 78, red}, {5, 80, purple}, {155, 81, blue}}},
		{"a transform", "😄", []at{{120, 40, blue}, {40, 120, none}, {40, 40, none}}},
		{"multiply", "😅", []at{{80, 80, green}}},
		{"cutting out", "😆", []at{{40, 120, none}, {120, 40, red}}},
		{"version 0", "😇", []at{{40, 120, yellow}, {120, 40, green}}},
		// Fading into a transparent black must not darken the color on the way.
		{"a transparent stop", "😊", []at{{80, 80, color.NRGBA{255, 0, 0, 127}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := ts.layout(tc.text, 100, 1000)
			require.NoError(t, err)
			img := picture(t, r)
			assert.Equal(t, image.Rect(0, 0, 160, 160), img.Bounds())
			for _, p := range tc.points {
				got := color.NRGBAModel.Convert(img.At(p.x, p.y)).(color.NRGBA)
				near := func(a, b uint8) bool { return math.Abs(float64(a)-float64(b)) <= 4 }
				assert.True(t, near(got.R, p.want.R) && near(got.G, p.want.G) && near(got.B, p.want.B) && near(got.A, p.want.A),
					"at %d,%d: %v, not %v", p.x, p.y, got, p.want)
			}
		})
	}
}

func TestAPaintedEmojiStandsOnTheBaselineAndIsStoredOnce(t *testing.T) {
	ts := typesetterWith(t, colorFont(t))
	r, err := ts.layout("Hello 😀", 100, 1000)
	require.NoError(t, err)
	require.Len(t, r.Pictures, 1)
	p := r.Pictures[0]
	assert.InDelta(t, 100, p.W, 0.01)
	assert.InDelta(t, 100, p.H, 0.01)
	lines, _, err := ts.arrange("Hello 😀", 10*em)
	require.NoError(t, err)
	// The font reaches a tenth of its size below the baseline.
	assert.InDelta(t, -lines[0].baseline/10-10, p.Y, 0.01)

	r, err = ts.layout("😀 😀", 100, 1000)
	require.NoError(t, err)
	require.Len(t, r.Pictures, 2)
	assert.Same(t, &r.Pictures[0].PNG[0], &r.Pictures[1].PNG[0])
	again, err := ts.layout("😀", 12, 1000)
	require.NoError(t, err)
	assert.Same(t, &r.Pictures[0].PNG[0], &again.Pictures[0].PNG[0])
	ts.trim()
	assert.Empty(t, ts.painted)
}

func TestPaintThatGoesOnForeverEnds(t *testing.T) {
	ts := typesetterWith(t, colorFont(t))
	start := time.Now()
	// The first has an outline to fall back to, the second none.
	for _, text := range []string{"😈", "😉"} {
		r, err := ts.layout(text, 100, 1000)
		require.NoError(t, err, text)
		assert.Empty(t, r.Pictures, text)
		assert.Contains(t, string(r.Path), "f\n", text)
	}
	assert.Less(t, time.Since(start), 10*time.Second)
}

func TestADamagedColorTableLeavesTheOutline(t *testing.T) {
	for name, damage := range map[string]func(map[string][]byte){
		"cut off":    func(f map[string][]byte) { f["COLR"] = f["COLR"][:len(f["COLR"])/2] },
		"no palette": func(f map[string][]byte) { f["CPAL"] = f["CPAL"][:4] },
		"a palette too short": func(f map[string][]byte) {
			f["CPAL"] = be(uint16(0), uint16(1), uint16(1), uint16(1), uint32(14), uint16(0), uint32(0xff))
		},
	} {
		t.Run(name, func(t *testing.T) {
			font := colorFont(t)
			damage(font)
			// 😈 has an outline, 😁 none.
			r, err := typesetterWith(t, font).layout("😈😁", 100, 1000)
			require.NoError(t, err)
			assert.Empty(t, r.Pictures)
			assert.Contains(t, string(r.Path), "f\n")
		})
	}
}

func TestAnSVGFontUsesItsOutlines(t *testing.T) {
	font := fakeFont(t, "Vector Emoji", [2]rune{'😀', '😀'})
	font["SVG "] = be(uint16(0), uint32(10), uint32(0), uint16(0))
	r, err := typesetterWith(t, font).layout("😀", 100, 1000)
	require.NoError(t, err)
	assert.Empty(t, r.Pictures)
	assert.Contains(t, string(r.Path), "f\n")
	assert.Equal(t, []string{"Go", "Vector Emoji"}, r.Families)

	// The color font's glyphs without an outline stand for SVG glyphs without one.
	empty := colorFont(t)
	delete(empty, "COLR")
	delete(empty, "CPAL")
	empty["SVG "] = font["SVG "]
	ts := typesetterWith(t, empty)
	box, err := ts.layout("😀", 100, 1000)
	require.NoError(t, err)
	assert.Empty(t, box.Pictures)
	assert.Contains(t, string(box.Path), "f\n")
	// The character no font lists is still refused.
	_, err = ts.layout("🦊", 100, 1000)
	var missing *MissingError
	require.ErrorAs(t, err, &missing)
}

func TestKeptResultsAreLimited(t *testing.T) {
	ts := newTypesetter(nil, "", "en")
	for i := range maxKept + 5 {
		ts.keep(kept{box{size: float64(i)}, Result{Path: make([]byte, 10)}})
	}
	require.Len(t, ts.recent, maxKept)
	assert.Equal(t, 5.0, ts.recent[0].size, "the oldest go first")

	ts.keep(kept{box{size: maxKept + 10}, Result{Path: make([]byte, maxKeptOutline-15)}})
	assert.Len(t, ts.recent, 2)
	ts.keep(kept{box{size: maxKept + 11}, Result{Path: make([]byte, maxKeptOutline+1)}})
	assert.Empty(t, ts.recent, "a huge one is not kept")
}

func TestLayoutFromSeveralGoroutines(t *testing.T) {
	ts := newTestTypesetter(t)
	want, err := ts.layout("abc شمس", 10, 40)
	require.NoError(t, err)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for n := range 50 {
				_, err := ts.layout(strings.Repeat("x", n), float64(10+i), 40)
				assert.NoError(t, err)
				if n%10 == 0 {
					ts.trim()
				}
				got, err := ts.layout("abc شمس", 10, 40)
				assert.NoError(t, err)
				assert.Equal(t, want, got)
			}
		})
	}
	wg.Wait()
}

func chinese(n int) string {
	runes := make([]rune, n)
	for i := range runes {
		runes[i] = rune(0x4e00 + i*7)
	}
	return string(runes)
}

func TestOutlinesStaySmall(t *testing.T) {
	for _, tc := range []struct {
		text  string
		limit int
	}{
		{strings.Repeat("The quick brown fox jumps over the lazy dog, twice. ", 10)[:480], 10_000},
		{chinese(480), 160_000},
	} {
		r, err := Layout(tc.text, 12, 400)
		if missing := (*MissingError)(nil); errors.As(err, &missing) {
			pdftest.Missing(t, "a font for "+string(missing.Char))
		}
		require.NoError(t, err)
		Trim()
		again, err := Layout(tc.text, 12, 400)
		require.NoError(t, err)
		assert.Equal(t, r, again, "after the fonts were freed")
		var out bytes.Buffer
		z := zlib.NewWriter(&out)
		_, err = z.Write(r.Path)
		require.NoError(t, err)
		require.NoError(t, z.Close())
		t.Logf("%d bytes, %d compressed", len(r.Path), out.Len())
		assert.Less(t, out.Len(), tc.limit)
	}
}

func BenchmarkLayout(b *testing.B) {
	for name, text := range map[string]string{
		"latin":   strings.Repeat("The quick brown fox jumps over the lazy dog. ", 12)[:500],
		"chinese": chinese(500),
		"emoji":   strings.Repeat("Text 😀👍🏽 and 👩‍👩‍👧 with 🇩🇪 ❤️ ", 15),
		"mixed":   strings.Repeat("Latin, 中文混排测试。 مرحبا بالعالم 123 שלום Привет ", 11),
	} {
		b.Run(name, func(b *testing.B) {
			if _, err := Layout(text, 12, 100); err != nil {
				b.Skip(err)
			}
			for i := 0; b.Loop(); i++ {
				_, err := Layout(text, 12, 400+float64(i)/1000)
				require.NoError(b, err)
			}
		})
	}
}
