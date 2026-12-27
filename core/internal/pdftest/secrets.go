package pdftest

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf16"
)

// SecretWord is on the first page of Secrets in every way a file can hold a text, all of it in SecretArea or without a
// place. SharedWord is in a content stream that both of its pages show, below the area.
const (
	SecretWord = "Quavondrel"
	SharedWord = "Brimtassle"

	secretStart, secretEnd = "Quavon", "drel"
)

// SecretArea is in user space.
var SecretArea = [4]float64{40, 480, 560, 800}

// SecretAnnots are the entries of the first page that lie in the area, without the answer and the popup that go with
// one of them.
var SecretAnnots = []int{0, 1, 4}

func secretText(s string) string {
	var b strings.Builder
	b.WriteString("<FEFF")
	for _, unit := range utf16.Encode([]rune(s)) {
		fmt.Fprintf(&b, "%04X", unit)
	}
	return b.String() + ">"
}

// Secrets puts attributes, such as a rotation, into the first page. It has a pattern in the area, which nothing can be
// taken out of, so the page can only become a picture.
func Secrets(attributes string) []byte {
	return secrets(attributes, "q /Pattern cs /P scn 300 500 90 20 re f Q")
}

// PlainSecrets is Secrets without the pattern.
func PlainSecrets(attributes string) []byte { return secrets(attributes, "") }

