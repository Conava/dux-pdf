package pdfwrite

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

// Longer than any test runs, however slow the machine is.
func TestMain(m *testing.M) {
	parseLimit = time.Hour
	os.Exit(m.Run())
}

// ends fails when do never returns. How long it takes depends on the machine, so tests limit what it allocates.
func ends(t *testing.T, do func()) {
	t.Helper()
	runtime.GC() // garbage of other tests would raise what the watch over the heap allows
	done := make(chan struct{})
	go func() {
		defer close(done)
		do()
	}()
	await.Next(t, done, "it to end")
}

func TestRepetitiveXMPDoesNotHoldUpASave(t *testing.T) {
	const (
		times     = 30_000
		start     = `<rdf:RDF xmlns:rdf="` + nsRDF + `" xmlns:xmp="` + nsXMP + `">`
		attribute = ` xmp:ModifyDate="1"`
		empty     = `<rdf:Description></rdf:Description></rdf:RDF>`
	)
	var namespaces strings.Builder
	for i := range times {
		fmt.Fprintf(&namespaces, ` xmlns:n%d="%s"`, i, nsXMP)
	}
	for name, packet := range map[string]string{
		"attributes": start + `<rdf:Description` + strings.Repeat(attribute, times) + `/>` + empty,
		"elements":   strings.Repeat(`<a xmlns:b="c">`, times) + start + strings.Repeat(`<rdf:Description`+attribute+`/>`, times) + empty + strings.Repeat("</a>", times),
		"namespaces": `<a` + namespaces.String() + `>` + start + strings.Repeat(`<rdf:Description`+attribute+`/>`, times) + empty + `</a>`,
	} {
		t.Run(name, func(t *testing.T) {
			data := withXMP(packet)
			var out []byte
			// A copy of the packet for each change would take gigabytes.
			little(t, 200, func() {
				var err error
				out, _, err = Append(t.Context(), section(data), "", Changes{Pages: pagesOf(1, Page{Page: &doc.Page{}}), Info: Info{Modified: now}})
				assert.NoError(t, err)
			})
			require.NotNil(t, out)
			edited := packetOf(t, out)
			assert.Equal(t, 1, strings.Count(edited, "xmp:ModifyDate xmlns"))
			assert.NotContains(t, edited, attribute)
		})
	}
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := editXMP(stopped, []byte(start+empty), Info{Modified: now})
	assert.ErrorIs(t, err, context.Canceled)
}

// layered is a page that uses these layers, with objects of its own behind them from 4+layers on.
func layered(layers int, config string, more ...string) []byte {
	var all, named strings.Builder
	for i := range layers {
		fmt.Fprintf(&all, "%d 0 R ", 4+i)
		fmt.Fprintf(&named, "/L%d %d 0 R", i, 4+i)
	}
	objects := []string{
		"<</Type/Catalog/Pages 2 0 R/OCProperties<</OCGs[" + all.String() + "]/D<<" + config + ">>>>>>",
		onePage, "<</Type/Page/Parent 2 0 R/Resources<</Properties<<" + named.String() + ">>>>>>",
	}
	objects = append(objects, slices.Repeat([]string{"<</Type/OCG/Name(l)>>"}, layers)...)
	return written("", append(objects, more...)...)
}

// The layers of an inserted page have to be found among those of its file, which can list each of them any number of
// times.
func TestRepetitiveLayersDoNotHoldUpASave(t *testing.T) {
	const layers = 20_000
	// The target's page has the same layers, as copies of its own.
	target := layered(layers, "")
	insert := func(from []byte) ([]byte, error) {
		out, _, err := Append(t.Context(), section(target), "", Changes{Pages: []Page{{Page: &doc.Page{}, Origin: &Origin{File: section(from)}}}})
		return out, err
	}
	repeated := func(times int) string { return "[" + strings.Repeat("4 0 R ", times) + "]" }

	var out []byte
	from := layered(layers, "/OFF"+repeated(1_000_000)+"/AS[<</Event/View/OCGs"+repeated(1000)+">>]")
	little(t, 1500, func() {
		var err error
		out, err = insert(from)
		assert.NoError(t, err)
	})
	require.NotNil(t, out)
	f := parsed(t, out, "")
	catalog, err := f.Catalog()
	require.NoError(t, err)
	config := catalog["OCProperties"].(types.Dict)["D"].(types.Dict)
	once := types.Array{*types.NewIndirectRef(4, 0)}
	assert.Equal(t, once, config["OFF"])
	assert.Equal(t, once, config["AS"].(types.Array)[0].(types.Dict)["OCGs"])
	uses := "/AS[" + strings.Repeat(fmt.Sprintf("<</Event/View/OCGs %d 0 R>>", 4+layers), 100) + "]"
	little(t, 1500, func() {
		_, err := insert(layered(layers, uses, repeated(200_000)))
		assert.ErrorIs(t, err, ErrTooLarge)
	})
}

