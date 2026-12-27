package redact

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// parsedObject reads "<<dictionary>> data". A name like /R7 in it stands for a reference.
func parsedObject(data []byte) any {
	l := &lexer{src: data}
	value, _, err := l.next(0)
	if err != nil {
		return nil
	}
	d, ok := value.(Dict)
	if !ok {
		return value
	}
	var withRefs func(value any) any
	withRefs = func(value any) any {
		switch v := value.(type) {
		case Name:
			if len(v) == 2 && v[0] == 'R' && v[1] >= '0' && v[1] <= '9' {
				return Ref{int(v[1] - '0'), 0}
			}
		case Array:
			for i := range v {
				v[i] = withRefs(v[i])
			}
		case Dict:
			for key := range v {
				v[key] = withRefs(v[key])
			}
		}
		return value
	}
	withRefs(d)
	if l.at == len(data) {
		return d
	}
	return &Stream{d, data[l.at+1:]}
}

// Each part between two lines of "@@" is an object. The first one is the content, the second one the resources.
func fuzzed(t *testing.T, file []byte) {
	parts := bytes.SplitN(file, []byte("\n@@\n"), 10)
	if len(parts) < 2 {
		return
	}
	object := func(ref Ref) (any, error) {
		if ref.Number >= len(parts) {
			return nil, nil
		}
		return parsedObject(parts[ref.Number]), nil
	}
	areas := []Area{smith, {300, 100, 340, 130, 290, 113, 330, 143}}
	page := Page{Contents: &Stream{Dict{}, parts[0]}, Resources: parsedObject(parts[1]), Object: object}
	result, err := Strip(t.Context(), page, areas)
	if err != nil {
		require.ErrorIs(t, err, ErrUnsure)
		require.NotContains(t, err.Error(), unexpected)
		return
	}
	for _, stream := range result.New {
		if stream.Dict["Subtype"] == Name("Image") {
			return // its pixels can only be changed again
		}
	}
	// What is left has nothing in the areas any more.
	page.Contents, page.Resources = &Stream{Dict{}, result.Content}, result.Resources
	again, err := Strip(t.Context(), page, areas)
	require.NoError(t, err)
	require.False(t, again.Removed, "%s", result.Content)
}

func FuzzStrip(f *testing.F) {
	const resources = "\n@@\n<</Font<</F1 /R2/F2 /R3/F3 /R4>>/XObject<</X /R5/Y /R6>>/ExtGState<</G /R7>>/Pattern<</P /R5>>/Properties<</Q /R8>>>>" +
		"\n@@\n<</Subtype/Type1/BaseFont/Helvetica/Encoding<</BaseEncoding/WinAnsiEncoding/Differences[65/B/uni0041]>>>>" +
		"\n@@\n<</Subtype/TrueType/BaseFont/X/FirstChar 32/Widths[600 600 0 -600 600 6000]/FontDescriptor<</MissingWidth 600>>>>" +
		"\n@@\n<</Subtype/Type3/FontMatrix[.01 0 0 .01 0 0]/FirstChar 65/Widths[60 60]/Encoding<</Differences[65/a/b]>>/CharProcs<</a /R9/b /R9>>/Resources<<>>>>" +
		"\n@@\n<</Subtype/Form/Matrix[1 0 0 1 0 0]>> " + helloS +
		"\n@@\n<</Subtype/Image/Width 3/Height 2/ColorSpace/DeviceGray/BitsPerComponent 8>> abcdef" +
		"\n@@\n<</Font[/R2 10]/D[[3 2] 1]/LW 3/SMask<</G /R5>>>>" +
		"\n@@\n<</MCID 1/ActualText(Smith)>>" +
		"\n@@\n<<>> 60 0 0 0 60 60 d1 0 0 50 50 re f"
	for _, content := range []string{
		helloS, "BT /F1 10 Tf 9 TL 100 200 Td [(Hello) -200.5 (Smith) 3] TJ (x) ' 1 2 (y) \" T* 3 Ts 50 Tz (z) Tj ET",
		"BT /F3 10 Tf .7 .7 -.7 .7 100 170 Tm (ABAB) Tj 0 -1.2 TD (AAAA) Tj ET", "/X Do q 1 0 0 1 9 9 cm /X Do Q",
		"60 0 0 60 120 180 cm /Y Do", "/G gs BT 100 200 Td (Smith) Tj ET", "/Span /Q BDC " + helloS + " EMC /A <</MCID 1>> BDC EMC",
		"[3 1] 0 d 5 w 100 100 m 150 205 l 200 100 300 300 320 120 c 310 110 v 1 2 330 115 y h B*", "290 90 30 30 re 310 110 90 90 re W* n 0 0 600 400 re f",
		"q 50 0 0 50 130 190 cm BI /W 2 /H 2 /BPC 8 /CS /G ID abcd EI Q", "/Pattern cs /P scn 300 100 50 50 re f",
	} {
		f.Add([]byte(content + resources))
	}
	f.Fuzz(fuzzed)
}

func FuzzFonts(f *testing.F) {
	for _, name := range []string{"latex", "typst", "office", "ghostscript"} {
		o := openFile(f, fixture(f, name), 1)
		for number := range o.Table {
			value, err := o.object(Ref{number, 0})
			require.NoError(f, err)
			stream, ok := value.(*Stream)
			if !ok {
				continue
			}
			r := &run{ctx: f.Context(), object: o.object, work: maxWork}
			data, image := r.decode(stream.Dict, stream.Data, maxOther)
			if image == nil && len(data) > 4 && (data[0] <= 1 || strings.HasPrefix(string(data), "%!") || strings.HasPrefix(string(data), "true")) {
				f.Add(data)
			}
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		defer func() {
			if problem := recover(); problem != nil {
				_, expected := problem.(failure)
				require.True(t, expected, "%v", problem)
			}
		}()
		r := &run{ctx: t.Context(), work: maxWork / 10}
		p := r.parsed(data)
		if p == nil {
			return
		}
		p.boxes = map[int]found{}
		for code := range 256 {
			p.drawn(r, p.candidates(r, code, standard().win[code], code%2 == 0, true))
		}
	})
}
