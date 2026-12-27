package engine

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func TestAPageThatKeepsItsTextHasToKeepAllOfIt(t *testing.T) {
	e := startEngine(t)
	src := openFixture(t, pdftest.Annotations())
	const heading = "BT /F2 20 Tf 60 760 Td (Reviewed page) Tj ET "
	area := [][4]float64{{50, 690, 320, 715}}
	beside := [][4]float64{{150, 750, 215, 785}}
	for name, test := range map[string]struct {
		content, want string
		changed       [][4]float64
	}{
		"right":                           {heading + "50 690 270 25 re f", "", nil},
		"text below black":                {heading + "BT /F1 12 Tf 60 700 Td (This) Tj ET 50 690 270 25 re f", "a character is left", nil},
		"text gone":                       {"BT /F2 20 Tf 60 760 Td (Reviewed) Tj ET 50 690 270 25 re f", "is gone", nil},
		"text gone where it may":          {"BT /F2 20 Tf 60 760 Td (Reviewed) Tj ET 50 690 270 25 re f", "", beside},
		"text only drawn":                 {"BT /F2 20 Tf 60 760 Td (Reviewed xxxx) Tj ET 50 690 270 25 re f", "is gone", nil},
		"something is added":              {heading + "50 690 270 25 re f 0 0 1 rg 155 757 40 20 re f", "looks different", nil},
		"something is added where it may": {heading + "50 690 270 25 re f 0 0 1 rg 155 757 40 20 re f", "", beside},
		"not black":                       {heading + "0.3 g 50 690 270 25 re f", "isn't black", nil},
	} {
		result := openFixture(t, pdfFile("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
			"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Contents 4 0 R/Resources<</Font<</F1 5 0 R/F2 6 0 R>>>>>>", pdfStream("", test.content),
			"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>", "<</Type/Font/Subtype/Type1/BaseFont/Helvetica-Bold>>"))
		err := CheckRemoval(t.Context(), e, src, 0, result, result, 0, area, test.changed, nil)
		if test.want == "" {
			assert.NoError(t, err, name)
		} else {
			assert.ErrorContains(t, err, test.want, name)
		}
	}
}
