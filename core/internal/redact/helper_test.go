package redact

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/enginetest"
)

var compiled string

func TestMain(m *testing.M) {
	own, err := os.MkdirTemp("", "redact")
	if err != nil {
		panic(err)
	}
	compiled = pdftest.CompileCache(own)
	code := m.Run()
	os.RemoveAll(own)
	os.Exit(code)
}

const sheetWidth, sheetHeight = 600, 400

// sheet is a file with one page. The objects have the numbers from 10 on.
type sheet struct {
	resources string
	contents  []string
	objects   []string
}

const (
	helvetica = "<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>"
	courier   = "<</Type/Font/Subtype/Type1/BaseFont/Courier/Encoding/WinAnsiEncoding>>"
	bothFonts = "/Font<</F1 " + helvetica + "/F2 " + courier + ">>"
)

func plain(content string) sheet { return sheet{resources: bothFonts, contents: []string{content}} }

func object(dict, data string) string {
	return fmt.Sprintf("<<%s/Length %d>>\nstream\n%s\nendstream", dict, len(data), data)
}

func (s sheet) file() []byte {
	objects := map[int]string{1: "<</Type/Catalog/Pages 2 0 R>>", 2: "<</Type/Pages/Kids[3 0 R]/Count 1>>"}
	refs := ""
	for i, content := range s.contents {
		number := 10 + len(s.objects) + i
		objects[number] = object("", content)
		refs += fmt.Sprintf("%d 0 R ", number)
	}
	for i, content := range s.objects {
		objects[10+i] = content
	}
	objects[3] = fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 %d %d]/Resources<<%s>>/Contents[%s]>>", sheetWidth, sheetHeight, s.resources, refs)
	var out, table bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	count := 10 + len(s.objects) + len(s.contents)
	for number := 1; number < count; number++ {
		content, ok := objects[number]
		if !ok {
			content = "null"
		}
		fmt.Fprintf(&table, "%010d 00000 n \n", out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", number, content)
	}
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n%strailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", count, table.Bytes(), count, start)
	return out.Bytes()
}

// opened is a file in the hands of pdfcpu, with what it takes to give a page to Strip and to write the result back.
type opened struct {
	*model.Context
	page types.Dict
}

func openFile(t testing.TB, file []byte, page int) *opened {
	t.Helper()
	parsed, err := api.ReadContext(t.Context(), bytes.NewReader(file), model.NewStatelessConfiguration())
	require.NoError(t, err)
	require.NoError(t, parsed.EnsurePageCount())
	d, _, inherited, err := parsed.PageDict(t.Context(), page, false)
	require.NoError(t, err)
	if d["Resources"] == nil {
		d["Resources"] = inherited.Resources
	}
	return &opened{parsed, d}
}

func (o *opened) object(ref Ref) (any, error) {
	found, err := o.Dereference(*types.NewIndirectRef(ref.Number, ref.Generation))
	return fromFile(found), err
}

func fromFile(value types.Object) any {
	switch v := value.(type) {
	case types.Boolean:
		return bool(v)
	case types.Integer:
		return float64(v)
	case types.Float:
		return float64(v)
	case types.Name:
		return Name(v)
	case types.StringLiteral:
		text, err := types.Unescape(string(v))
		if err != nil {
			panic(err)
		}
		return String(text)
	case types.HexLiteral:
		text, err := v.Bytes()
		if err != nil {
			panic(err)
		}
		return String(text)
	case types.IndirectRef:
		return Ref{v.ObjectNumber.Value(), v.GenerationNumber.Value()}
	case types.Array:
		list := make(Array, len(v))
		for i := range v {
			list[i] = fromFile(v[i])
		}
		return list
	case types.Dict:
		d := Dict{}
		for key := range v {
			d[Name(key)] = fromFile(v[key])
		}
		return d
	case types.StreamDict:
		return &Stream{fromFile(v.Dict).(Dict), v.Raw}
	}
	return nil
}

func (o *opened) toFile(t testing.TB, value any, written map[*Stream]types.Object) types.Object {
	t.Helper()
	switch v := value.(type) {
	case bool:
		return types.Boolean(v)
	case float64:
		if v == math.Trunc(v) {
			return types.Integer(int(v))
		}
		return types.Float(v)
	case Name:
		return types.Name(v)
	case String:
		return types.NewHexLiteral(v)
	case Ref:
		return *types.NewIndirectRef(v.Number, v.Generation)
	case Array:
		list := types.Array{}
		for _, entry := range v {
			list = append(list, o.toFile(t, entry, written))
		}
		return list
	case Dict:
		d := types.NewDict()
		for key, entry := range v {
			d[string(key)] = o.toFile(t, entry, written)
		}
		return d
	case *Stream:
		ref, ok := written[v]
		require.True(t, ok, "a new stream that isn't in the list before it is used")
		return ref
	}
	require.Nil(t, value)
	return nil
}