func secrets(attributes, pattern string) []byte {
	d := newDocument()
	word := secretText(SecretWord)
	d.info = "/Subject2(" + SecretWord + ")"
	layer := d.add("<</Type/OCG/Name(Layer)>>")
	form := d.stream("/Type/XObject/Subtype/Form/BBox[0 0 300 40]/Resources<</Font<</F1 "+fmt.Sprint(d.regular)+" 0 R>>>>", text("F1", 12, 0, 10, SecretWord))
	told := d.stream("/Type/Metadata/Subtype/XML", "<x>Another "+SecretWord+"</x>")
	bare := d.stream(fmt.Sprintf("/Type/XObject/Subtype/Form/BBox[0 0 300 40]/Metadata %d 0 R", told), text("F1", 12, 0, 10, "Without resources"))
	mask := d.stream("/Type/XObject/Subtype/Form/BBox[0 0 600 800]/Group<</S/Transparency/CS/DeviceGray>>/Resources<</Font<</F1 "+fmt.Sprint(d.regular)+" 0 R>>>>", "1 g "+text("F1", 12, 50, 600, SecretWord))
	shape := d.stream("", "500 0 0 0 500 500 d1 0 0 500 500 re f % "+SecretWord)
	drawn := d.add("<</Type/Font/Subtype/Type3/FontBBox[0 0 500 500]/FontMatrix[0.001 0 0 0.001 0 0]/CharProcs<</a %d 0 R>>/Encoding<</Differences[97/a]>>/FirstChar 97/LastChar 97/Widths[500]/Resources<<>>>>", shape)
	tile := d.stream("/Type/Pattern/PatternType 1/PaintType 1/TilingType 1/BBox[0 0 90 20]/XStep 90/YStep 20/Resources<</Font<</F1 "+fmt.Sprint(d.regular)+" 0 R>>>>", text("F1", 12, 0, 5, SecretWord))
	// Both pages list everything, but only the first uses the secrets.
	resources := d.add("<</Font<</F1 %d 0 R/F2 %d 0 R/F3 %d 0 R>>/XObject<</Fm1 %d 0 R/Fm2 %d 0 R>>/ExtGState<</Gs1<</SMask<</S/Luminosity/G %d 0 R>>>>/Gs2<</SMask/None>>>>/Pattern<</P %d 0 R>>/Properties<</L %d 0 R/Mc1<</ActualText %s>>>>>>",
		d.regular, d.bold, drawn, form, bare, mask, tile, layer, word)

	shared := d.stream("", text("F1", 12, 60, 300, SharedWord))
	content := d.reserve()
	write := func(body string) { d.set(content, "<</Length %d>>\nstream\n%s\nendstream", len(body), body) }
	write(text("F1", 12, 60, 700, SecretWord+" before it was changed"))

	thumb := d.stream("/Width 10/Height 1/ColorSpace/DeviceGray/BitsPerComponent 8", SecretWord)
	private := d.stream("", "An older "+SecretWord)
	about := d.stream("/Type/Metadata/Subtype/XML", "<x>"+SecretWord+"</x>")
	xmp := d.stream("/Type/Metadata/Subtype/XML", "<title>"+SecretWord+"</title>")
	annots := d.reserve()
	entries := fmt.Sprintf("/MediaBox[0 0 600 850]/Resources %d 0 R/StructParents 0/Annots %d 0 R%s", resources, annots, attributes)
	first := d.add("<</Type/Page/Parent %d 0 R/Contents[%d 0 R %d 0 R]%s/Thumb %d 0 R/Metadata %d 0 R/PieceInfo<</App<</Private %d 0 R/Name %s>>>>>>",
		d.tree, shared, content, entries, thumb, about, private, word)
	second := d.add("<</Type/Page/Parent %d 0 R/MediaBox[0 0 600 850]/Resources %d 0 R/Contents[%d 0 R %d 0 R]>>",
		d.tree, resources, shared, d.stream("", text("F2", 14, 60, 740, "Second page")+"q 1 0 0 1 60 600 cm /Fm2 Do Q /Gs2 gs"))
	d.kids = []int{first, second}

	common := fmt.Sprintf("/P %d 0 R/F 4", first)
	link := d.add("<</Type/Annot/Subtype/Link/Rect[60 700 200 715]/Border[0 0 0]/A<</S/URI/URI(https://example.org/%s)>>%s>>", SecretWord, common)
	look := d.stream("/Type/XObject/Subtype/Form/BBox[0 0 100 20]/Resources<</Font<</F1 "+fmt.Sprint(d.regular)+" 0 R>>>>", text("F1", 9, 0, 5, SecretWord))
	note, popup := d.reserve(), d.reserve()
	d.set(note, "<</Type/Annot/Subtype/FreeText/Rect[60 660 160 680]/NM(note)/Contents %s/RC(<p>%s</p>)/AP<</N %d 0 R>>/Popup %d 0 R%s>>", word, SecretWord, look, popup, common)
	d.set(popup, "<</Type/Annot/Subtype/Popup/Rect[60 560 160 580]/Parent %d 0 R/Contents(%s)%s>>", note, SecretWord, common)
	answer := d.add("<</Type/Annot/Subtype/Text/Rect[60 660 80 680]/NM(answer)/IRT %d 0 R/Contents(Yes, %s)%s>>", note, SecretWord, common)
	field, widget := d.reserve(), d.reserve()
	d.set(widget, "<</Type/Annot/Subtype/Widget/Rect[60 520 260 540]/Parent %d 0 R/AP<</N %d 0 R>>/MK<</CA(%s)>>/F 4>>", field, look, SecretWord)
	d.set(field, "<</FT/Tx/T(name)/V %s/DV(%s)/DA(/F1 12 Tf)/Kids[%d 0 R]>>", word, SecretWord, widget)
	stays := d.add("<</Type/Annot/Subtype/Link/Rect[60 100 200 115]/Border[0 0 0]/Dest[%d 0 R/Fit]%s>>", second, common)
	d.set(annots, "[%d 0 R %d 0 R %d 0 R %d 0 R %d 0 R]", link, note, answer, stays, widget)

	hybrid := d.stream("", "The office document with "+SecretWord)
	xfa := d.stream("", "<xfa>"+SecretWord+"</xfa>")
	// It says that it is on the page, but the page doesn't list it.
	lost := d.add("<</Type/Annot/Subtype/Widget/Rect[0 0 0 0]/P %d 0 R/FT/Tx/T(lost)/V(%s)>>", first, SecretWord)
	formDict := d.add("<</Fields[%d 0 R %d 0 R]/CO[%d 0 R]/XFA %d 0 R/DR %d 0 R/DA(/F1 12 Tf)>>", field, lost, field, xfa, resources)
	template := d.add("<</Type/Template/MediaBox[0 0 600 850]/Resources %d 0 R/Contents %d 0 R>>", resources, content)
	structure, part, span, other := d.reserve(), d.reserve(), d.reserve(), d.reserve()
	d.set(structure, "<</Type/StructTreeRoot/K %d 0 R/ParentTree<</Nums[0[%d 0 R]]>>/IDTree<</Names[(%s) %d 0 R]>>>>", part, span, SecretWord, span)
	d.set(part, "<</S/Sect/P %d 0 R/T(%s)/K[%d 0 R %d 0 R]>>", structure, SecretWord, span, other)
	d.set(span, "<</S/Span/P %d 0 R/Pg %d 0 R/ID(%s)/ActualText %s/Alt(%s)/E(%s)/A<</O/Table/Summary(%s)>>/K[0<</Type/MCR/Pg %d 0 R/MCID 1/Stm %d 0 R>><</Type/OBJR/Obj %d 0 R>>]>>",
		part, first, SecretWord, word, SecretWord, SecretWord, SecretWord, first, form, form)
	d.set(other, "<</S/P/P %d 0 R/Pg %d 0 R/Alt(Told about page two)/K 0>>", part, second)

	whole := d.finish(fmt.Sprintf("/MarkInfo<</Marked true>>/StructTreeRoot %d 0 R/AcroForm %d 0 R/Metadata %d 0 R/PieceInfo<</App<</Private(%s)>>>>/OwnData(%[4]s)/Names<</Templates<</Names[(one) %d 0 R]>>>>/OCProperties<</OCGs[%d 0 R]/D<</OFF[%d 0 R]>>>>",
		structure, formDict, xmp, SecretWord, template, layer, layer))

	write(strings.Join([]string{
		text("F1", 12, 60, 700, SecretWord), "/Span/Mc1 BDC", text("F1", 12, 60, 680, "abc"), "EMC",
		fmt.Sprintf("BT /F1 12 Tf 60 660 Td (%s) Tj (%s) Tj ET", secretStart, secretEnd),
		"q 1 0 0 1 60 630 cm /Fm1 Do Q",
		"BT 3 Tr /F1 12 Tf 60 620 Td (" + SecretWord + ") Tj 0 Tr ET",
		"/OC/L BDC", text("F1", 12, 60, 600, SecretWord), "EMC",
		"q 30 0 0 30 60 550 cm BI /W 10 /H 1 /CS /G /BPC 8 ID " + SecretWord + " EI Q",
		"/Span<</ActualText " + word + "/Alt(" + SecretWord + ")>>BDC", text("F1", 12, 60, 530, "def"), "EMC",
		"BT /F3 20 Tf 60 500 Td (a) Tj ET",
		text("F1", 12, 60, 420, "This line stays readable."), text("F1", 12, 60, 400, "So does the next one."),
		"0 0.5 0 rg 60 200 100 50 re f",
		"q /Gs1 gs 0 0 1 rg 50 590 200 20 re f Q",
		pattern,
	}, "\n"))
	return d.addRevision(whole, content, fmt.Sprintf("/AdditionalStreams[/application#2Fvnd.oasis.opendocument.text %d 0 R]", hybrid))
}

