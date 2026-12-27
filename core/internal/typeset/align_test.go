package typeset

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEveryLineIsAlignedByItself(t *testing.T) {
	ts := newTestTypesetter(t)
	set := func(text string, width float64, align Align) Result {
		r, err := ts.layoutAligned(box{text: text, size: 10, width: width, align: align})
		require.NoError(t, err)
		return r
	}
	const text = "HHHHHHHH\nH"
	long := set(text, 200, Left)
	short := set("H", 200, Left)
	assert.InDelta(t, long.Width, 8*short.Width, 0.01)
	for align, start := range map[Align]float64{Auto: 0, Left: 0, Center: (200 - long.Width) / 2, Right: 200 - long.Width} {
		r := set(text, 200, align)
		assert.InDelta(t, start+long.Bounds[0], r.Bounds[0], 0.05, "align %d", align)
		assert.InDelta(t, long.Width, r.Width, 0.01)
		assert.InDelta(t, long.Height, r.Height, 0.01)
	}
	// The lines end together only when both stand at the right.
	alone := set("H", 200, Right)
	assert.InDelta(t, 200-short.Width+short.Bounds[0], alone.Bounds[0], 0.05)

	arabic := "شمس"
	assert.Greater(t, set(arabic, 200, Auto).Bounds[0], 150.0)
	assert.Less(t, set(arabic, 200, Left).Bounds[0], 10.0)
	assert.Zero(t, set("", 200, Right).Width)
	// What sticks out starts at the left edge.
	assert.InDelta(t, short.Bounds[0], set("H", 1, Right).Bounds[0], 0.05)
}