func (o *opened) add(t testing.TB, d types.Dict, data []byte) types.Object {
	length := int64(len(data))
	d["Length"] = types.Integer(length)
	ref, err := o.IndRefForNewObject(types.StreamDict{Dict: d, Raw: data, StreamLength: &length})
	require.NoError(t, err)
	return *ref
}

func (o *opened) strip(t testing.TB, areas ...Area) (Result, error) {
	return Strip(t.Context(), Page{Contents: fromFile(o.page["Contents"]), Resources: fromFile(o.page["Resources"]), Object: o.object}, areas)
}

func (o *opened) with(t testing.TB, result Result) []byte {
	t.Helper()
	written := map[*Stream]types.Object{}
	for _, stream := range result.New {
		written[stream] = o.add(t, o.toFile(t, stream.Dict, written).(types.Dict), stream.Data)
	}
	o.page["Resources"] = o.toFile(t, result.Resources, written)
	o.page["Contents"] = o.add(t, types.NewDict(), result.Content)
	var out bytes.Buffer
	require.NoError(t, api.WriteContext(t.Context(), o.Context, &out))
	return out.Bytes()
}

// redacted does what an app would do.
func redacted(t testing.TB, file []byte, areas ...Area) ([]byte, Result) {
	t.Helper()
	o := openFile(t, file, 1)
	result, err := o.strip(t, areas...)
	require.NoError(t, err)
	return o.with(t, result), result
}

func refused(t testing.TB, s sheet, areas ...Area) string {
	t.Helper()
	result, err := openFile(t, s.file(), 1).strip(t, areas...)
	require.ErrorIs(t, err, ErrUnsure)
	require.Equal(t, Result{}, result)
	require.NotContains(t, err.Error(), unexpected)
	return strings.TrimPrefix(err.Error(), ErrUnsure.Error()+": ")
}

var (
	shared engine.Engine
	// Opening a file takes far longer than anything else here, and each is looked at several times.
	sources = map[string]*engine.Source{}
)

// shareEngine keeps the files of all parts of a test in one engine, which is much faster than one for each.
func shareEngine(t *testing.T) {
	shared = enginetest.Start(t, compiled)
	t.Cleanup(func() {
		for _, src := range sources {
			shared.Forget(src)
		}
		shared = nil
		clear(sources)
	})
}

func within(t testing.TB, file []byte, do func(engine.Doc) error) {
	t.Helper()
	require.NotNil(t, shared, "shareEngine comes first")
	src, ok := sources[string(file)]
	if !ok {
		var err error
		src, err = engine.NewSource(bytes.NewReader(file), int64(len(file)), "")
		require.NoError(t, err)
		sources[string(file)] = src
	}
	require.NoError(t, shared.With(t.Context(), src, engine.Interactive, do))
}

type letter struct {
	r   rune
	box [4]float64
}

// letters is the text of the first page as PDFium reads it, without spaces, which it adds where there is a gap.
func letters(t testing.TB, file []byte) (found []letter) {
	t.Helper()
	within(t, file, func(d engine.Doc) error {
		text, err := d.Text(0)
		if err != nil {
			return err
		}
		for i, r := range text.Runes {
			if r > ' ' {
				found = append(found, letter{r, text.Boxes[i]})
			}
		}
		return nil
	})
	return found
}

func read(t testing.TB, file []byte) string {
	t.Helper()
	var out strings.Builder
	for _, l := range letters(t, file) {
		out.WriteRune(l.r)
	}
	return out.String()
}

// around is what somebody marks who selects these words, given without spaces.
func around(t testing.TB, file []byte, words ...string) (areas []Area) {
	t.Helper()
	all := letters(t, file)
	text := []rune(read(t, file))
	for _, word := range words {
		found := false
		for i := 0; i+len([]rune(word)) <= len(text); i++ {
			if string(text[i:i+len([]rune(word))]) != word {
				continue
			}
			found = true
			box := all[i].box
			for _, l := range all[i:][:len([]rune(word))] {
				box = [4]float64{min(box[0], l.box[0]), min(box[1], l.box[1]), max(box[2], l.box[2]), max(box[3], l.box[3])}
			}
			areas = append(areas, Box(box[0], box[1], box[2], box[3]))
		}
		require.True(t, found, word)
	}
	return areas
}

// check redacts a page and looks at the result: the text that is left, that each letter of it is where it was, and that
// nothing but the marked places looks different.
func check(t testing.TB, file []byte, want string, areas ...Area) ([]byte, Result) {
	t.Helper()
	return checkUpTo(t, 24, file, want, areas...)
}

func checkUpTo(t testing.TB, difference int, file []byte, want string, areas ...Area) ([]byte, Result) {
	t.Helper()
	out, result := redacted(t, file, areas...)
	before, after := letters(t, file), letters(t, out)
	text := ""
	next := 0
	for _, l := range after {
		text += string(l.r)
		for next < len(before) && (before[next].r != l.r || !same(before[next].box, l.box)) {
			next++
		}
		require.Less(t, next, len(before), "%q at %v is new or somewhere else", l.r, l.box)
		next++
	}
	require.Equal(t, want, text)
	except := result.Changed
	for _, area := range areas {
		except = append(except, area.bounds())
	}
	require.LessOrEqual(t, largestDifference(drawn(t, file, 2), drawn(t, out, 2), 2, 1, except...), difference, "outside of the areas")
	return out, result
}

