package pdftest

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
)

// OldFont is a way in which programs write fonts that is unusual today.
type OldFont string

const (
	TeXBitmaps     OldFont = "bitmaps of pdfTeX, named after their codes"
	CountedBitmaps OldFont = "bitmaps of Ghostscript, counted as they come up"
	VariantNames   OldFont = "names of variants, such as one.os"
	DotSections    OldFont = "glyphs with the operator dotsection"
	OldMoves       OldFont = "Type 1 glyphs with the operator 15"
	DefinedSystem  OldFont = "a table of meanings with def in its dictionary"
	OneByteCodes   OldFont = "a composite font with codes of one byte"
	SmoothState    OldFont = "a graphics state of macOS"
	BorrowedFont   OldFont = "drawings that take a font from the page"
	// Only in these two the second page is there twice. The other time its drawings find another font.
	OtherBorrowed    OldFont = "drawings that take another font from each page"
	BorrowedByOthers OldFont = "the same, but the first page doesn't have the font"
)

// The text of OldFonts. Every letter is ten points wide.
const (
	OldFontsFirst  = "Open %s fine."
	OldFontsSecond = "Zoom 12 of fine."
)

// OldFontsArea is around the secret of OldFonts when it has six letters.
var OldFontsArea = [4]float64{100, 294, 160, 320}

// OldFonts is a file whose pages share a font of this kind. The font has their letters and no others.
func OldFonts(kind OldFont, secret string) []byte {
	d := newDocument()
	first, second := fmt.Sprintf(OldFontsFirst, secret), OldFontsSecond
	var letters []byte // as they come up
	for _, c := range []byte(first + second) {
		if !slices.Contains(letters, c) {
			letters = append(letters, c)
		}
	}
	coded := func(c byte) string { return fmt.Sprintf("%02x", c) }
	if kind == CountedBitmaps {
		coded = func(c byte) string { return fmt.Sprintf("%02x", slices.Index(letters, c)) }
	}
	font, more, other := 0, "", ""
	switch kind {
	case DotSections, OldMoves, DefinedSystem, OneByteCodes, SmoothState:
		font = d.outlined(kind, letters)
		if kind == SmoothState {
			more = "/ExtGState<</Gs1<</Type/ExtGState/AAPL:AA true>>>>"
		}
	case BorrowedFont, OtherBorrowed, BorrowedByOthers:
		font = d.drawings(kind, letters)
		more, other = fmt.Sprintf("/F2 %d 0 R", d.regular), fmt.Sprintf("/F2 %d 0 R", d.regular)
		if kind != BorrowedFont {
			other = fmt.Sprintf("/F2 %d 0 R", d.bold)
		}
	default:
		font = d.drawings(kind, letters)
	}
	lines := []string{first, second}
	if kind == OtherBorrowed || kind == BorrowedByOthers {
		lines = append(lines, second)
	}
	for i, line := range lines {
		var codes strings.Builder
		for _, c := range []byte(line) {
			codes.WriteString(coded(c))
		}
		content := fmt.Sprintf("BT /F1 20 Tf 50 300 Td <%s> Tj ET", codes.String())
		if kind == BorrowedByOthers && i == 0 {
			content = strings.Replace(content, "F1", "F3", 1)
		}
		resources := fmt.Sprintf("/Font<</F1 %d 0 R>>%s", font, more)
		switch kind {
		case SmoothState:
			content = "/Gs1 gs " + content
		case BorrowedFont, OtherBorrowed, BorrowedByOthers:
			resources = fmt.Sprintf("/Font<</F1 %d 0 R%s>>", font, []string{more, other, more}[i])
			if kind == BorrowedByOthers && i == 0 {
				resources = "/Font<</F3<</Type/Font/Subtype/Type1/BaseFont/Courier/Encoding/WinAnsiEncoding>>>>"
			}
		}
		d.kids = append(d.kids, d.add("<</Type/Page/Parent %d 0 R/MediaBox[0 0 400 400]/Resources<<%s>>/Contents %d 0 R>>",
			d.tree, resources, d.stream("", content)))
	}
	return d.finish("")
}

// bars are different for every letter: x and width of upright bars in thousandths.
func bars(c byte) (list [][2]int) {
	for bit := range 7 {
		if c>>bit&1 != 0 {
			list = append(list, [2]int{40 + 60*bit, 40})
		}
	}
	return list
}