// addRevision writes an object once more behind the file, as a program does that only adds its changes.
func (d *document) addRevision(whole []byte, number int, trailer string) []byte {
	last := bytes.LastIndex(whole, []byte("startxref\n"))
	var before int
	_, _ = fmt.Sscan(string(whole[last+len("startxref\n"):]), &before)
	out := bytes.NewBuffer(bytes.Clone(whole))
	at := out.Len()
	fmt.Fprintf(out, "%d 0 obj\n%s\nendobj\n", number, d.objects[number-1])
	start := out.Len()
	fmt.Fprintf(out, "xref\n%d 1\n%010d 00000 n \ntrailer\n<</Size %d/Root %d 0 R/Info %d 0 R/Prev %d%s>>\nstartxref\n%d\n%%%%EOF\n",
		number, at, len(d.objects)+1, d.catalog, len(d.objects), before, trailer, start)
	return out.Bytes()
}

// Readable has lines that are hard to read in the right order: shapes that stand for several letters, text from right to
// left with numbers and brackets, a character of two halves, words apart only by their places, a word divided at the
// end of a line, small raised numbers and turned text.
func Readable() []byte {
	d := newDocument()
	characters := d.stream("", `begincmap 1 begincodespacerange <0000><ffff> endcodespacerange 12 beginbfchar
<0001><006600660069> <0002><05D0> <0003><05D1> <0004><05D2> <0005><0028> <0006><0029> <0007><D83DDE00> <0008><05B7> <0009><6F22> <000A><006F> <000B><0063> <000C><0065> endbfchar endcmap`)
	about := d.add("<</Type/FontDescriptor/FontName/Test/Flags 4/FontBBox[0 -200 1000 800]/ItalicAngle 0/Ascent 800/Descent -200/CapHeight 700/StemV 80>>")
	descendant := d.add("<</Type/Font/Subtype/CIDFontType2/BaseFont/Test/CIDSystemInfo<</Registry(Adobe)/Ordering(Identity)/Supplement 0>>/DW 600/W[8[0]]/FontDescriptor %d 0 R>>", about)
	font := d.add("<</Type/Font/Subtype/Type0/BaseFont/Test/Encoding/Identity-H/DescendantFonts[%d 0 R]/ToUnicode %d 0 R>>", descendant, characters)
	content := d.stream("", strings.Join([]string{
		text("F2", 20, 60, 780, "Heading"),
		"BT /F1 12 Tf 60 740 Td [(W)80(o)-10(rds)-900(apart)] TJ 0 -16 Td (divi-) Tj 0 -16 Td (ded here) Tj ET",
		"BT /F3 12 Tf 60 680 Td <000A0001000B000C> Tj ET",
		"BT /F3 12 Tf 60 650 Td <000200080003000400050003000200060004> Tj /F1 12 Tf ( 12 end) Tj ET",
		"BT /F3 12 Tf 60 620 Td <0007000900090007> Tj ET",
		"BT /F1 12 Tf 60 590 Td (E = mc) Tj 6 Ts /F1 7 Tf (2) Tj 0 Ts /F2 12 Tf ( bold) Tj ET",
		"BT /F1 12 Tf 0 1 -1 0 400 600 Tm (upwards text) Tj ET",
		"BT /F1 12 Tf 0.866 0.5 -0.5 0.866 200 400 Tm (slanted text) Tj ET",
		"BT /F1 12 Tf 0.7071 0.7071 -0.7071 0.7071 300 400 Tm (steeper text) Tj ET",
	}, "\n"))
	page := d.add("<</Type/Page/Parent %d 0 R/MediaBox[0 0 595 842]/Resources<</Font<</F1 %d 0 R/F2 %d 0 R/F3 %d 0 R>>>>/Contents %d 0 R>>",
		d.tree, d.regular, d.bold, font, content)
	d.kids = append(d.kids, page)
	return d.finish("")
}

