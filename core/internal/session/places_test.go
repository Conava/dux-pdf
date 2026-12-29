package session

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func TestUndoReadsNoPageToSayWhereItsChangeIs(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openEditing(t, st, pdftest.Text(2), "")
	edit(t, s, `{"type":"annot.add","annots":[{"page":"P1","kind":"highlight","color":"#ffee00","quads":[[60,700,150,700,60,712,150,712],[60,720,150,720,60,732,150,732]]}]}`)
	s, _ = cameBack(t, st, root)
	page := s.Snapshot().State.Pages[1]
	require.Nil(t, s.knownPage(page))

	result, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	assert.Equal(t, []Place{{Page: page.ID}}, result.Places, "the page is all that is known")
	assert.Nil(t, s.knownPage(page))
}
