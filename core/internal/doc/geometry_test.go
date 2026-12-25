package doc

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The marked point is 30 right of and 50 below the top left corner of the crop box.
func TestCoordinatesForEveryRotation(t *testing.T) {
	crop := [4]float64{100, 200, 500, 800}
	tests := []struct {
		name     string
		rotation int
		x, y     float64
		rect     [4]float64 // of the user space box 130 650 230 750, as displayed
	}{
		{"upright", 0, 30, 50, [4]float64{30, 50, 100, 100}},
		{"quarter turn", 1, 550, 30, [4]float64{450, 30, 100, 100}},
		{"upside down", 2, 370, 550, [4]float64{270, 450, 100, 100}},
		{"three quarter turns", 3, 50, 370, [4]float64{50, 270, 100, 100}},
		{"full turn and a quarter", 5, 550, 30, [4]float64{450, 30, 100, 100}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := Geometry{Crop: crop, Rotation: tt.rotation}

			x, y := g.ToPage(130, 750)
			require.Equal(t, []float64{tt.x, tt.y}, []float64{x, y})
			ux, uy := g.ToUser(x, y)
			require.Equal(t, []float64{130, 750}, []float64{ux, uy})

			require.Equal(t, tt.rect, g.RectToPage([4]float64{130, 650, 230, 750}))
			require.Equal(t, [4]float64{130, 650, 230, 750}, g.RectToUser(tt.rect))

			quad := [8]float64{10, 20, 60, 20, 10, 35, 60, 35}
			require.Equal(t, quad, g.QuadToPage(g.QuadToUser(quad)))
		})
	}
}

func TestParseRange(t *testing.T) {
	tests := []struct {
		text string
		want []int
		code string
	}{
		{"1-3,5", []int{0, 1, 2, 4}, ""},
		{" 5 , 2 - 3 ", []int{4, 1, 2}, ""},
		{"4", []int{3}, ""},
		{"2,2", []int{1, 1}, ""},
		{"", []int{0, 1, 2, 3, 4, 5}, ""},
		{"0", nil, CodeInvalid},
		{"7", nil, CodeInvalid},
		{"5-7", nil, CodeInvalid},
		{"3-1", nil, CodeInvalid},
		{"1-", nil, CodeInvalid},
		{"-3", nil, CodeInvalid},
		{"1,,2", nil, CodeInvalid},
		{"1,", nil, CodeInvalid},
		{"+1", nil, CodeInvalid},
		{"a", nil, CodeInvalid},
		{"99999999999999999999", nil, CodeInvalid},
	}
	for _, tt := range tests {
		got, err := ParseRange(tt.text, 6)
		require.Equal(t, tt.code, codeOf(err), "%q: %v", tt.text, err)
		require.Equal(t, tt.want, got, "%q", tt.text)
	}

	_, err := ParseRange("1-20000,1", 20000)
	require.Equal(t, CodeTooMany, codeOf(err))
}
