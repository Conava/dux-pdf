package session

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
)

// A page takes long to draw at full size, and these say nothing about small print.
func init() { engine.MaxPicture = 1_200_000 }

func TestWordsGoFromFilesOfRealProgramsAndTheRestStays(t *testing.T) {
	for _, name := range []string{"latex", "typst", "office", "ghostscript", "matplotlib"} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, contents(t, "../redact/testdata/"+name+".pdf"), "")
			var text engine.PageText
			require.NoError(t, st.Engine.With(t.Context(), s.Source(s.base), engine.Interactive, func(d engine.Doc) (err error) {
				text, err = d.Text(0)
				return err
			}))
			before := strings.Fields(string(text.Runes))
			word := slices.MaxFunc(before, func(a, b string) int { return len(a) - len(b) })
			from := len([]rune(string(text.Runes)[:strings.Index(string(text.Runes), word)]))
			area := text.Boxes[from]
			for _, box := range text.Boxes[from : from+len([]rune(word))] {
				area = [4]float64{min(area[0], box[0]), min(area[1], box[1]), max(area[2], box[2]), max(area[3], box[3])}
			}
			mark(t, s, 0, area)
			assert.False(t, apply(t, s).Pages[0].Picture)
			look := firstPage(t, st, s)
			next := saveRedacted(t, s)
			assert.Less(t, differentColors(look, firstPage(t, st, next)), 300, "text behind a gap can move by a tenth of a point")
			var after []string
			for _, line := range textOf(t, st, next.Source(next.base), 0) {
				after = append(after, strings.Fields(line)...)
			}
			at := slices.Index(before, word)
			before = slices.Delete(before, at, at+1)
			// The sign of an integral has no meaning in its font, so programs take its number for one.
			alone := func(word string) bool { return len(word) == 1 }
			before, after = slices.DeleteFunc(before, alone), slices.DeleteFunc(after, alone)
			assert.ElementsMatch(t, before, after)
		})
	}
}
