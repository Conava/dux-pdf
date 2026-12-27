package appearance

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

// endsAfter is a context that is over once it was looked at so many times.
type endsAfter struct {
	context.Context
	left int
}

func (c *endsAfter) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

func TestDrawingManyAnnotationsEnds(t *testing.T) {
	crop := [4]float64{0, 0, 400, 400}
	annots := make([]doc.Annot, 100)
	for i := range annots {
		annots[i] = doc.Annot{Kind: doc.Highlight, Rect: [4]float64{10, 10, 60, 30}, Quads: [][8]float64{{10, 30, 60, 30, 10, 10, 60, 10}}, Color: "#ffff00"}
	}
	whole, err := Layer(crop, annots)
	require.NoError(t, err)
	same, err := LayerWithin(t.Context(), len(whole), crop, annots)
	require.NoError(t, err)
	assert.Equal(t, whole, same)

	annots[50].Color = "none" // it can't be drawn, so nothing after it is reached
	for i := 51; i < len(annots); i++ {
		annots[i] = annots[50]
	}
	_, err = LayerWithin(&endsAfter{t.Context(), 40}, math.MaxInt, crop, annots)
	require.ErrorIs(t, err, context.Canceled)
	one, err := Build(annots[0])
	require.NoError(t, err)
	_, err = LayerWithin(t.Context(), 40*len(one.Content), crop, annots)
	assert.ErrorIs(t, err, ErrTooLarge)
}
