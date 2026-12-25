package pdfwrite

import (
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// Other apps take C for the background of a text box and draw a border when BS is missing.
func TestATextBoxTellsOtherAppsItsBackgroundAndBorder(t *testing.T) {
	box := doc.Annot{
		Kind: doc.TextBox, Color: "#ff0000", FontSize: 14, Text: "a", Padding: doc.TextBoxPadding,
		Rect: [4]float64{60, 300, 260, 320},
	}
	framed := box
	framed.Fill, framed.Border = "#ffffff", 1.5
	framed.BorderColor, framed.Radius = "#00ff00", 4.5
	written := func(data []byte, page Page) ([]byte, types.Dict) {
		out := appended(t, data, "", Changes{Pages: []Page{page}})
		return out, annotDicts(t, parsed(t, out, ""), 0)[0]
	}
	change := func(from, to doc.Annot) Page {
		return Page{
			Page:      &doc.Page{Changed: []doc.Override{{Index: 0, Annot: to, Look: true}}},
			Originals: []doc.FileAnnot{{Annot: from}},
		}
	}
	white := types.Array{types.Float(1), types.Float(1), types.Float(1)}

	data, d := written(pdftest.Text(1), Page{Page: &doc.Page{Added: []doc.Annot{box}}})
	assert.NotContains(t, d, "C", "the text color would be shown as a background")
	assert.Equal(t, types.Integer(0), d["BS"].(types.Dict)["W"])
	data, d = written(data, change(box, framed))
	assert.Equal(t, white, d["C"])
	assert.Equal(t, types.Float(1.5), d["BS"].(types.Dict)["W"])
	assert.Equal(t, types.Array{types.Float(4.5), types.Float(4.5), types.Float(1.5)}, d["Border"])
	assert.Equal(t, types.StringLiteral("#00ff00"), d[engine.BorderColorKey])
	assert.Equal(t, types.StringLiteral("1 0 0 rg /Helv 14 Tf"), d["DA"])
	_, d = written(data, change(framed, box))
	assert.NotContains(t, d, "C")
	assert.NotContains(t, d, "Border", "square corners need none")
	assert.Equal(t, types.Integer(0), d["BS"].(types.Dict)["W"])
}
