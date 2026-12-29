package pdftest

import "fmt"

// TreeTexts are the texts of the pages of Tree.
func TreeTexts() []string {
	return []string{"From the root", "From one node", "From two nodes", "Mostly its own", "Not turned", "Own font", "Last page"}
}

// Tree has pages that take their fonts, pictures, size, crop box and rotation from different nodes of the page tree, some
// of them from two levels above. What is closer to a page is different from what is above it. rootEntries are more
// entries of the root.
func Tree(rootEntries string) []byte {
	d := newDocument()
	texts := TreeTexts()
	content := func(page int, font, drawing string) int {
		return d.stream("", fmt.Sprintf("BT /%s 18 Tf 60 140 Td (%s) Tj ET q /%s Do Q", font, texts[page], drawing))
	}
	square := func(at int) int {
		return d.stream("/Type/XObject/Subtype/Form/BBox[0 0 400 400]", fmt.Sprintf("0.2 0.5 0.8 rg %d 180 40 20 re f", at))
	}
	page := func(parent int, entries string, content int) int {
		return d.add("<</Type/Page/Parent %d 0 R/Contents %d 0 R%s>>", parent, content, entries)
	}
	outer, inner, wide := d.reserve(), d.reserve(), d.reserve()
	list := d.add("<</Font<</Inner %d 0 R>>/XObject<</Square %d 0 R>>>>", d.bold, square(120))
	size := d.add("[0 0 300 260]")

	first := page(d.tree, "", content(0, "Root", "Square"))
	second := page(outer, "", content(1, "Outer", "Drawing"))
	third := page(inner, "", content(2, "Inner", "Square"))
	fourth := page(inner, fmt.Sprintf("/MediaBox[0 0 320 240]/CropBox[0 0 310 230]/Rotate 270/Resources<</Font<</Own %d 0 R>>/XObject<</Square %d 0 R>>>>",
		d.bold, square(180)), content(3, "Own", "Square"))
	fifth := page(outer, "/Rotate 0", content(4, "Outer", "Drawing"))
	sixth := page(wide, fmt.Sprintf("/Resources<</Font<</Own %d 0 R>>/XObject<</Square %d 0 R>>>>", d.bold, square(200)), content(5, "Own", "Square"))
	last := page(d.tree, "", content(6, "Root", "Square"))

	d.set(outer, "<</Type/Pages/Parent %d 0 R/Count 4/Kids[%d 0 R %d 0 R %d 0 R]/Rotate 90/Resources<</Font<</Outer %d 0 R>>/XObject<</Drawing %d 0 R>>>>>>",
		d.tree, second, inner, fifth, d.regular, square(80))
	d.set(inner, "<</Type/Pages/Parent %d 0 R/Count 2/Kids[%d 0 R %d 0 R]/CropBox[20 20 280 250]/Resources %d 0 R>>", outer, third, fourth, list)
	d.set(wide, "<</Type/Pages/Parent %d 0 R/Count 1/Kids[%d 0 R]/MediaBox %d 0 R/Rotate 180>>", d.tree, sixth, size)
	d.set(d.tree, "<</Type/Pages/Count %d/Kids[%d 0 R %d 0 R %d 0 R %d 0 R]/MediaBox[0 0 400 300]/Resources<</Font<</Root %d 0 R>>/XObject<</Square %d 0 R>>>>%s>>",
		len(texts), first, outer, wide, last, d.regular, square(60), rootEntries)
	d.set(d.catalog, "<</Type/Catalog/Pages %d 0 R>>", d.tree)
	return d.bytes(d.catalog, "")
}
