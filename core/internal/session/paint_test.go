package session

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
)

// lines is a page of Helvetica in 12 points: each line starts at x 60, the first at y 700, 30 points apart. before is
// drawn under them.
func lines(before string, text ...string) []byte {
	content := before
	for i, line := range text {
		content += fmt.Sprintf(" BT /F1 12 Tf 60 %d Td (%s) Tj ET", 700-30*i, line)
	}
	return pageWith("", content)
}

// pageWith is that page with more entries and another content.
func pageWith(entries, content string) []byte {
	return written("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R"+entries+"/MediaBox[0 0 595 842]/Resources<</Font<</F1 "+plainFont+">>/XObject<</Im1 5 0 R>>>>/Contents 4 0 R>>",
		stream("", content),
		stream("/Type/XObject/Subtype/Image/Width 1/Height 1/ColorSpace/DeviceGray/BitsPerComponent 8", "\xc0"))
}

const sentenceWithName = "Please ask Thompson about it today."

// fixRoll makes all random choices the same: 0 gives the shortest box, 1 the longest.
func fixRoll(t *testing.T, value float64) {
	old := roll
	roll = func() float64 { return value }
	t.Cleanup(func() { roll = old })
}

type wordOnPage struct {
	area          [4]float64 // as a text selection marks it
	before, after [4]float64 // the letters that stay next to it
}

// wordsOn finds each place of a word, as the text of the page has it.
func wordsOn(t *testing.T, st *Store, s *Session, word string) (found []wordOnPage) {
	t.Helper()
	var text engine.PageText
	require.NoError(t, st.Engine.With(t.Context(), s.Source(s.base), engine.Interactive, func(d engine.Doc) (err error) {
		text, err = d.Text(0)
		return err
	}))
	runes, wanted := string(text.Runes), len([]rune(word))
	for from := 0; ; {
		at := strings.Index(runes[from:], word)
		if at < 0 {
			return found
		}
		start := len([]rune(runes[:from+at]))
		one := wordOnPage{area: text.Boxes[start]}
		for _, b := range text.Boxes[start : start+wanted] {
			one.area = [4]float64{min(one.area[0], b[0]), min(one.area[1], b[1]), max(one.area[2], b[2]), max(one.area[3], b[3])}
		}
		for i := start - 1; i >= 0 && one.before == ([4]float64{}); i-- {
			if text.Runes[i] > ' ' && math.Abs(text.Boxes[i][1]-one.area[1]) < 1 {
				one.before = text.Boxes[i]
			}
		}
		for i := start + wanted; i < len(text.Runes) && one.after == ([4]float64{}); i++ {
			if text.Runes[i] > ' ' && math.Abs(text.Boxes[i][1]-one.area[1]) < 1 {
				one.after = text.Boxes[i]
			}
		}
		found = append(found, one)
		from += at + len(word)
	}
}

func markWord(t *testing.T, st *Store, s *Session, word string) []wordOnPage {
	t.Helper()
	found := wordsOn(t, st, s, word)
	require.NotEmpty(t, found)
	var areas [][4]float64
	for _, w := range found {
		areas = append(areas, w.area)
	}
	mark(t, s, 0, areas...)
	return found
}

// painted returns what is black for each area of the first page.
func painted(s *Session) [][4]float64 { return s.Snapshot().State.Pages[0].Redacted.Black() }

// colorAt is that of a point in user space, in a picture of a whole page as pagePicture draws it.
func colorAt(pixels []byte, x, y float64) [3]byte {
	at := 4 * (int(842-y)*595 + int(x))
	return [3]byte{pixels[at+2], pixels[at+1], pixels[at]}
}

var (
	black = [3]byte{}
	white = [3]byte{255, 255, 255}
	cream = [3]byte{255, 230, 128}
)

const creamBehind = "1 0.902 0.502 rg 40 640 400 100 re f 0 g"

