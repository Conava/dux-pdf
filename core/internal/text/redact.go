package text

import (
	"unicode"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
)

// withoutRedacted leaves out the characters whose middle is in an area, and those that may be in one.
func withoutRedacted(t engine.PageText, redacted *doc.Redacted) engine.PageText {
	if redacted == nil {
		return t
	}
	// All of the marked areas, also where the black box is shorter.
	areas := redacted.Areas
	var left engine.PageText
	for i, r := range t.Runes {
		b := t.Boxes[i]
		gone := b == [4]float64{} && r != 0 && !unicode.IsSpace(r)
		for _, a := range areas {
			x, y := (b[0]+b[2])/2, (b[1]+b[3])/2
			gone = gone || b != [4]float64{} && x >= a[0] && x <= a[2] && y >= a[1] && y <= a[3]
		}
		if !gone {
			left.Runes, left.Boxes, left.Turns = append(left.Runes, r), append(left.Boxes, b), append(left.Turns, t.Turns[i])
		}
	}
	return left
}
