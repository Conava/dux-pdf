package pdftest

import (
	"fmt"
	"slices"
	"strings"
)

// PictureArea is where the first page of SamePicture has its picture, in user space.
var PictureArea = [4]float64{40, 240, 160, 320}

// These are content for a page of SamePicture. The twin is another object with the same picture, and the other one is
// different. Nothing can be cut out of the pattern, which is in PictureArea.
const (
	ShowPicture = "q 100 0 0 60 50 50 cm /Im1 Do Q "
	ShowTwin    = "q 100 0 0 60 50 50 cm /Im2 Do Q "
	CutPicture  = "q 50 50 20 20 re W n 100 0 0 60 50 50 cm /Im1 Do Q "
	CutTwin     = "q 50 50 20 20 re W n 100 0 0 60 50 50 cm /Im2 Do Q "
	// On these it is there without being seen.
	ClearPicture  = "q /Clear gs 100 0 0 60 50 50 cm /Im1 Do Q "
	LayerPicture  = "/OC /Off BDC q 100 0 0 60 50 50 cm /Im1 Do Q EMC "
	CornerPicture = "q 50 50 m 150 50 l 150 80 l 100 110 l 50 110 l h W n 100 0 0 60 50 50 cm /Im1 Do Q "
	ShowOther     = "q 100 0 0 60 50 120 cm /Im3 Do Q "
	ShowPattern   = "q /Pattern cs /P scn 60 260 20 20 re f Q "
)

// SamePicture is a file whose first page has a picture in PictureArea and this content. Each of the others only has its
// content. All list all pictures.
func SamePicture(first string, others ...string) []byte {
	d := newDocument()
	image := func(kind int) int {
		pixels := make([]byte, 40*20)
		for i := range pixels {
			pixels[i] = byte(i*i*7 + i*kind + 100)
		}
		return d.stream("/Type/XObject/Subtype/Image/Width 40/Height 20/ColorSpace/DeviceGray/BitsPerComponent 8", string(pixels))
	}
	pattern := d.stream("/Type/Pattern/PatternType 1/PaintType 1/TilingType 1/BBox[0 0 9 9]/XStep 9/YStep 9/Resources<</Font<</F1 "+fmt.Sprint(d.regular)+" 0 R>>>>", text("F1", 6, 1, 2, "x"))
	layer := d.add("<</Type/OCG/Name(Layer)>>")
	resources := d.add("<</Font<</F1 %d 0 R>>/XObject<</Im1 %d 0 R/Im2 %d 0 R/Im3 %d 0 R>>/Pattern<</P %d 0 R>>"+
		"/ExtGState<</Clear<</ca 0>>>>/Properties<</Off %d 0 R>>>>", d.regular, image(31), image(31), image(5), pattern, layer)
	for i, content := range append([]string{"q 100 0 0 60 50 250 cm /Im1 Do Q " + first + text("F1", 12, 50, 200, "Page 1")}, others...) {
		if i > 0 {
			content += strings.TrimSpace(text("F1", 12, 50, 200, fmt.Sprintf("Page %d", i+1)))
		}
		d.kids = append(d.kids, d.add("<</Type/Page/Parent %d 0 R/MediaBox[0 0 200 350]/Resources %d 0 R/Contents %d 0 R>>", d.tree, resources, d.stream("", content)))
	}
	if slices.Contains(others, LayerPicture) {
		return d.finish(fmt.Sprintf("/OCProperties<</OCGs[%d 0 R]/D<</OFF[%d 0 R]>>>>", layer, layer))
	}
	return d.finish("")
}