func TestTheBlackBoxOfATextIsShorterOrLongerThanTheWord(t *testing.T) {
	for name, background := range map[string]struct {
		before string
		color  [3]byte
	}{"white": {"", white}, "colored": {creamBehind, cream}} {
		for length, value := range map[string]float64{"shorter": 0, "longer": 1} {
			t.Run(length+" on "+name, func(t *testing.T) {
				fixRoll(t, value)
				st := saveStore(t)
				s := openEditing(t, st, lines(background.before, sentenceWithName), "")
				original := firstPage(t, st, s)
				word := markWord(t, st, s, "Thompson")[0]
				marked := s.Snapshot()
				apply(t, s)

				box := painted(s)[0]
				area := word.area
				assert.Equal(t, area[1], box[1])
				assert.Equal(t, area[3], box[3])
				if value == 0 {
					assert.Greater(t, box[0], area[0]+2)
					assert.Less(t, box[2], area[2]-2)
				} else {
					assert.Less(t, box[0], area[0]-1)
					assert.Greater(t, box[2], area[2]+1)
					assert.Greater(t, box[0], word.before[2]+0.5, "the letter before")
					assert.Less(t, box[2], word.after[0]-0.5, "the letter after")
				}
				assert.Equal(t, [][4]float64{area}, s.Snapshot().State.Pages[0].Redacted.Areas, "all that was marked goes")
				assert.NotNil(t, marked)

				shown := firstPage(t, st, s)
				saved := saveRedacted(t, s)
				looks := firstPage(t, st, saved)
				middle := (area[1] + area[3]) / 2
				for label, pixels := range map[string][]byte{"before saving": shown, "saved": looks} {
					assert.Equal(t, black, colorAt(pixels, (box[0]+box[2])/2, middle), label)
					assert.Equal(t, black, colorAt(pixels, box[0]+1, middle), label)
					assert.Equal(t, black, colorAt(pixels, box[2]-1, middle), label)
					for y := area[1] + 1; y < area[3]-1; y++ {
						for x := min(area[0], box[0]) + 1; x < max(area[2], box[2])-1; x++ {
							if x < box[0]-1 || x > box[2]+1 {
								assert.Equal(t, background.color, colorAt(pixels, x, y), "%s at %.1f %.1f", label, x, y)
							}
						}
					}
				}
				assert.Less(t, differentColors(shown, looks), 100)
				for _, letter := range [][4]float64{word.before, word.after} {
					for y := letter[1] + 0.5; y < letter[3]; y++ {
						for x := letter[0] + 0.5; x < letter[2]-0.5; x++ {
							assert.Equal(t, colorAt(original, x, y), colorAt(looks, x, y), "a neighbor at %.1f %.1f", x, y)
						}
					}
				}
				assert.NotContains(t, strings.Join(textOf(t, st, saved.Source(saved.base), 0), " "), "Thompson")
				content := pageContent(t, contents(t, saved.Snapshot().Path))
				assert.Contains(t, content, rectangle(box))
				assert.NotContains(t, content, rectangle(area))
			})
		}
	}
}

func rectangle(b [4]float64) string {
	short := func(n float64) string {
		return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.4f", n), "0"), ".")
	}
	return short(b[0]) + " " + short(b[1]) + " " + short(b[2]-b[0]) + " " + short(b[3]-b[1]) + " re"
}

// pageContent returns all streams of a file, unpacked.
func pageContent(t *testing.T, data []byte) string {
	t.Helper()
	f, _ := parsed(t, data, "")
	var out strings.Builder
	for number, entry := range f.Table {
		if entry == nil || entry.Free {
			continue
		}
		object, err := f.Dereference(*types.NewIndirectRef(number, 0))
		require.NoError(t, err)
		if content, ok := object.(types.StreamDict); ok {
			require.NoError(t, content.DecodeWithLimit(1<<26))
			out.Write(content.Content)
		}
	}
	return out.String()
}

func TestSomeBoxesKeepTheirExactSize(t *testing.T) {
	image := "q 120 0 0 30 105 690 cm /Im1 Do Q"
	underline := "0.5 w 112 697 m 150 697 l S"
	for name, test := range map[string]struct {
		before  string
		mark    func(t *testing.T, st *Store, s *Session) [4]float64
		picture bool
	}{
		"an area that the user drew": {mark: func(t *testing.T, st *Store, s *Session) [4]float64 {
			word := wordsOn(t, st, s, "Thompson")[0]
			area := [4]float64{word.area[0] - 1, word.area[1] - 2, word.area[2] + 1, word.area[3] + 2}
			mark(t, s, 0, area)
			return area
		}},
		"a picture under the word":      {before: image},
		"a line under the word":         {before: underline},
		"a page that becomes a picture": {picture: true},
	} {
		for length, value := range map[string]float64{"shortest": 0, "longest": 1} {
			t.Run(name+", "+length, func(t *testing.T) {
				fixRoll(t, value)
				st := saveStore(t)
				s := openEditing(t, st, lines(test.before, sentenceWithName), "")
				var area [4]float64
				if test.mark != nil {
					area = test.mark(t, st, s)
				} else {
					area = markWord(t, st, s, "Thompson")[0].area
				}
				if test.picture {
					edit(t, s, `{"type":"redact.apply","picture":["P0"]}`)
				} else {
					apply(t, s)
				}
				assert.Equal(t, [][4]float64{area}, painted(s))
			})
		}
	}
}

