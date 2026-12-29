package session

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func undoTimes(t *testing.T, s *Session, n int) {
	for range n {
		_, err := s.Undo(s.Snapshot().Rev)
		require.NoError(t, err)
	}
}

func TestAMarkTakenBackLeavesNoBoxBehind(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, lines("", sentenceWithName), "")
	a, b := wordsOn(t, st, s, "Thompson")[0].area, wordsOn(t, st, s, "Please")[0].area
	mark(t, s, 0, a)
	mark(t, s, 0, b)
	_, err := s.CheckRedaction(t.Context())
	require.NoError(t, err)
	undoTimes(t, s, 1) // the second mark
	apply(t, s)
	mark(t, s, 0, b)
	_, err = s.CheckRedaction(t.Context())
	require.NoError(t, err, "a page has more black boxes than areas")
}

func TestWordsRedactedOneByOneThenTogetherKeepTheirLengths(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, lines("", sentenceWithName), "")
	a, b := wordsOn(t, st, s, "Thompson")[0].area, wordsOn(t, st, s, "Please")[0].area
	mark(t, s, 0, a)
	apply(t, s)
	mark(t, s, 0, b)
	apply(t, s)
	undoTimes(t, s, 4)
	mark(t, s, 0, a)
	mark(t, s, 0, b)
	apply(t, s)
	assert.NotEqual(t, a, painted(s)[0], "the box of the first word is exact")
}

func TestAnotherMarkGivesTheSameWordNoSecondLength(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, lines("", sentenceWithName), "")
	a, b := wordsOn(t, st, s, "Thompson")[0].area, wordsOn(t, st, s, "Please")[0].area
	mark(t, s, 0, a)
	apply(t, s)
	first := painted(s)[0]
	undoTimes(t, s, 1)
	mark(t, s, 0, b)
	apply(t, s)
	assert.Equal(t, first, painted(s)[0])
}

func TestTheSameWordOnAnEarlierCopyHasNoExactBox(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, lines("", sentenceWithName), "")
	area := wordsOn(t, st, s, "Thompson")[0].area
	page := s.Snapshot().State.Pages[0]
	old := copyOp(t, page.ID, page)
	mark(t, s, 0, area)
	apply(t, s)
	edit(t, s, old)
	mark(t, s, 1, area)
	apply(t, s)
	assert.NotEqual(t, area, s.Snapshot().State.Pages[1].Redacted.Black()[0])
}

func TestASpaceGoesThoughTheNextTableCellHasText(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pageWith("", "BT /F1 12 Tf 1 0 0 1 60 700 Tm [(Thompson)] TJ ET BT /F1 12 Tf 1 0 0 1 116.69 700 Tm [( )] TJ ET BT /F1 12 Tf 1 0 0 1 300 700 Tm [(Director)] TJ ET"), "")
	markWord(t, st, s, "Thompson")
	apply(t, s)
	assert.NotContains(t, pageContent(t, contents(t, saveRedacted(t, s).Snapshot().Path)), "116.69")
}

func TestALongerBoxStaysOffAField(t *testing.T) {
	fixRoll(t, 1)
	content := "BT /F1 12 Tf 60 700 Td (Account Thompson) Tj ET"
	st := saveStore(t)
	x := wordsOn(t, st, openEditing(t, st, pageWith("", content), ""), "Thompson")[0].area[2] + 1.2
	form := stream(fmt.Sprintf("/Type/XObject/Subtype/Form/BBox[0 0 100 14]/Resources<</Font<</F1 %s>>>>", plainFont), "BT /F1 12 Tf 0 3 Td (1234) Tj ET")
	s := openEditing(t, st, written("<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[5 0 R]>>>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/Annots[5 0 R]/MediaBox[0 0 595 842]/Resources<</Font<</F1 "+plainFont+">>>>/Contents 4 0 R>>",
		stream("", content),
		fmt.Sprintf("<</Type/Annot/Subtype/Widget/FT/Tx/T(iban)/V(1234)/F 4/P 3 0 R/DA(/F1 12 Tf 0 g)/Rect[%.2f 697 %.2f 711]/AP<</N 6 0 R>>>>", x, x+100), form), "")
	markWord(t, st, s, "Thompson")
	apply(t, s)
	assert.Less(t, painted(s)[0][2], x)
}

func TestAClipThatEndsInTheWordLeavesNoHole(t *testing.T) {
	fixRoll(t, 0)
	st := saveStore(t)
	s := openEditing(t, st, pageWith("", "q 40 680 m 150 680 l 170 700 150 720 130 720 c 40 720 l h W n 1 0.902 0.502 rg 0 600 500 200 re f Q 0 g BT /F1 12 Tf 60 700 Td (Please ask Thompson about) Tj ET"), "")
	area := markWord(t, st, s, "Thompson")[0].area
	apply(t, s)
	saved := saveRedacted(t, s)
	assert.NotEqual(t, white, colorAt(firstPage(t, st, saved), area[0]+1.5, 704), "the background is gone beside the box")
}

func TestASaveRefusesABoxOverOtherWords(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, lines("", sentenceWithName), "")
	markWord(t, st, s, "Thompson")
	fixRoll(t, 1)
	apply(t, s)
	s.Snapshot().State.Pages[0].Redacted.Paint[0].Black[2] += 45 // over "about"
	s.proven = nil
	_, err := s.Save(t.Context(), SaveOptions{Path: t.TempDir() + "/o.pdf", ConfirmSigned: true})
	assert.Error(t, err)
}

func TestASaveRefusesABoxOverADrawing(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, lines("1 0 0 rg 130 690 30 30 re f 0 g", "Thompson"), "")
	markWord(t, st, s, "Thompson")
	fixRoll(t, 1)
	apply(t, s)
	s.Snapshot().State.Pages[0].Redacted.Paint[0].Black[2] = 145 // into the red square
	s.proven = nil
	_, err := s.Save(t.Context(), SaveOptions{Path: t.TempDir() + "/o.pdf", ConfirmSigned: true})
	assert.Error(t, err)
}