func (a Area) bounds() [4]float64 {
	return [4]float64{min(a[0], a[2], a[4], a[6]), min(a[1], a[3], a[5], a[7]), max(a[0], a[2], a[4], a[6]), max(a[1], a[3], a[5], a[7])}
}

func same(a, b [4]float64) bool {
	for i := range a {
		if math.Abs(a[i]-b[i]) > 0.1 {
			return false
		}
	}
	return true
}

func colors(pixels []byte, scale int, box [4]float64) map[[3]byte]bool {
	found := map[[3]byte]bool{}
	for y := int((sheetHeight - box[3]) * float64(scale)); y < int((sheetHeight-box[1])*float64(scale)); y++ {
		for x := int(box[0] * float64(scale)); x < int(box[2]*float64(scale)); x++ {
			found[[3]byte(pixels[4*(y*sheetWidth*scale+x):])] = true
		}
	}
	return found
}

// darkest looks at the picture of a page in a box, and returns how dark it gets, from 0 to 255.
func darkest(pixels []byte, scale int, box [4]float64) (dark int) {
	for y := int((sheetHeight - box[3]) * float64(scale)); y < int((sheetHeight-box[1])*float64(scale)); y++ {
		for x := int(box[0] * float64(scale)); x < int(box[2]*float64(scale)); x++ {
			for _, value := range pixels[4*(y*sheetWidth*scale+x):][:3] {
				dark = max(dark, 255-int(value))
			}
		}
	}
	return dark
}

// drawn returns the page with this many pixels per point, as rows of BGRx.
func drawn(t testing.TB, file []byte, scale int) []byte {
	t.Helper()
	pixels := make([]byte, 4*sheetWidth*scale*sheetHeight*scale)
	within(t, file, func(d engine.Doc) error {
		w, h := sheetWidth*scale, sheetHeight*scale
		return d.Render(engine.RenderRequest{W: w, H: h, Width: w, Height: h}, pixels)
	})
	return pixels
}

// largestDifference compares two pictures outside of these boxes, which are grown by margin points.
func largestDifference(a, b []byte, scale int, margin float64, except ...[4]float64) (most int) {
	width := sheetWidth * scale
	for i := 0; i < len(a); i++ {
		// Most of it is the same, and this is much faster under the race detector.
		if i%1024 == 0 && i+1024 <= len(a) && bytes.Equal(a[i:i+1024], b[i:i+1024]) {
			i += 1023
			continue
		}
		away := int(a[i]) - int(b[i])
		if away = max(away, -away); away <= most || i%4 == 3 {
			continue
		}
		x, y := (float64(i/4%width)+0.5)/float64(scale), sheetHeight-(float64(i/4/width)+0.5)/float64(scale)
		inside := false
		for _, box := range except {
			inside = inside || x > box[0]-margin && x < box[2]+margin && y > box[1]-margin && y < box[3]+margin
		}
		if !inside {
			most = away
		}
	}
	return most
}

// hides tells whether a word is still somewhere in a file, in any of the ways that text is written.
func hides(t testing.TB, file []byte, word string) bool {
	t.Helper()
	all := everything(t, file)
	wide := ""
	for _, r := range word {
		wide += "\x00" + string(r)
	}
	return strings.Contains(all, word) || strings.Contains(all, wide)
}

// everything returns all objects and unpacked streams of a file as text, and the strings of each stream without what is
// between them.
func everything(t testing.TB, file []byte) string {
	t.Helper()
	parsed, err := api.ReadContext(t.Context(), bytes.NewReader(file), model.NewStatelessConfiguration())
	require.NoError(t, err)
	var out strings.Builder
	for number := range parsed.Table {
		found, err := parsed.Dereference(*types.NewIndirectRef(number, 0))
		require.NoError(t, err)
		if found == nil {
			continue
		}
		fmt.Fprintf(&out, "%v\n", found)
		if stream, ok := found.(types.StreamDict); ok {
			out.Write(stream.Raw)
			if data, last := (&run{ctx: t.Context(), object: (&opened{Context: parsed}).object, work: maxWork}).
				decode(fromFile(stream.Dict).(Dict), stream.Raw, 1<<26); last == nil {
				out.Write(data)
				out.WriteString("\n" + strungTogether(data) + "\n")
			}
		}
	}
	return out.String()
}

func strungTogether(content []byte) string {
	l := &lexer{src: content}
	var out strings.Builder
	var add func(value any)
	add = func(value any) {
		switch v := value.(type) {
		case String:
			out.Write(v)
		case Array:
			for _, entry := range v {
				add(entry)
			}
		case Dict:
			for _, entry := range v {
				add(entry)
			}
		}
	}
	for {
		value, ok, err := l.next(0)
		if !ok || err != nil {
			return out.String()
		}
		add(value)
	}
}