func TestABoxThatCannotGrowOnlyGetsShorter(t *testing.T) {
	for length, value := range map[string]float64{"shortest": 0, "longest": 1} {
		t.Run(length, func(t *testing.T) {
			fixRoll(t, value)
			st := saveStore(t)
			s := openEditing(t, st, lines("", "xxThompsonxx"), "")
			area := markWord(t, st, s, "Thompson")[0].area
			apply(t, s)
			box := painted(s)[0]
			assert.GreaterOrEqual(t, box[0], area[0])
			assert.LessOrEqual(t, box[2], area[2])
			if value == 0 {
				assert.Greater(t, box[0], area[0]+2)
			}
		})
	}
}

func TestTheBoxOfALargeHeadingCanGrowToo(t *testing.T) {
	fixRoll(t, 1)
	st := saveStore(t)
	s := openEditing(t, st, pageWith("", "BT /F1 80 Tf 30 500 Td (to Bo now) Tj ET"), "")
	area := markWord(t, st, s, "Bo")[0].area
	apply(t, s)
	box := painted(s)[0]
	assert.Less(t, box[0], area[0]-4)
	assert.Greater(t, box[2], area[2]+4)
}

func TestABoxStaysOnThePage(t *testing.T) {
	fixRoll(t, 1)
	st := saveStore(t)
	edge := pageWith("", "BT /F1 12 Tf 1 700 Td (Thompson wrote) Tj ET")
	s := openEditing(t, st, edge, "")
	markWord(t, st, s, "Thompson")
	apply(t, s)
	assert.GreaterOrEqual(t, painted(s)[0][0], 0.0)
}

func TestEveryBoxHasItsOwnLength(t *testing.T) {
	st := saveStore(t)
	text := slices.Repeat([]string{"Ask Thompson or Thompson and Thompson now."}, 7)
	s := openEditing(t, st, lines("", text...), "")
	words := markWord(t, st, s, "Thompson")
	require.Len(t, words, 21)
	apply(t, s)
	boxes := painted(s)
	require.Len(t, boxes, len(words))
	widths := map[string]bool{}
	for i, w := range words {
		box, reach := boxes[i], 0.25*(w.area[3]-w.area[1])
		assert.InDelta(t, w.area[0], box[0], reach+0.01)
		assert.InDelta(t, w.area[2], box[2], reach+0.01)
		assert.Greater(t, box[0], w.before[2]+0.5)
		assert.Less(t, box[2], w.after[0]-0.5)
		widths[fmt.Sprintf("%.2f", box[2]-box[0])] = true
	}
	assert.Greater(t, len(widths), 15)
}

func TestARedactionKeepsItsBoxes(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openEditing(t, st, lines("", sentenceWithName), "")
	markWord(t, st, s, "Thompson")
	apply(t, s)
	boxes, look := painted(s), firstPage(t, st, s)
	assert.NotEqual(t, s.Snapshot().State.Pages[0].Redacted.Areas, boxes)

	_, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	_, err = s.Redo(s.Snapshot().Rev)
	require.NoError(t, err)
	assert.Equal(t, boxes, painted(s))
	// Marking the same once more gives the same boxes, so that two saved copies don't tell more than one.
	_, err = s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	apply(t, s)
	assert.Equal(t, boxes, painted(s))

	printed, err := s.printed(t.Context(), s.Snapshot().State, engine.Sheet{Pages: []int{0}})
	require.NoError(t, err)
	assert.Contains(t, pageContent(t, printed), rectangle(boxes[0]))

	s, _ = cameBack(t, st, root)
	assert.Equal(t, boxes, painted(s))
	assert.Equal(t, look, firstPage(t, st, s))
	saved := saveRedacted(t, s)
	assert.Contains(t, pageContent(t, contents(t, saved.Snapshot().Path)), rectangle(boxes[0]))
}

