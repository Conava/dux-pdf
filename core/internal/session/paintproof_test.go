package session

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

// Most programs draw with a matrix of their own.
func TestAClipWithAMatrixThatEndsInTheWordLeavesNoHole(t *testing.T) {
	for name, clip := range map[string]string{
		"smaller": "q 0.5 0 0 0.5 0 0 cm 80 1360 m 300 1360 l 340 1400 300 1440 260 1440 c 80 1440 l h W n 1 0.902 0.502 rg 0 1200 1000 400 re f Q",
		"flipped": "q 1 0 0 -1 0 842 cm 40 162 m 150 162 l 170 142 150 122 130 122 c 40 122 l h W n 1 0.902 0.502 rg 0 0 500 400 re f Q",
	} {
		t.Run(name, func(t *testing.T) {
			fixRoll(t, 0)
			st := saveStore(t)
			s := openEditing(t, st, pageWith("", clip+" 0 g BT /F1 12 Tf 60 700 Td (Please ask Thompson about) Tj ET"), "")
			area := markWord(t, st, s, "Thompson")[0].area
			apply(t, s)
			saved := saveRedacted(t, s)
			assert.NotEqual(t, white, colorAt(firstPage(t, st, saved), area[0]+1.5, 704))
		})
	}
}

// A table set with spaces, and one with a move in the same operator.
func TestASpaceGoesInFrontOfAColumnOfTheSameText(t *testing.T) {
	for name, content := range map[string]string{
		"spaces": "BT /F1 12 Tf 60 700 Td (Thompson                    Director) Tj ET",
		"a move": "BT /F1 12 Tf 60 700 Td [(Thompson )-9000(Director)] TJ ET",
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, pageWith("", content), "")
			markWord(t, st, s, "Thompson")
			apply(t, s)
			assert.NotContains(t, pageContent(t, contents(t, saveRedacted(t, s).Snapshot().Path)), "116.688")
		})
	}
}

func TestAPageKeepsItsTextWithExactBoxesWhenItsBoxesFail(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, lines("", sentenceWithName, "Please send Miller, Smith and all others now."), "")
	area := markWord(t, st, s, "Thompson")[0].area
	// Lower than its line, which only the proof notices.
	s.keepBox(markedArea{s.base, 0, area}, doc.Painted{Area: area, Black: [4]float64{area[0], area[1] - 25, area[2], area[3]}})
	found := apply(t, s)
	assert.False(t, found.Pages[0].Picture)
	assert.Equal(t, area, painted(s)[0])
	saveRedacted(t, s)
}

func TestASaveRefusesABoxOverLettersThatNobodySees(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pageWith("", "BT /F1 12 Tf 60 700 Td (Thompson) Tj 3 Tr ( hidden) Tj ET"), "")
	markWord(t, st, s, "Thompson")
	fixRoll(t, 1)
	apply(t, s)
	s.Snapshot().State.Pages[0].Redacted.Paint[0].Black[2] += 30
	s.proven = nil
	_, err := s.Save(t.Context(), SaveOptions{Path: t.TempDir() + "/o.pdf", ConfirmSigned: true})
	assert.Error(t, err)
}

func TestAKeptBoxMakesWayForANewComment(t *testing.T) {
	fixRoll(t, 1)
	st := saveStore(t)
	s := openEditing(t, st, lines("", "Ask Thompson"), "")
	area := markWord(t, st, s, "Thompson")[0].area
	apply(t, s)
	require.Greater(t, painted(s)[0][2], area[2]+2)
	_, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	snap := s.Snapshot()
	x := area[2] + 2
	_, err = s.Mutate(t.Context(), Mutation{BaseRev: snap.Rev}, func(env doc.Env) (doc.Operation, error) {
		return doc.NewAnnotAdd(env, []doc.PageAnnot{{Page: snap.State.Pages[0].ID, Annot: doc.Annot{Kind: doc.Highlight, Color: "#ffff00",
			Quads: [][8]float64{{x, 711, x + 60, 711, x, 698, x + 60, 698}}}}})
	})
	require.NoError(t, err)
	apply(t, s)
	assert.LessOrEqual(t, painted(s)[0][2], x-1)
}