func (d *document) drawings(kind OldFont, letters []byte) int {
	sorted := slices.Sorted(slices.Values(letters))
	code := func(c byte) int { return int(c) }
	name := func(c byte) string { return fmt.Sprintf("a%d", c) }
	matrix, resources := "[.01 0 0 .01 0 0]", "/Resources<</ProcSet[/PDF/ImageB]>>"
	switch kind {
	case CountedBitmaps:
		sorted = letters
		code = func(c byte) int { return slices.Index(letters, c) }
		name = func(c byte) string { return fmt.Sprintf("a%d", code(c)) }
		matrix, resources = "[1 0 0 1 0 0]", ""
	case VariantNames, BorrowedFont, OtherBorrowed, BorrowedByOthers:
		name = func(c byte) string {
			digits := map[byte]string{'1': "one", '2': "two", ' ': "space", '.': "period"}
			if digits[c] != "" {
				return digits[c] + ".os"
			}
			return string(rune(c)) + ".os"
		}
		if kind != VariantNames {
			resources = ""
		}
	}
	// In units of the drawings a letter is half as wide as the size.
	unit := 0.05
	if matrix[1] == '1' {
		unit = 0.0005
	}
	var names, procs, widths strings.Builder
	low, high := 255, 0
	for _, c := range sorted {
		low, high = min(low, code(c)), max(high, code(c))
	}
	all := make([]float64, high-low+1)
	for _, c := range sorted {
		all[code(c)-low] = 1000 * unit / 2 * 2
		fmt.Fprintf(&names, "%d/%s ", code(c), name(c))
		var content strings.Builder
		fmt.Fprintf(&content, "%g 0 0 %g %g %g d1\n", 1000*unit, -200*unit, 1000*unit, 800*unit)
		if matrix[1] == '.' && resources == "" {
			if c != ' ' {
				fmt.Fprintf(&content, "BT /F2 %g Tf (%c) Tj ET", 1600*unit, c)
			}
		} else if c != ' ' {
			for _, bar := range bars(c) {
				fmt.Fprintf(&content, "%g 0 %g %g re\n", float64(bar[0])*2*unit, float64(bar[1])*2*unit, 700*2*unit)
			}
			content.WriteString("f")
		}
		fmt.Fprintf(&procs, "/%s %d 0 R", name(c), d.stream("", content.String()))
	}
	for _, width := range all {
		fmt.Fprintf(&widths, "%g ", width)
	}
	return d.add("<</Type/Font/Subtype/Type3/FontMatrix%s/FontBBox[0 %g %g %g]/FirstChar %d/LastChar %d/Widths[%s]"+
		"/Encoding<</Type/Encoding/Differences[%s]>>/CharProcs<<%s>>%s>>",
		matrix, -200*unit, 1000*unit, 1600*unit, low, high, widths.String(), names.String(), procs.String(), resources)
}

