package redact

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/image/font/gofont/goregular"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// Pages with these things are done, not refused.
func TestUnusualPagesAreDone(t *testing.T) {
	shareEngine(t)
	hatch := "/Type/Pattern/PatternType 1/PaintType 1/TilingType 1/BBox[0 0 9 9]/XStep 9/YStep 9/Resources<<>>"
	gradient := "/Coords[0 0 600 0]/ColorSpace/DeviceGray/Extend[true true]/Function<</FunctionType 2/N 1/Domain[0 1]/C0[.6]/C1[1]>>"
	for name, test := range map[string]struct {
		sheet
		want string
	}{
		"hatching behind the text": {sheet{bothFonts + "/Pattern<</P 10 0 R>>", []string{"/Pattern cs /P scn 100 190 200 30 re f 0 g " + helloS},
			[]string{object(hatch, ".8 G 0 0 m 9 9 l S")}}, "Hellothere"},
		"a gradient behind the text": {sheet{bothFonts + "/Shading<</S <</ShadingType 2" + gradient + ">>>>/Pattern<</P <</PatternType 2/Shading<</ShadingType 2" + gradient + ">>>>>>",
			[]string{"/S sh /Pattern cs /P scn 50 190 300 5 re f 0 g " + helloS}, nil}, "Hellothere"},
		"a mesh elsewhere": {sheet{bothFonts + "/Shading<</S 10 0 R>>", []string{"q 300 300 50 50 re W n /S sh Q " + helloS},
			[]string{object("/ShadingType 4/ColorSpace/DeviceGray/BitsPerCoordinate 8/BitsPerComponent 8/BitsPerFlag 8/Decode[0 1 0 1 0 1]", "0000")}}, "Hellothere"},
		"names and strings with escapes": {sheet{"/Font<</F#202 " + courier + ">>", []string{"BT /F#202 10 Tf 100 200 Td (H\\145\\154l\\157 \\\nS\\155ith t\\(e\\r\\)e) Tj ET"}, nil}, "Hellot(e)e"},
		"hidden layers":                  {sheet{bothFonts + "/Properties<</O 10 0 R>>", []string{"/OC /O BDC " + helloS + " EMC"}, []string{"<</Type/OCG/Name(Layer)>>"}}, "Hellothere"},
		"lines of text in marks":         {plain("/Artifact <</Type/Pagination/Attached[/Top]/BBox[0 0 9 9]/Contents(x)>> BDC /P BMC " + helloS + " EMC EMC EMC /M MP /M <</MCID 3>> DP"), "Hellothere"},
		"more is closed than opened":     {plain("Q Q " + helloS + " Q"), "Hellothere"},
		"a name that leads nowhere":      {plain("/Nothing Do /Nothing gs " + helloS), "Hellothere"},
		"a state with a font":            {sheet{bothFonts + "/ExtGState<</G<</Font[10 0 R 10]/LW 3/D[[3] 0]>>>>", []string{"/G gs BT 100 100 Td (Other) Tj ET " + helloS}, []string{courier}}, "OtherHellothere"},
		"clipping letters elsewhere":     {plain("q BT 7 Tr /F1 90 Tf 50 300 Td (Big) Tj ET 0 300 300 90 re f Q " + helloS), "BigHellothere"},
		"packed with other filters":      {sheet{bothFonts, nil, nil}, "Hellothere"},
	} {
		t.Run(name, func(t *testing.T) {
			if test.contents == nil {
				o := openFile(t, plain("").file(), 1)
				packedStream := &Stream{Dict{"Filter": Array{Name("ASCIIHexDecode"), Name("LZWDecode")}}, []byte(hex.EncodeToString(lzwOf(helloS)) + ">")}
				result, err := Strip(t.Context(), Page{Contents: packedStream, Resources: fromFile(o.page["Resources"]), Object: o.object}, []Area{smith})
				require.NoError(t, err)
				assert.Equal(t, "Hello  there", strungTogether(result.Content))
				return
			}
			out, _ := check(t, test.file(), test.want, smith)
			assert.False(t, hides(t, out, "Smith"))
		})
	}
}

