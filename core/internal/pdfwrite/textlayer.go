package pdfwrite

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"unicode/utf16"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/Conava/dux-pdf/core/internal/engine"
)

const (
	layerFont = "F0"
	fontName  = "GlyphLess"
	// The box of a character reaches from below its line to above it. Where the line is in it differs between fonts.
	belowLine = 0.2

	mostCodes = 1<<16 - 1
	unlike    = 25 // a text goes on while the characters differ by less than this part of their height
	sameWidth = 4  // thousandths of the size by which a character may be off, since places are rounded
)

// textLayer is the text of a page as invisible characters of a font with a single shape. A code stands for a character
// with one width, so each keeps its place.
type textLayer struct {
	content   []byte
	toUnicode []byte
	widths    types.Array
	codes     int
}

type codes struct {
	runes  []rune // by code, starting with code 1
	widths []int
	known  map[rune][]int
}

func (c *codes) of(r rune, width int) (code int, ok bool) {
	nearest, off := 0, math.MaxInt
	for _, code := range c.known[r] {
		if d := max(c.widths[code-1]-width, width-c.widths[code-1]); d < off {
			nearest, off = code, d
		}
	}
	if off <= sameWidth || len(c.runes) == mostCodes {
		return nearest, nearest > 0
	}
	c.runes, c.widths = append(c.runes, r), append(c.widths, width)
	c.known[r] = append(c.known[r], len(c.runes))
	return len(c.runes), true
}

func newTextLayer(glyphs []engine.Glyph) textLayer {
	used := codes{known: map[rune][]int{}}
	var b bytes.Buffer
	b.WriteString("BT\n3 Tr\n")
	var first engine.Glyph // of the text being written
	var at float64         // how far that goes, in points
	open := false
	size := ""
	for _, g := range glyphs {
		width := int(math.Round(min(g.Width/g.Height*1000, 1e6)))
		code, ok := used.of(g.Rune, width)
		if !ok {
			continue
		}
		sin, cos := math.Sincos(first.Angle)
		along := (g.X-first.X)*cos + (g.Y-first.Y)*sin
		across := (g.Y-first.Y)*cos - (g.X-first.X)*sin
		if !open || g.Apart || math.Abs(g.Angle-first.Angle) > 0.001 || math.Abs(g.Height-first.Height) > first.Height/unlike ||
			math.Abs(across) > first.Height/unlike || along < at-first.Height || along > at+2*first.Height {
			if open {
				b.WriteString(">] TJ\n")
			}
			if now := rounded(g.Height, 3); now != size {
				size = now
				fmt.Fprintf(&b, "/%s %s Tf\n", layerFont, size)
			}
			sin, cos = math.Sincos(g.Angle)
			fmt.Fprintf(&b, "%s %s %s %s %s %s Tm\n[<", rounded(cos, 6), rounded(sin, 6), rounded(-sin, 6), rounded(cos, 6),
				rounded(g.X-sin*belowLine*g.Height, 3), rounded(g.Y+cos*belowLine*g.Height, 3))
			first, at, along, open = g, 0, 0, true
		}
		if gap := math.Round((along - at) / first.Height * 1000); math.Abs(gap) > sameWidth {
			fmt.Fprintf(&b, "> %s <", rounded(-gap, 0))
			at += gap / 1000 * first.Height
		}
		fmt.Fprintf(&b, "%04X", code)
		at += float64(used.widths[code-1]) / 1000 * first.Height
	}
	if open {
		b.WriteString(">] TJ\n")
	}
	b.WriteString("ET\n")
	layer := textLayer{content: b.Bytes(), toUnicode: used.toUnicode(), codes: len(used.runes)}
	widths := make(types.Array, len(used.widths))
	for i, width := range used.widths {
		widths[i] = types.Integer(width)
	}
	layer.widths = types.Array{types.Integer(1), widths}
	return layer
}

func rounded(n float64, digits int) string {
	factor := math.Pow10(digits)
	return strconv.FormatFloat(math.Round(n*factor)/factor+0, 'f', -1, 64)
}

func (c *codes) toUnicode() []byte {
	var b bytes.Buffer
	b.WriteString(`/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
/CIDSystemInfo <</Registry (Adobe) /Ordering (UCS) /Supplement 0>> def
/CMapName /Adobe-Identity-UCS def
/CMapType 2 def
1 begincodespacerange
<0000> <FFFF>
endcodespacerange
`)
	const most = 100 // lines a block may have
	code := 0
	for block := range slices.Chunk(c.runes, most) {
		fmt.Fprintf(&b, "%d beginbfchar\n", len(block))
		for _, r := range block {
			code++
			fmt.Fprintf(&b, "<%04X> <", code)
			for _, unit := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(&b, "%04X", unit)
			}
			b.WriteString(">\n")
		}
		b.WriteString("endbfchar\n")
	}
	b.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	return b.Bytes()
}