// outlined is a font of the kinds that have a program.
func (d *document) outlined(kind OldFont, letters []byte) int {
	sorted := slices.Sorted(slices.Values(letters))
	key, program := "FontFile3", d.stream("/Subtype/Type1C", string(compactFont(sorted, kind == DotSections)))
	if kind == OldMoves {
		data, lengths := type1Font(sorted)
		key, program = "FontFile", d.stream(fmt.Sprintf("/Length1 %d/Length2 %d/Length3 %d", lengths[0], lengths[1], lengths[2]), string(data))
	}
	descriptor := d.add("<</Type/FontDescriptor/FontName/ABCDEF+Bars/Flags 32/FontBBox[0 -200 500 800]/ItalicAngle 0/Ascent 800/Descent -200"+
		"/CapHeight 700/StemV 40/%s %d 0 R>>", key, program)
	low, high := int(sorted[0]), int(sorted[len(sorted)-1])
	widths := make([]string, high-low+1)
	var meanings strings.Builder
	for i := range widths {
		widths[i] = "0"
	}
	for _, c := range sorted {
		widths[int(c)-low] = "500"
		fmt.Fprintf(&meanings, "<%02x> <%04x>\n", c, c)
	}
	system := "<</Registry (Adobe) /Ordering (UCS) /Supplement 0>>"
	if kind == DefinedSystem {
		system = "<</Registry (Bars+0) def/Ordering (T1UV) def/Supplement 0 def>>"
	}
	table := d.stream("", fmt.Sprintf("/CIDInit /ProcSet findresource begin 12 dict begin begincmap /CIDSystemInfo %s def\n/CMapType 2 def\n"+
		"1 begincodespacerange <00> <ff> endcodespacerange\n%d beginbfchar\n%sendbfchar\nendcmap end end", system, len(sorted), meanings.String()))
	if kind != OneByteCodes {
		return d.add("<</Type/Font/Subtype/Type1/BaseFont/ABCDEF+Bars/Encoding/WinAnsiEncoding/FirstChar %d/LastChar %d/Widths[%s]/FontDescriptor %d 0 R/ToUnicode %d 0 R>>",
			low, high, strings.Join(widths, " "), descriptor, table)
	}
	codes := d.stream("/Type/CMap/CMapName/OneByteIdentityH/CIDSystemInfo<</Registry(Adobe)/Ordering(Identity)/Supplement 0>>",
		"/CIDInit /ProcSet findresource begin 12 dict begin begincmap /CMapType 1 def\n"+
			"1 begincodespacerange <00> <ff> endcodespacerange\n1 begincidrange <00> <ff> 0 endcidrange\nendcmap end end")
	// Glyph 1 is the first letter.
	var numbers [256 * 2]byte
	for i, c := range sorted {
		binary.BigEndian.PutUint16(numbers[2*int(c):], uint16(i+1))
	}
	inner := d.add("<</Type/Font/Subtype/CIDFontType0/BaseFont/ABCDEF+Bars/CIDSystemInfo<</Registry(Adobe)/Ordering(Identity)/Supplement 0>>"+
		"/DW 500/FontDescriptor %d 0 R>>", d.add("<</Type/FontDescriptor/FontName/ABCDEF+Bars/Flags 4/FontBBox[0 -200 500 800]/ItalicAngle 0/Ascent 800"+
		"/Descent -200/CapHeight 700/StemV 40/FontFile3 %d 0 R>>", d.stream("/Subtype/CIDFontType0C", string(numberedFont(sorted)))))
	return d.add("<</Type/Font/Subtype/Type0/BaseFont/ABCDEF+Bars/Encoding %d 0 R/DescendantFonts[%d 0 R]/ToUnicode %d 0 R>>", codes, inner, table)
}

// charNumber writes a number of a glyph's program.
func charNumber(n int) []byte { return []byte{28, byte(n >> 8), byte(n)} }

func charstring(c byte, dotted bool) (out []byte) {
	const (
		horizontal, vertical, move, end = 6, 7, 21, 14
	)
	x, y := 0, 0
	for i, bar := range bars(c) {
		if c == ' ' {
			break
		}
		if dotted && i == 1 {
			out = append(out, 12, 0)
		}
		out = append(append(append(out, charNumber(bar[0]-x)...), charNumber(-y)...), move)
		out = append(append(out, charNumber(bar[1])...), horizontal)
		out = append(append(out, charNumber(700)...), vertical)
		out = append(append(out, charNumber(-bar[1])...), horizontal)
		x, y = bar[0], 700
	}
	return append(out, end)
}

func fontIndex(entries ...[]byte) []byte {
	out := binary.BigEndian.AppendUint16(nil, uint16(len(entries)))
	if len(entries) == 0 {
		return out
	}
	out = append(out, 2)
	at := 1
	out = binary.BigEndian.AppendUint16(out, uint16(at))
	for _, entry := range entries {
		at += len(entry)
		out = binary.BigEndian.AppendUint16(out, uint16(at))
	}
	return append(out, bytes.Join(entries, nil)...)
}

func dictNumbers(operator []byte, numbers ...int) (out []byte) {
	for _, n := range numbers {
		out = binary.BigEndian.AppendUint32(append(out, 29), uint32(int32(n)))
	}
	return append(out, operator...)
}

// compactFont is a font in the Compact Font Format whose glyphs have the usual names. The width of all is 500.
func compactFont(letters []byte, dotted bool) []byte {
	programs, names := [][]byte{{14}}, []byte{0}
	for _, c := range letters {
		programs = append(programs, charstring(c, dotted))
		names = binary.BigEndian.AppendUint16(names, uint16(c-31)) // the first standard strings are those of ASCII
	}
	private := dictNumbers([]byte{20}, 500)
	list := fontIndex(programs...)
	build := func(namesAt, listAt, privateAt int) []byte {
		top := slices.Concat(dictNumbers([]byte{5}, 0, -200, 500, 800), dictNumbers([]byte{15}, namesAt), dictNumbers([]byte{17}, listAt),
			dictNumbers([]byte{18}, len(private), privateAt))
		return slices.Concat([]byte{1, 0, 4, 2}, fontIndex([]byte("ABCDEF+Bars")), fontIndex(top), fontIndex(), fontIndex())
	}
	start := len(build(0, 0, 0))
	return slices.Concat(build(start, start+len(names), start+len(names)+len(list)), names, list, private)
}

