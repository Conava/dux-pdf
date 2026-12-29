package pdftest

import (
	"encoding/hex"
	"fmt"
)

// Borrowed is a way in which something takes from the page that shows it what its own list of resources should have.
type Borrowed string

const (
	// ListedLate has a letter whose image only the last page lists.
	ListedLate Borrowed = "a font whose image only a later page lists"
	// FaxDrawing has a letter with a fax image inside, as Ghostscript writes them. The text has letters to redact.
	FaxDrawing Borrowed = "a font with a fax image inside of a letter"
	// These can't be redacted, because the last page would lose what it takes from its list.
	UnreadableDrawing Borrowed = "a font with a letter that can't be read and has an image of the page"
	OtherColors       Borrowed = "a font whose colors mean something else on each page"
	FormWithoutFont   Borrowed = "a form whose own list lacks its font"
	FontWithoutImage  Borrowed = "a font whose own list lacks its image"
	FormInLetter      Borrowed = "a form in a letter that has a list like the font, but both lack its image"
	FormOnTwoPages    Borrowed = "a form whose own list lacks its image, first on a page that doesn't have it either"
)

// BorrowedArea is around letters on the first page of BorrowedLists.
var BorrowedArea = [4]float64{91, 294, 109, 320}

// BorrowedLists is a file of three pages. The first one has "abbbab" in Helvetica or, for FaxDrawing, in the font of the others.
func BorrowedLists(kind Borrowed) []byte {
	d := newDocument()
	image := func(data string) int {
		return d.stream("/Type/XObject/Subtype/Image/Width 8/Height 2/BitsPerComponent 1/ImageMask true", data)
	}
	const shape = "100 0 0 0 100 100 d1 "
	first, second, own := shape+"0 0 50 50 re f", shape+"100 0 0 100 0 0 cm /Xb Do", ""
	switch kind {
	case FaxDrawing:
		fax, err := hex.DecodeString("26a0a86161038338")
		if err != nil {
			panic(err)
		}
		second = shape + "100 0 0 100 0 0 cm\nBI\n/IM true\n/W 32\n/H 8\n/BPC 1\n/F/CCF\n/DP<</K -1\n/Columns 32>>\nID " + string(fax) + "\nEI"
	case UnreadableDrawing:
		second += " ) f"
	case OtherColors:
		second = "100 0 d0 .5 .2 .1 rg 0 0 50 50 re f"
	case FontWithoutImage:
		own = "/Resources<<>>"
	}
	form := func(content string) int {
		return d.stream("/Type/XObject/Subtype/Form/BBox[0 0 400 400]/Resources<<>>", content)
	}
	if kind == FormInLetter {
		own, second = fmt.Sprintf("/Resources<</XObject<</Fm %d 0 R>>>>", form("100 0 0 100 0 0 cm /Xb Do")), shape+"/Fm Do"
	}
	font := d.add("<</Type/Font/Subtype/Type3/FontMatrix[.01 0 0 .01 0 0]/FontBBox[0 0 100 100]/FirstChar 97/LastChar 98/Widths[100 100]"+
		"/Encoding<</Differences[97/a/b]>>/CharProcs<</a %d 0 R/b %d 0 R>>%s>>", d.stream("", first), d.stream("", second), own)
	list := fmt.Sprintf("/Font<</F1 %d 0 R>>", font)
	last := fmt.Sprintf("%s/XObject<</Xb %d 0 R>>", list, image("\xf0\x33"))
	middle, content := "BT /F1 20 Tf 50 200 Td (aa) Tj ET", "BT /F1 20 Tf 50 200 Td (ab) Tj ET"
	switch kind {
	case OtherColors:
		middle = content
		last += "/ColorSpace<</DefaultRGB[/CalRGB<</WhitePoint[.95 1 1.08]/Gamma[4 4 4]>>]>>"
	case FormWithoutFont:
		last = fmt.Sprintf("%s/XObject<</Fm %d 0 R>>", list, form(content))
		content = "/Fm Do"
	case FormOnTwoPages:
		shown := form("100 0 0 100 50 50 cm /Xb Do")
		list = fmt.Sprintf("/XObject<</Fm %d 0 R>>", shown)
		last = fmt.Sprintf("/XObject<</Fm %d 0 R/Xb %d 0 R>>", shown, image("\xf0\x33"))
		middle, content = "/Fm Do", "/Fm Do"
	}
	other := d.regular
	if kind == FaxDrawing {
		other = font
	}
	for _, page := range [][2]string{
		{fmt.Sprintf("/Font<</F1 %d 0 R>>", other), "BT /F1 20 Tf 50 300 Td (abbbab) Tj ET"},
		{list, middle},
		{last, content},
	} {
		d.kids = append(d.kids, d.add("<</Type/Page/Parent %d 0 R/MediaBox[0 0 400 400]/Resources<<%s>>/Contents %d 0 R>>", d.tree, page[0], d.stream("", page[1])))
	}
	return d.finish("")
}

// TwoLengthsArea is around the last character of TwoLengths.
var TwoLengthsArea = [4]float64{148, 294, 162, 320}

// TwoLengths has a font with the codes <20> and <0020>, which are the same number. The second one stands for the secret.
func TwoLengths(secret string) []byte {
	d := newDocument()
	codes := d.stream("/Type/CMap/CMapName/One/CIDSystemInfo<</Registry(Adobe)/Ordering(Identity)/Supplement 0>>",
		"begincmap 2 begincodespacerange <20> <20> <0000> <00ff> endcodespacerange 1 begincidrange <0000> <00ff> 0 endcidrange "+
			"1 begincidchar <20> 32 endcidchar endcmap")
	meanings := ""
	for _, c := range secret {
		meanings += fmt.Sprintf("%04x", c)
	}
	table := d.stream("", fmt.Sprintf("begincmap 1 begincodespacerange <0000> <00ff> endcodespacerange "+
		"4 beginbfchar <20> <0020> <0041> <0041> <0042> <0042> <0020> <%s> endbfchar endcmap", meanings))
	descriptor := d.add("<</Type/FontDescriptor/FontName/ABCDEF+Bars/Flags 4/FontBBox[0 -200 500 800]/ItalicAngle 0/Ascent 800/Descent -200"+
		"/CapHeight 700/StemV 40/FontFile3 %d 0 R>>", d.stream("/Subtype/CIDFontType0C", string(numberedFont([]byte(" AB")))))
	inner := d.add("<</Type/Font/Subtype/CIDFontType0/BaseFont/ABCDEF+Bars/CIDSystemInfo<</Registry(Adobe)/Ordering(Identity)/Supplement 0>>"+
		"/DW 500/FontDescriptor %d 0 R>>", descriptor)
	font := d.add("<</Type/Font/Subtype/Type0/BaseFont/ABCDEF+Bars/Encoding %d 0 R/DescendantFonts[%d 0 R]/ToUnicode %d 0 R>>", codes, inner, table)
	for _, content := range []string{"BT /F1 20 Tf 50 300 Td <0041200042> Tj 100 0 Td <0020> Tj ET", "BT /F1 20 Tf 50 300 Td <0041> Tj ET"} {
		d.kids = append(d.kids, d.add("<</Type/Page/Parent %d 0 R/MediaBox[0 0 400 400]/Resources<</Font<</F1 %d 0 R>>>>/Contents %d 0 R>>",
			d.tree, font, d.stream("", content)))
	}
	return d.finish("")
}