// font writes the font of the layer. program is the file with its only glyph, which every page can use.
func (w *writer) layerFont(layer textLayer, program types.IndirectRef) (types.IndirectRef, error) {
	none := types.IndirectRef{}
	toUnicode, err := w.stream(layer.toUnicode, types.Dict{})
	if err != nil {
		return none, err
	}
	toGlyph, err := w.stream(layer.toGlyph(), types.Dict{})
	if err != nil {
		return none, err
	}
	descriptor, err := w.add(types.Dict{
		"Type": types.Name("FontDescriptor"), "FontName": types.Name(fontName), "Flags": types.Integer(4),
		"FontBBox": types.Array{types.Integer(0), types.Integer(-1000 * belowLine), types.Integer(1000), types.Integer(1000 * (1 - belowLine))},
		"Ascent":   types.Integer(1000 * (1 - belowLine)), "Descent": types.Integer(-1000 * belowLine),
		"CapHeight": types.Integer(700), "ItalicAngle": types.Integer(0), "StemV": types.Integer(80), "FontFile2": program,
	})
	if err != nil {
		return none, err
	}
	descendant, err := w.add(types.Dict{
		"Type": types.Name("Font"), "Subtype": types.Name("CIDFontType2"), "BaseFont": types.Name(fontName),
		"CIDSystemInfo": types.Dict{
			"Registry": types.StringLiteral("Adobe"), "Ordering": types.StringLiteral("Identity"), "Supplement": types.Integer(0),
		},
		"FontDescriptor": descriptor, "DW": types.Integer(1000), "W": layer.widths, "CIDToGIDMap": toGlyph,
	})
	if err != nil {
		return none, err
	}
	return w.add(types.Dict{
		"Type": types.Name("Font"), "Subtype": types.Name("Type0"), "BaseFont": types.Name(fontName),
		"Encoding": types.Name("Identity-H"), "DescendantFonts": types.Array{descendant}, "ToUnicode": toUnicode,
	})
}

// toGlyph leads every code to glyph 0.
func (l textLayer) toGlyph() []byte { return make([]byte, 2*(l.codes+1)) }

// glyphless returns a TrueType font whose only glyph is a thin bar at the start of a character. PDFium skips a text
// whose shapes have no size, and tells by their height which characters share a line.
func glyphless() []byte {
	const em, bar, bottom, top = 1000, 20, -1000 * belowLine, 1000 * (1 - belowLine)
	words := func(values ...int) []byte {
		var b []byte
		for _, v := range values {
			b = binary.BigEndian.AppendUint16(b, uint16(v))
		}
		return b
	}
	// One outline with its box, its last point, no program, four points on the line, and the steps between them.
	glyph := append(words(1, 0, bottom, bar, top, 3, 0), 1, 1, 1, 1)
	glyph = append(glyph, words(0, 0, bar, 0, bottom, em, 0, -em)...)
	tables := map[string][]byte{
		"glyf": glyph,
		// Version, revision, sum of the file (set below), magic number, flags, units, two dates, box, style, smallest size,
		// direction, and the formats of loca and glyf.
		"head": words(1, 0, 1, 0, 0, 0, 0x5f0f, 0x3cf5, 0, em, 0, 0, 0, 0, 0, 0, 0, 0, 0, bottom, bar, top, 0, 8, 2, 0, 0),
		// Version, ascent, descent, gap, widest, and last the number of widths.
		"hhea": words(1, 0, top, bottom, 0, em, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 1),
		"hmtx": words(em, 0),
		"loca": words(0, len(glyph)/2),
		// Version, one glyph, its points and outlines, and what programs in the font would need.
		"maxp": words(1, 0, 1, 4, 1, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0),
		"post": append(words(3, 0), make([]byte, 28)...),
	}
	sum := func(data []byte) (total uint32) {
		for ; len(data) > 0; data = data[min(4, len(data)):] {
			var word [4]byte
			copy(word[:], data)
			total += binary.BigEndian.Uint32(word[:])
		}
		return total
	}
	names := slices.Sorted(maps.Keys(tables))
	const entry, largest, power = 16, 4, 2 // largest power of two up to the number of tables
	font := words(1, 0, len(names), largest*entry, power, (len(names)-largest)*entry)
	at := len(font) + entry*len(names)
	var body []byte
	head := 0
	for _, name := range names {
		if name == "head" {
			head = at + len(body)
		}
		font = append(font, name...)
		font = binary.BigEndian.AppendUint32(font, sum(tables[name]))
		font = binary.BigEndian.AppendUint32(font, uint32(at+len(body)))
		font = binary.BigEndian.AppendUint32(font, uint32(len(tables[name])))
		body = append(body, tables[name]...)
		for len(body)%4 > 0 {
			body = append(body, 0)
		}
	}
	font = append(font, body...)
	binary.BigEndian.PutUint32(font[head+8:], 0xb1b0afba-sum(font))
	return font
}