// Replaced has text of its author in place of what is drawn, twice for two pieces that lie apart. PDFium returns all of
// it at the place of the first piece.
func Replaced() []byte {
	d := newDocument()
	d.page(595, 842, "", strings.Join([]string{
		"/Span<</ActualText(" + SecretWord + " Smith)>>BDC", text("F1", 12, 60, 700, "First "), text("F1", 12, 300, 700, "second"), "EMC",
		text("F1", 12, 60, 680, "Between"),
		"/Span<</ActualText(Kept words)>>BDC", text("F1", 12, 60, 600, "Third "), text("F1", 12, 300, 600, "fourth"), "EMC",
	}, "\n"))
	return d.finish("")
}

// PhotoPage shows a picture full of noise, which only a JPEG makes small.
func PhotoPage() []byte {
	const side = 700
	raw := make([]byte, 0, side*side*3)
	seed := uint32(1)
	for y := range side {
		for x := range side {
			seed = seed*1664525 + 1013904223
			noise := int(seed>>24) % 24
			raw = append(raw, byte(60+x*150/side+noise), byte(60+y*150/side+noise), byte(120+noise))
		}
	}
	d := newDocument()
	image := d.stream(fmt.Sprintf("/Type/XObject/Subtype/Image/Width %d/Height %d/ColorSpace/DeviceRGB/BitsPerComponent 8/Filter/FlateDecode", side, side), string(Deflate(raw)))
	content := d.stream("", "q 300 0 0 300 0 0 cm /Im1 Do Q")
	d.kids = append(d.kids, d.add("<</Type/Page/Parent %d 0 R/MediaBox[0 0 300 300]/Resources<</XObject<</Im1 %d 0 R>>>>/Contents %d 0 R>>", d.tree, image, content))
	return d.finish("")
}