func TestABoxGrowsAlongItsLineOnTurnedPagesAndText(t *testing.T) {
	text := "BT /F1 12 Tf 60 700 Td (" + sentenceWithName + ") Tj ET"
	damaged := bytes.Replace(pageWith("", text), []byte("/MediaBox"), []byte("  /MediaBox"), 1)
	for name, test := range map[string]struct {
		data []byte
		up   int // the direction of the line in user space: 0 along x, 1 along y
	}{
		"a turned page":     {pageWith("/Rotate 90", text), 0},
		"text that runs up": {pageWith("", strings.Replace(text, "60 700 Td", "0 1 -1 0 300 200 Tm", 1)), 1},
		"a damaged file":    {damaged, 0},
	} {
		t.Run(name, func(t *testing.T) {
			fixRoll(t, 1)
			st := saveStore(t)
			s := openEditing(t, st, test.data, "")
			var text engine.PageText
			require.NoError(t, st.Engine.With(t.Context(), s.Source(s.base), engine.Interactive, func(d engine.Doc) (err error) {
				text, err = d.Text(0)
				return err
			}))
			from := strings.Index(string(text.Runes), "Thompson")
			area := text.Boxes[from]
			for _, b := range text.Boxes[from : from+len("Thompson")] {
				area = [4]float64{min(area[0], b[0]), min(area[1], b[1]), max(area[2], b[2]), max(area[3], b[3])}
			}
			mark(t, s, 0, area)
			apply(t, s)
			box, across := painted(s)[0], 1-test.up
			assert.Equal(t, area[across], box[across])
			assert.Equal(t, area[across+2], box[across+2])
			assert.Less(t, box[test.up], area[test.up]-1)
			assert.Greater(t, box[test.up+2], area[test.up+2]+1)
			saved := saveRedacted(t, s)
			assert.NotContains(t, strings.Join(textOf(t, st, saved.Source(saved.base), 0), ""), "Thompson")
		})
	}
}

func TestMarkingWhatIsGoneAgainKeepsItsBox(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, lines("", sentenceWithName), "")
	area := markWord(t, st, s, "Thompson")[0].area
	apply(t, s)
	box := painted(s)[0]
	mark(t, s, 0, area)
	apply(t, s)
	assert.Equal(t, [][4]float64{box, box}, painted(s))
}

func TestNoSpaceTellsHowWideTheLastWordOfALineWas(t *testing.T) {
	// The font says which character a space stands for, and Japanese text uses a wide one.
	table := "begincmap 1 begincodespacerange <00> <FF> endcodespacerange 1 beginbfrange <20> <7E> <0020> endbfrange 1 beginbfchar <A0> <3000> endbfchar endcmap"
	for name, space := range map[string]struct{ code, meaning string }{"a space": {" ", ""}, "a space that doesn't break": {"\\240", ""}, "a wide space": {"\\240", table}} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			font := "/BaseFont/Helvetica/Encoding/WinAnsiEncoding"
			if space.meaning != "" {
				font += "/ToUnicode 4 0 R"
			}
			s := openEditing(t, st, withFont(font, space.meaning, "Signed by Thompson"+space.code, "and kept."), "")
			markWord(t, st, s, "Thompson")
			assert.False(t, apply(t, s).Pages[0].Picture)
			saved := saveRedacted(t, s)
			content := pageContent(t, contents(t, saved.Snapshot().Path))
			assert.NotContains(t, content, "-4724")
			left := textOf(t, st, saved.Source(saved.base), 0)
			require.Len(t, left, 2)
			assert.Equal(t, "Signed by", strings.TrimSpace(left[0]))
		})
	}
}

// withFont is a page with lines of text whose font has these entries. Object 4 is what meaning holds.
func withFont(entries, meaning string, text ...string) []byte {
	content := ""
	for i, line := range text {
		content += fmt.Sprintf("BT /F1 12 Tf 60 %d Td (%s) Tj ET ", 700-30*i, line)
	}
	return written("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Contents 5 0 R/Resources<</Font<</F1<</Type/Font/Subtype/Type1"+entries+">>>>>>>>",
		stream("", meaning), stream("", content))
}