// numberedFont is one whose glyphs have the codes as their numbers.
func numberedFont(letters []byte) []byte {
	programs, numbers := [][]byte{{14}}, []byte{0}
	for _, c := range letters {
		programs = append(programs, charstring(c, false))
		numbers = binary.BigEndian.AppendUint16(numbers, uint16(c))
	}
	private := dictNumbers([]byte{20}, 500)
	list, choice := fontIndex(programs...), make([]byte, 1+len(programs))
	part := func(at int) []byte { return fontIndex(dictNumbers([]byte{18}, len(private), at)) }
	build := func(numbersAt, choiceAt, listAt, partAt int) []byte {
		top := slices.Concat(dictNumbers([]byte{12, 30}, 391, 392, 0), dictNumbers([]byte{5}, 0, -200, 500, 800), dictNumbers([]byte{12, 34}, 256),
			dictNumbers([]byte{15}, numbersAt), dictNumbers([]byte{12, 37}, choiceAt), dictNumbers([]byte{17}, listAt), dictNumbers([]byte{12, 36}, partAt))
		return slices.Concat([]byte{1, 0, 4, 2}, fontIndex([]byte("ABCDEF+Bars")), fontIndex(top), fontIndex([]byte("Adobe"), []byte("Identity")), fontIndex())
	}
	numbersAt := len(build(0, 0, 0, 0))
	choiceAt := numbersAt + len(numbers)
	listAt := choiceAt + len(choice)
	privateAt := listAt + len(list)
	return slices.Concat(build(numbersAt, choiceAt, listAt, privateAt+len(private)), numbers, choice, list, private, part(privateAt))
}

// type1Font is one of the first fonts, whose glyphs start with a move that no specification has.
func type1Font(letters []byte) (data []byte, lengths [3]int) {
	hidden := func(data []byte, key uint16) []byte {
		out := make([]byte, 4+len(data))
		for i, c := range append(make([]byte, 4), data...) {
			out[i] = c ^ byte(key>>8)
			key = (uint16(out[i])+key)*52845 + 22719
		}
		return out
	}
	number := func(n int) []byte { return []byte{255, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)} }
	var private bytes.Buffer
	fmt.Fprintf(&private, "dup /Private 8 dict dup begin\n/RD {string currentfile exch readstring pop} executeonly def\n/ND {noaccess def} executeonly def\n"+
		"/NP {noaccess put} executeonly def\n/BlueValues [] def\n/MinFeature {16 16} def\n/password 5839 def\n2 index /CharStrings %d dict dup begin\n", len(letters)+1)
	glyph := func(name string, program []byte) {
		data := hidden(program, 4330)
		fmt.Fprintf(&private, "/%s %d RD %s ND\n", name, len(data), data)
	}
	start := slices.Concat(number(0), number(500), []byte{13}, number(0), number(0), []byte{15})
	glyph(".notdef", append(slices.Clone(start), 14))
	var codes strings.Builder
	for _, c := range letters {
		program, x, y := slices.Clone(start), 0, 0
		for _, bar := range bars(c) {
			if c == ' ' {
				break
			}
			program = slices.Concat(program, number(bar[0]-x), number(-y), []byte{21}, number(bar[1]), []byte{6}, number(700), []byte{7}, number(-bar[1]), []byte{6, 9})
			x, y = bar[0], 700
		}
		name := map[byte]string{' ': "space", '.': "period", '1': "one", '2': "two"}[c]
		if name == "" {
			name = string(rune(c))
		}
		glyph(name, append(program, 14))
		fmt.Fprintf(&codes, "dup %d /%s put\n", c, name)
	}
	private.WriteString("end\nend\nreadonly put\nnoaccess put\ndup /FontName get exch definefont pop\nmark currentfile closefile\n")
	clear := "%!PS-AdobeFont-1.0: Bars\n11 dict begin\n/FontType 1 def\n/FontMatrix [0.001 0 0 0.001 0 0] readonly def\n/FontName /Bars def\n" +
		"/FontBBox {0 -200 500 800} readonly def\n/PaintType 0 def\n/Encoding 256 array\n0 1 255 {1 index exch /.notdef put} for\n" + codes.String() +
		"readonly def\ncurrentdict end\ncurrentfile eexec\n"
	secret := hidden(private.Bytes(), 55665)
	end := strings.Repeat(strings.Repeat("0", 64)+"\n", 8) + "cleartomark\n"
	return slices.Concat([]byte(clear), secret, []byte(end)), [3]int{len(clear), len(secret), len(end)}
}
