package pdftest

import (
	"fmt"
	"strconv"
	"strings"
)

// CalloutBox is a text box as Acrobat writes it. Its box is [100 200 260 260] on a page of 400 by 400, and its line
// starts at [40 150].
type CalloutBox struct {
	Line   string  // CL, "" for a box without a line
	Ending string  // LE, a name or an array
	Cloud  float64 // I of BE, 0 for a plain border
	NoAP   bool
	Page   string // entries of the page
}

// CalloutLine leads over a knee at [60 230] to the left side of the box, CalloutStraight without one.
const (
	CalloutLine     = "40 150 60 230 100 230"
	CalloutStraight = "40 150 100 230"
)

func Callout(c CalloutBox) []byte {
	w := &writer{}
	catalog, pages, page, annot := w.reserve(), w.reserve(), w.reserve(), w.reserve()
	font := w.add("<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>")
	entries := "/RD[70 10 10 60]"
	if c.Line != "" {
		entries += "/IT/FreeTextCallout/CL[" + c.Line + "]"
	}
	if c.Ending != "" {
		entries += "/LE" + c.Ending
	}
	if c.Cloud > 0 {
		entries += "/BE<</S/C/I " + strconv.FormatFloat(c.Cloud, 'f', -1, 64) + ">>"
	}
	if !c.NoAP {
		drawing := "1 1 0 rg 0 0 1 RG 2 w 101 201 158 58 re B "
		if fields := strings.Fields(c.Line); len(fields) >= 4 {
			drawing += fields[0] + " " + fields[1] + " m "
			for i := 2; i+1 < len(fields); i += 2 {
				drawing += fields[i] + " " + fields[i+1] + " l "
			}
			drawing += "S "
		}
		drawing += "0 0 1 rg BT /Helv 12 Tf 105 240 Td (Look here) Tj ET"
		form := w.stream(fmt.Sprintf("/Type/XObject/Subtype/Form/BBox[30 140 270 270]/Resources<</Font<</Helv %d 0 R>>>>", font), drawing)
		entries += fmt.Sprintf("/AP<</N %d 0 R>>", form)
	}
	w.set(catalog, "<</Type/Catalog/Pages %d 0 R>>", pages)
	w.set(pages, "<</Type/Pages/Count 1/Kids[%d 0 R]>>", page)
	w.set(page, "<</Type/Page/Parent %d 0 R/MediaBox[0 0 400 400]%s/Annots[%d 0 R]/Resources<<>>>>", pages, c.Page, annot)
	w.set(annot, "<</Type/Annot/Subtype/FreeText/F 4/NM(a)/Rect[30 140 270 270]/C[1 1 0]/IC[0 1 0]/BS<</W 2/S/S>>"+
		"/DA(0 0 1 rg /Helv 12 Tf)/Contents(Look here)%s>>", entries)
	return w.bytes(catalog, "")
}
