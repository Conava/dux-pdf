package pdftest

import (
	"fmt"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// Unprintable opens without a password, may be changed and forbids printing.
func Unprintable() []byte {
	const printing = 1<<2 | 1<<11 // also in high quality
	return encrypt(Text(3), "", model.PermissionsAll&^printing)
}

// FlaggedPlaces are where the squares of Flagged are, in PDF user space.
func FlaggedPlaces() map[string][4]float64 {
	places := map[string][4]float64{}
	for i, name := range []string{"marked for printing", "not marked", "hidden", "for print only", "not shown"} {
		y := float64(700 - i*60)
		places[name] = [4]float64{60, y, 100, y + 40}
	}
	return places
}

// Flagged has a red square for each way an annotation says whether it is shown and printed.
func Flagged() []byte {
	d := newDocument()
	annots := d.reserve()
	d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", annots), "")
	red := d.stream("/Type/XObject/Subtype/Form/BBox[0 0 40 40]/Resources<<>>", "1 0 0 rg 0 0 40 40 re f")
	list := ""
	for name, flags := range map[string]int{"marked for printing": 4, "not marked": 0, "hidden": 6, "for print only": 36, "not shown": 32} {
		r := FlaggedPlaces()[name]
		list += fmt.Sprintf("%d 0 R ", d.add("<</Type/Annot/Subtype/Square/Rect[%g %g %g %g]/F %d/AP<</N %d 0 R>>>>",
			r[0], r[1], r[2], r[3], flags, red))
	}
	d.set(annots, "[%s]", list)
	return d.finish("")
}