// lzwOf uses only literal codes, and starts anew before they get longer.
func lzwOf(text string) []byte {
	var out []byte
	bits, held := 0, 0
	put := func(code int) {
		held, bits = held<<9|code, bits+9
		for bits >= 8 {
			out = append(out, byte(held>>(bits-8)))
			bits -= 8
		}
	}
	for i := range len(text) {
		if i%200 == 0 {
			put(256)
		}
		put(int(text[i]))
	}
	put(257)
	put(0)
	return out
}

func TestColorsOfImages(t *testing.T) {
	r := &run{ctx: t.Context(), work: maxWork}
	for _, test := range []struct {
		space string
		depth int
		black []uint32
	}{
		{"/G", 8, []uint32{0}},
		{"[/CalRGB <<>>]", 8, []uint32{0, 0, 0}},
		{"[/Lab <<>>]", 8, []uint32{0, 127, 127}},
		{"[/ICCBased <</N 4>>]", 8, []uint32{0, 0, 0, 255}},
		{"[/DeviceN [/A /B] /DeviceCMYK 0]", 4, []uint32{15, 15}},
		{"[/Indexed /DeviceCMYK 2 <000000FF 00000000 FFFFFFFF>]", 2, []uint32{0}},
		{"[/Indexed /DeviceGray 1 <FF1000>]", 8, []uint32{1}},
	} {
		value, _, err := (&lexer{src: []byte(test.space)}).next(0)
		require.NoError(t, err)
		assert.Equal(t, test.black, r.colorSpace(value, test.depth), test.space)
	}
}

func TestDataOfNeighborsIsPutTogether(t *testing.T) {
	r := &run{ctx: t.Context(), work: maxWork}
	for _, test := range []struct{ parms, data, want string }{
		{"<</Predictor 2/Colors 3/Columns 3>>", "\x01\x02\x03\x01\x01\x01\x02\x02\xfe", "\x01\x02\x03\x02\x03\x04\x04\x05\x02"},
		{"<</Predictor 15/Columns 3>>", "\x01\x05\x01\x01\x02\x01\x01\x01\x03\x02\x02\x02\x04\x01\x01\x01\x00\x09\x08\x07",
			"\x05\x06\x07\x06\x07\x08\x05\x08\x0a\x06\x09\x0b\x09\x08\x07"},
	} {
		value, _, err := (&lexer{src: []byte(test.parms)}).next(0)
		require.NoError(t, err)
		assert.Equal(t, test.want, string(r.unpredicted(value.(Dict), []byte(test.data))))
	}
}