// The first object is the catalog.
func written(trailer string, objects ...string) []byte {
	var b, table bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	for i, object := range objects {
		fmt.Fprintf(&table, "%010d 00000 n \n", b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n%strailer\n<</Size %d/Root 1 0 R%s>>\nstartxref\n%d\n%%%%EOF\n",
		len(objects)+1, table.Bytes(), len(objects)+1, trailer, start)
	return b.Bytes()
}

const (
	catalog = "<</Type/Catalog/Pages 2 0 R>>"
	onePage = "<</Type/Pages/Kids[3 0 R]/Count 1/MediaBox[0 0 100 100]>>"
	page    = "<</Type/Page/Parent 2 0 R>>"
)

// doubledEncryption is an encrypted file whose encryption dictionary leads to leaf in 1<<levels ways, added behind
// the file so that nothing else in it changes.
func doubledEncryption(t *testing.T, levels int, leaf string) []byte {
	t.Helper()
	data, err := Encrypt(t.Context(), pdftest.Text(1), "pw")
	require.NoError(t, err)
	f := parsed(t, data, "pw")
	number := f.Encrypt.ObjectNumber.Value()
	first := *f.Size
	at := bytes.Index(data, fmt.Appendf(nil, "\n%d 0 obj", number))
	require.Positive(t, at)
	start := bytes.Index(data[at:], []byte("<<")) + at
	end := bytes.Index(data[at:], []byte("endobj")) + at
	dict := bytes.TrimSpace(data[start:end])
	encryption := fmt.Sprintf("%s /X %d 0 R>>", bytes.TrimSuffix(dict, []byte(">>")), first)

	b := bytes.NewBuffer(bytes.Clone(data))
	var table bytes.Buffer
	add := func(number int, object string) {
		fmt.Fprintf(&table, "%d 1\n%010d 00000 n \n", number, b.Len())
		fmt.Fprintf(b, "%d 0 obj\n%s\nendobj\n", number, object)
	}
	add(number, encryption)
	for i := range levels {
		add(first+i, fmt.Sprintf("<</A %[1]d 0 R/B %[1]d 0 R>>", first+i+1))
	}
	add(first+levels, leaf)
	previous := bytes.Fields(data[bytes.LastIndex(data, []byte("startxref"))+len("startxref"):])[0]
	id := f.ID.PDFString()
	start = b.Len()
	fmt.Fprintf(b, "xref\n%strailer\n<</Size %d/Root %s/Encrypt %d 0 R/ID%s/Prev %s>>\nstartxref\n%d\n%%%%EOF\n",
		table.String(), first+levels+1, f.Root.PDFString(), number, id, previous, start)
	return b.Bytes()
}

// little fails when do allocates more than this many megabytes.
func little(t *testing.T, most uint64, do func()) {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	ends(t, do)
	runtime.ReadMemStats(&after)
	if pdftest.RaceDetector {
		return // the race detector allocates by itself
	}
	assert.LessOrEqual(t, (after.TotalAlloc-before.TotalAlloc)>>20, most, "megabytes")
}

func references(from, count int) string {
	var b strings.Builder
	for i := range count {
		fmt.Fprintf(&b, "%d 0 R ", from+i)
	}
	return b.String()
}

func TestWhatIsReferredToTwiceIsWrittenOnlySoOften(t *testing.T) {
	long := strings.Repeat("a", 200_000)
	t.Run("encryption", func(t *testing.T) {
		data := doubledEncryption(t, 22, "/"+long[:100])
		little(t, 50, func() {
			_, err := Inspect(t.Context(), section(data), "pw")
			assert.ErrorContains(t, err, "encryption dictionary is too long")
			assert.ErrorIs(t, err, ErrTooLarge)
		})
	})
	t.Run("pages", func(t *testing.T) {
		const nodes = 300
		objects := []string{catalog, "<</Type/Pages/Count 1/Kids[" + references(5, nodes) + "]>>", page, "[" + strings.Repeat("3 0 R ", 15_000) + "]"}
		data := written("", append(objects, slices.Repeat([]string{"<</Type/Pages/Parent 2 0 R/Count 1/Kids 4 0 R>>"}, nodes)...)...)
		little(t, 700, func() {
			_, err := Inspect(t.Context(), section(data), "")
			assert.ErrorIs(t, err, ErrTooLarge)
		})
	})
	t.Run("categories", func(t *testing.T) {
		const times = 1000
		from := layersUsed(strings.Repeat("5 0 R ", 10*times), "/View", strings.Repeat("/View ", times))
		little(t, 150, func() {
			_, _, err := Append(t.Context(), section(layersUsed("", "", "")), "", Changes{Pages: []Page{{Page: &doc.Page{}, Origin: &Origin{File: section(from)}}}})
			assert.ErrorIs(t, err, ErrTooLarge)
		})
	})
	t.Run("annotations", func(t *testing.T) {
		const pages = 1000
		objects := []string{catalog, "<</Type/Pages/MediaBox[0 0 100 100]/Count 1000/Kids[" + references(4, pages) + "]>>", "[<</Type/Annot/Contents(" + long + ")>>9999 0 R]"}
		data := written("", append(objects, slices.Repeat([]string{"<</Type/Page/Parent 2 0 R/Annots 3 0 R>>"}, pages)...)...)
		little(t, 300, func() {
			_, _, err := Prepare(t.Context(), section(data), "", Preparation{})
			assert.ErrorIs(t, err, ErrTooLarge)
		})
	})
	t.Run("names and keys", func(t *testing.T) {
		const pages = 1000
		for _, entry := range []string{"/X/" + long, "/" + long + " 1"} {
			objects := []string{catalog, "<</Type/Pages/MediaBox[0 0 100 100]/Count 1000/Kids[" + references(4, pages) + "]>>", "[<</Type/Annot" + entry + ">>9999 0 R]"}
			data := written("", append(objects, slices.Repeat([]string{"<</Type/Page/Parent 2 0 R/Annots 3 0 R>>"}, pages)...)...)
			little(t, 300, func() {
				_, _, err := Prepare(t.Context(), section(data), "", Preparation{})
				assert.ErrorIs(t, err, ErrTooLarge)
			})
		}
		from := layersUsed(strings.Repeat("5 0 R ", pages), "/View", "/"+long)
		little(t, 300, func() {
			_, _, err := Append(t.Context(), section(layersUsed("", "", "")), "", Changes{Pages: []Page{{Page: &doc.Page{}, Origin: &Origin{File: section(from)}}}})
			assert.ErrorIs(t, err, ErrTooLarge)
		})
	})
	t.Run("filters", func(t *testing.T) {
		const streams = 1500
		objects := []string{catalog, onePage, page, "[" + strings.Repeat("/FlateDecode ", 10*streams) + "]"}
		data := written("", append(objects, slices.Repeat([]string{"<</Length 3/Filter 4 0 R>>\nstream\nabc\nendstream"}, streams)...)...)
		usual := heapGrowth
		heapGrowth = 32 << 20
		t.Cleanup(func() { heapGrowth = usual })
		// How much it allocates until then depends on the load.
		ends(t, func() {
			_, err := Inspect(t.Context(), section(data), "")
			assert.ErrorIs(t, err, ErrTooLarge)
		})
	})
	t.Run("annotations looked at", func(t *testing.T) {
		const pages = 1000
		objects := []string{catalog, "<</Type/Pages/MediaBox[0 0 100 100]/Count 1000/Kids[" + references(4, pages) + "]>>", "[" + strings.Repeat("2 0 R ", 10_000) + "]"}
		data := written("", append(objects, slices.Repeat([]string{"<</Type/Page/Parent 2 0 R/Annots 3 0 R>>"}, pages)...)...)
		little(t, 200, func() {
			_, err := Inspect(t.Context(), section(data), "")
			assert.ErrorIs(t, err, ErrTooLarge)
		})
	})
	t.Run("form fields", func(t *testing.T) {
		const fields = 300
		objects := []string{
			"<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[" + references(8, fields) + "]>>>>",
			"<</Type/Pages/MediaBox[0 0 100 100]/Count 2/Kids[3 0 R 4 0 R]>>", page, "<</Type/Page/Parent 2 0 R/Annots[6 0 R]>>",
			"[6 0 R " + strings.Repeat("7 0 R ", 20_000) + "]", "<</Type/Annot/Subtype/Widget/P 4 0 R>>", "<</T(a)>>",
		}
		data := written("", append(objects, slices.Repeat([]string{"<</Kids 5 0 R>>"}, fields)...)...)
		little(t, 400, func() {
			_, _, err := Prepare(t.Context(), section(data), "", Preparation{Kept: []bool{true, false}})
			assert.ErrorIs(t, err, ErrTooLarge)
		})
	})
	t.Run("descriptions", func(t *testing.T) {
		const times = 3000
		data := written("", append([]string{catalog, onePage, page}, slices.Repeat([]string{"<</DuxPDFTaken 7>>"}, times)...)...)
		length := int64(len(long))
		taken := Metadata{7: {Dict: types.Dict{"Length": types.Integer(length)}, Raw: []byte(long), StreamLength: &length}}
		little(t, 300, func() {
			_, _, err := Append(t.Context(), section(data), "", Changes{Pages: pagesOf(1, Page{Page: &doc.Page{}}), Metadata: taken})
			assert.ErrorIs(t, err, ErrTooLarge)
		})
	})
	t.Run("trailer", func(t *testing.T) {
		data := written("/Encrypt<</A 1>>"+strings.Repeat("/B 1", 2000)+"/B("+long+")", catalog, onePage, page)
		little(t, 20, func() {
			out, err := WithEncryptionObject(section(data))
			if assert.NoError(t, err) {
				assert.Less(t, out.Size(), int64(3*len(data)))
			}
		})
	})
}

// Object 5 is the page's use of a layer.
func layersUsed(uses, event, categories string) []byte {
	return written("",
		"<</Type/Catalog/Pages 2 0 R/OCProperties<</OCGs[4 0 R]/D<</AS["+uses+"]>>>>>>", onePage,
		"<</Type/Page/Parent 2 0 R/Resources<</Properties<</L 4 0 R>>>>>>", "<</Type/OCG/Name(l)>>",
		"<</OCGs[4 0 R]/Event "+event+"/Category["+categories+"]>>", "/Print", "<</Not/AName>>")
}

func TestAUseOfALayerIsCopiedWithoutReferences(t *testing.T) {
	target := layersUsed("", "", "")
	for name, test := range map[string]struct{ event, categories, want string }{
		"names":              {"/View", "/Zoom", "[<</Category[/Zoom]/Event/View/OCGs[4 0 R]>>]"},
		"references":         {"6 0 R", "6 0 R 7 0 R (x) /Zoom", "[<</Category[/Print/Zoom]/Event/Print/OCGs[4 0 R]>>]"},
		"an event of a kind": {"7 0 R", "/Zoom", ""},
	} {
		out := appended(t, target, "", Changes{Pages: []Page{{Page: &doc.Page{}, Origin: &Origin{File: section(layersUsed("5 0 R", test.event, test.categories))}}}})
		f := parsed(t, out, "")
		properties, err := f.Catalog()
		require.NoError(t, err)
		uses := properties["OCProperties"].(types.Dict)["D"].(types.Dict)["AS"].(types.Array)
		if test.want == "" {
			assert.Empty(t, uses, name)
		} else {
			assert.Equal(t, test.want, uses.PDFString(), name)
		}
	}
}

func TestSizesAFileClaimsAreNotRead(t *testing.T) {
	const times = 2000
	t.Run("descriptions", func(t *testing.T) {
		description := "<</Type/Metadata/Length 400>>\nstream\n" + strings.Repeat("a", 400) + "\nendstream"
		data := written("", append([]string{catalog, onePage, page}, slices.Repeat([]string{description}, times)...)...)
		// Spaces that only pdfcpu takes for some, so the start of the dictionary isn't found.
		data = bytes.ReplaceAll(data, []byte(" 0 obj\n<</Type/Metadata"), []byte("\x000 obj\n<</Type/Metadata"))
		little(t, 300, func() {
			_, err := Inspect(t.Context(), section(data), "")
			assert.NoError(t, err)
		})
	})
	sections := func(entries, rows string) []byte {
		var b bytes.Buffer
		b.WriteString("%PDF-1.7\n1 0 obj\n" + catalog + "\nendobj\n")
		previous := ""
		for i := range times {
			at := b.Len()
			fmt.Fprintf(&b, "%d 0 obj\n<</Type/XRef/Size 3/Root 1 0 R/W[1 4 1]/Index[1 1]%s%s>>\nstream\n%s%s\nendstream\nendobj\n",
				10+i, entries, previous, rows, strings.Repeat(" ", 400))
			previous = fmt.Sprintf("/Prev %d", at)
		}
		fmt.Fprintf(&b, "startxref\n%s\n%%%%EOF\n", previous[len("/Prev "):])
		return b.Bytes()
	}
	t.Run("cross-references", func(t *testing.T) {
		data := sections("/Length 1000000", "\x01\x00\x00\x00\x09\x00")
		little(t, 100, func() { assert.NoError(t, CheckSize(t.Context(), section(data))) })
		stopped, cancel := context.WithCancel(t.Context())
		cancel()
		assert.ErrorIs(t, CheckSize(stopped, section(data)), context.Canceled)
	})
	t.Run("cross-references in hexadecimal", func(t *testing.T) {
		data := sections("/Length 1000000/Filter/ASCIIHexDecode", "010000000900>")
		little(t, 1000, func() { assert.ErrorIs(t, CheckSize(t.Context(), section(data)), ErrTooLarge) })
	})
	t.Run("rows", func(t *testing.T) {
		data := written("", catalog)
		data = append(data[:bytes.Index(data, []byte("xref"))], fmt.Sprintf(
			"9 0 obj\n<</Type/XRef/Size 3/Root 1 0 R/W[1 4 1]/Index[1 1000000]/Length 9/Filter/FlateDecode/DecodeParms<</Predictor 12/Columns 1000000>>>>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n",
			"x\x9c\x03\x00\x00\x00\x00\x01x", bytes.Index(data, []byte("xref")))...)
		assert.ErrorContains(t, CheckSize(t.Context(), section(data)), "wide")
	})
}

// Other readers accept all of these.
func TestAnOddTableIsAccepted(t *testing.T) {
	row := []byte{1, 0, 0, 0, 0, 0}
	for name, c := range map[string]struct {
		index, parms string
		data         []byte
	}{
		"fewer rows than it says": {"/Index[1 50]", "", bytes.Repeat(row, 3)},
		"lines wider than a row":  {"/Index[1 4]", "/DecodeParms<</Predictor 12/Columns 12>>", bytes.Repeat(append([]byte{0}, slices.Repeat(row, 2)...), 2)},
	} {
		t.Run(name, func(t *testing.T) {
			var packed bytes.Buffer
			z := zlib.NewWriter(&packed)
			_, err := z.Write(c.data)
			require.NoError(t, err)
			require.NoError(t, z.Close())
			data := written("", catalog)
			at := bytes.Index(data, []byte("xref"))
			data = append(data[:at], fmt.Sprintf(
				"9 0 obj\n<</Type/XRef/Size 60/Root 1 0 R/W[1 4 1]%s/Length %d/Filter/FlateDecode%s>>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n",
				c.index, packed.Len(), c.parms, packed.Bytes(), at)...)
			assert.NoError(t, CheckSize(t.Context(), section(data)))
		})
	}
}

func TestMemoryThatRunsOutAtTheLastMomentIsStillAnError(t *testing.T) {
	ends(t, func() {
		var taken []byte
		_, err := watchHeap(t.Context(), 0, func(ctx context.Context) (*int, error) {
			taken = make([]byte, 64<<20)
			<-ctx.Done()
			return new(int), nil
		})
		assert.ErrorIs(t, err, ErrTooLarge)
		runtime.KeepAlive(taken)
	})
}
