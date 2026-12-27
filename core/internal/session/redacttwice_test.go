package session

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Fonts are written the same way each time, so the second save makes tables that the opened file has already.
func TestAFileThatWasRedactedCanBeRedactedAgain(t *testing.T) {
	for _, name := range []string{"latex", "typst", "office", "ghostscript"} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, contents(t, "../redact/testdata/"+name+".pdf"), "")
			wordsOf := func() []string {
				return strings.Fields(strings.Join(textOf(t, st, s.Source(s.base), 0), " "))
			}
			before := wordsOf()
			usual := func(word string) bool {
				rest := slices.DeleteFunc(slices.Clone(before), func(other string) bool { return other == word })
				return len(word) > 3 && len(rest) == len(before)-1 && !strings.ContainsFunc(word, func(r rune) bool {
					return !strings.ContainsRune(strings.Join(rest, " "), r)
				})
			}
			words := slices.DeleteFunc(slices.Clone(before), func(word string) bool { return !usual(word) })
			for _, word := range []string{words[0], words[len(words)-1]} {
				mark(t, s, 0, areaOf(t, s, 0, word))
				assert.False(t, apply(t, s).Pages[0].Picture, "the page keeps its text")
				s = saveRedacted(t, s)
				at := slices.Index(before, word)
				before = slices.Delete(before, at, at+1)
				after := wordsOf()
				assert.NotContains(t, after, word)
				alone := func(word string) bool { return len(word) == 1 }
				assert.ElementsMatch(t, slices.DeleteFunc(slices.Clone(before), alone), slices.DeleteFunc(after, alone))
				_ = s.SetMode(Edit)
			}
		})
	}
}
