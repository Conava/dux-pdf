package doc

import (
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
)

// What undo keeps is bounded by these numbers.
func TestTheAnnotationsOfADuplicatedPageCountAsCopied(t *testing.T) {
	page := &Page{ID: "p1", Added: make([]Annot, 1000), Changed: make([]Override, 500)}
	s := &State{Pages: []*Page{page}}
	added, changed := copiedAnnots(page, "p2")
	twice := &State{Pages: []*Page{page, {ID: "p2", Added: added, Changed: changed}}}

	assert.Greater(t, copied(s, twice), 1000*int(unsafe.Sizeof(Annot{}))+500*int(unsafe.Sizeof(Override{})))
}
