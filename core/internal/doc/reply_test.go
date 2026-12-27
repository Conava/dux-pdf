package doc

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOnlyAChainThatEndsAtAListedAnnotationMakesAReply(t *testing.T) {
	note := func(parent int) FileAnnot { return FileAnnot{Parent: parent, Annot: Annot{Kind: Note}} }
	popup := FileAnnot{Parent: -1}
	chain := func(length int) []FileAnnot {
		annots := []FileAnnot{note(-1)}
		for i := 1; i <= length; i++ {
			annots = append(annots, note(i-1))
		}
		return annots
	}
	for name, c := range map[string]struct {
		annots []FileAnnot
		index  int
		parent int
	}{
		"a reply":                     {[]FileAnnot{note(-1), note(0)}, 1, 0},
		"a comment":                   {[]FileAnnot{note(-1)}, 0, -1},
		"answers a popup":             {[]FileAnnot{popup, note(0)}, 1, -1},
		"answers nothing that exists": {[]FileAnnot{note(7)}, 0, -1},
		"answers itself":              {[]FileAnnot{note(0)}, 0, -1},
		"in a loop":                   {[]FileAnnot{note(1), note(0)}, 0, -1},
		"leads into a loop":           {[]FileAnnot{note(1), note(0), note(0)}, 2, -1},
		"a chain at the limit":        {chain(maxChain), maxChain, maxChain - 1},
		"a longer chain":              {chain(maxChain + 1), maxChain + 1, -1},
		"of a group":                  {[]FileAnnot{note(-1), {Parent: 0, Annot: Annot{Kind: Note, Group: true}}}, 1, -1},
		"not a note":                  {[]FileAnnot{note(-1), {Parent: 0, Annot: Annot{Kind: Other}}}, 1, -1},
	} {
		assert.Equal(t, c.parent, threadParent(c.annots, c.index), name)
	}
}
