package pdftest

import (
	"fmt"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// ManyChoices has a drop-down "town" at the bottom edge of the page and a list "code", each with count entries.
func ManyChoices(count int) []byte {
	d := newDocument()
	annots := d.reserve()
	d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", annots), text("F2", 20, 60, 780, "Choices"))
	var options strings.Builder
	for i := 1; i <= count; i++ {
		fmt.Fprintf(&options, "(Entry %05d)", i)
	}
	town := d.add("<</Type/Annot/Subtype/Widget/F 4/Rect[350 20 560 40]/FT/Ch/Ff 131072/T(town)/DA(/F1 12 Tf 0 g)/Opt[%s]>>", options.String())
	code := d.add("<</Type/Annot/Subtype/Widget/F 4/Rect[60 600 260 700]/FT/Ch/T(code)/DA(/F1 12 Tf 0 g)/Opt[%s]>>", options.String())
	d.set(annots, "[%d 0 R %d 0 R]", town, code)
	return d.finish(fmt.Sprintf("/AcroForm<</Fields[%d 0 R %d 0 R]/DR<</Font<</F1 %d 0 R>>>>>>", town, code, d.regular))
}

// FillingOnly is Questionnaire, protected so that filling in is all that is allowed.
func FillingOnly() []byte {
	const mayFill = model.PermissionFlags(1 << 8)
	return encrypt(Questionnaire(0), "", model.PermissionsNone|mayFill)
}