// The boxes of the letters come from fontTools.
func TestOutlinesAreMeasured(t *testing.T) {
	r := &run{ctx: t.Context(), work: maxWork}
	p := r.parsed(goregular.TTF)
	require.NotNil(t, p)
	p.boxes = map[int]found{}
	for name, want := range map[string]rect{
		"W":      {0.0122, 0.0000, 0.9316, 0.7227},
		"eacute": {0.0420, -0.0122, 0.4976, 0.7832},
		"j":      {-0.0410, -0.2046, 0.1890, 0.7324},
		"space":  {},
	} {
		code := bytes.IndexByte([]byte{0x57, 0xe9, 0x6a, 0x20}, map[string]byte{"W": 0x57, "eacute": 0xe9, "j": 0x6a, "space": 0x20}[name])
		kind, boxes := p.drawn(r, p.candidates(r, int([]byte{0x57, 0xe9, 0x6a, 0x20}[code]), name, false, true))
		if name == "space" {
			assert.Equal(t, inkNone, kind)
			continue
		}
		assert.Equal(t, inkKnown, kind)
		same := false
		for _, box := range boxes {
			same = same || max(math.Abs(box.x0-want.x0), math.Abs(box.y0-want.y0), math.Abs(box.x1-want.x1), math.Abs(box.y1-want.y1)) < 0.001
		}
		assert.True(t, same, "%s %v", name, boxes)
	}

	// A square of 100, and a glyph made of it: once moved, once moved and twice as large.
	square := "\x00\x01\x00\x00\x00\x00\x00\x64\x00\x64" + "\x00\x03\x00\x00" + "\x01\x01\x01\x01" +
		"\x00\x00\x00\x64\x00\x00\xff\x9c" + "\x00\x00\x00\x00\x00\x64\x00\x00"
	both := "\xff\xff\x00\x00\x00\x00\x00\x00\x00\x00" + "\x00\x22\x00\x00\x9c\x00" + "\x00\x0b\x00\x00\x01\x2c\x00\x0a\x7f\xff"
	font := &trueType{outlines: []byte(square + both), places: []byte{0, 0, 0, byte(len(square) / 2), 0, byte((len(square) + len(both)) / 2)}, count: 2, unit: 100}
	box, err := font.box(r, 1)
	require.NoError(t, err)
	assert.InDeltaSlice(t, []float64{-1, 0, 5, 2.1}, []float64{box.x0, box.y0, box.x1, box.y1}, 0.001)
	font.outlines = font.outlines[:len(square)+20]
	kind, _ := (&program{outline: font.box, boxes: map[int]found{}}).drawn(r, []int{0, 1})
	assert.Equal(t, inkUnknown, kind, "a damaged glyph could be anywhere")
}

// Fonts from old programs come in sections or in hexadecimal.
func TestOlderFormsOfAFont(t *testing.T) {
	o := openFile(t, fixture(t, "latex"), 1)
	r := &run{ctx: t.Context(), object: o.object, work: maxWork}
	var data []byte
	for number := range len(o.Table) {
		value, _ := o.object(Ref{number, 0})
		if stream, ok := value.(*Stream); ok && stream.Dict["Length1"] != nil {
			data, _ = r.decode(stream.Dict, stream.Data, maxOther)
			break
		}
	}
	clear, secret, ok := bytes.Cut(data, []byte("eexec\n"))
	require.True(t, ok)
	clear = append(bytes.Clone(clear), "eexec\n"...)
	section := func(kind byte, part []byte) string {
		return string(binary.LittleEndian.AppendUint32([]byte{0x80, kind}, uint32(len(part)))) + string(part)
	}
	measure := func(data string) map[string]rect {
		p := r.parsed([]byte(data))
		require.NotNil(t, p)
		boxes := map[string]rect{}
		for name, index := range p.byName {
			box, err := p.box(r, index)
			require.NoError(t, err)
			boxes[name] = box
		}
		return boxes
	}
	want := measure(string(data))
	require.NotEmpty(t, want)
	assert.Equal(t, want, measure(section(1, clear)+section(2, secret)+"\x80\x03"))
	assert.Equal(t, want, measure(string(clear)+hex.EncodeToString(secret)+"\n"+strings.Repeat("0", 64)))
}

// The checksum is wrong in some files, and there it doesn't matter. Data that ends too early does.
func TestDamagedDataIsNotGuessed(t *testing.T) {
	good := pdftest.Deflate([]byte(helloS))
	page := func(data []byte) error {
		_, err := Strip(t.Context(), Page{Contents: &Stream{Dict{"Filter": Name("FlateDecode")}, data}, Resources: Dict{"Font": Dict{"F2": Dict{"Subtype": Name("Type1"), "BaseFont": Name("Courier")}}}}, []Area{smith})
		return err
	}
	require.NoError(t, page(good[:len(good)-4]))
	assert.ErrorIs(t, page(good[:len(good)-12]), ErrUnsure)
	var bomb bytes.Buffer
	z := zlib.NewWriter(&bomb)
	_, _ = z.Write(bytes.Repeat([]byte("q "), maxContent/2+1))
	_ = z.Close()
	assert.ErrorContains(t, page(bomb.Bytes()), "too much")
}
