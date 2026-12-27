package pdftest

import "fmt"

// Personal is a report with a name and a telephone number. The first page has a drawing, which a redaction can cut out,
// and the second a pattern, which nothing can be taken out of, so a mark on it turns that page into a picture. It has
// a table of contents and an attachment, and subject, when it isn't empty, is in its properties.
func Personal(subject string) []byte {
	d := newDocument()
	if subject != "" {
		d.info = "/Subject(" + subject + ")"
	}
	d.page(595, 842, "", text("F2", 20, 60, 780, "Heating outage in Block C")+
		text("F1", 12, 60, 720, "Reported by Mrs Oduya, flat 14")+
		text("F1", 12, 60, 700, "Telephone 0151 496 0372")+
		text("F1", 12, 60, 680, "The heating works again since Saturday.")+
		"0 0.35 0.7 rg 60 520 180 60 re f")

	// text in the cell of a pattern is something that can't be cut out
	tile := d.stream(fmt.Sprintf("/Type/Pattern/PatternType 1/PaintType 1/TilingType 1/BBox[0 0 30 10]/XStep 30/YStep 10/Resources<</Font<</F1 %d 0 R>>>>", d.regular), "0.6 g "+text("F1", 6, 2, 3, "copy"))
	content := d.stream("", text("F2", 20, 60, 780, "Second visit")+
		text("F1", 12, 60, 720, "Mrs Oduya was at home.")+
		text("F1", 12, 60, 700, "The radiators are warm.")+
		"q /Pattern cs /P scn 60 520 180 60 re f Q")
	second := d.add("<</Type/Page/Parent %d 0 R/MediaBox[0 0 595 842]/Resources<</Font<</F1 %d 0 R/F2 %d 0 R>>/Pattern<</P %d 0 R>>>>/Contents %d 0 R>>",
		d.tree, d.regular, d.bold, tile, content)
	d.kids = append(d.kids, second)

	outline, first := d.reserve(), d.reserve()
	d.set(outline, "<</Type/Outlines/First %d 0 R/Last %d 0 R/Count 1>>", first, first)
	d.set(first, "<</Title(Visits)/Parent %d 0 R/Dest[%d 0 R/Fit]>>", outline, second)
	file := d.stream("/Type/EmbeddedFile", "A list of the parts that were changed.")
	spec := d.add("<</Type/Filespec/F(parts.txt)/UF(parts.txt)/EF<</F %d 0 R>>>>", file)
	return d.finish(fmt.Sprintf("/Outlines %d 0 R/Names<</EmbeddedFiles<</Names[(parts.txt) %d 0 R]>>>>", outline, spec))
}
