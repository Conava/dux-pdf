package e2e

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

const memoryLimit = 1500 << 20

const anyOutcome = "any"

// A collection gets no more than this part of the work that a slow page takes.
const shareOfOneCollection = 4

// This much of a slow page is enough to see that; drawing all of it takes until the time limit.
const enoughWork = 3 * time.Second

var refusals = []string{"DAMAGED", "NOTPDF", "PASSWORD", "TOOLARGE", "TOOMANY", "TIMEOUT"}

type hostile struct {
	name string
	data []byte
	want string
}

type pictures struct {
	events <-chan map[string]any
	got    map[string][]map[string]any
	seq    map[string]int
}

func newPictures(a *app) *pictures {
	return &pictures{events: a.subscribe("tiles"), got: map[string][]map[string]any{}, seq: map[string]int{}}
}

// A stand-in that was announced is not announced again.
func (p *pictures) want(a *app, d *document, revs []float64, scale float64) int {
	a.t.Helper()
	var pages []any
	first := p.seq[d.id] == 0
	for i := range min(3, len(d.pages)) {
		page := map[string]any{"page": d.pages[i], "rev": revs[i], "tiles": [][]int{{0, 0}}}
		if first {
			page["fit"] = 320
		}
		pages = append(pages, page)
	}
	p.got[d.id] = nil
	p.seq[d.id]++
	a.must("view.set", map[string]any{
		"docId": d.id, "channel": "pages", "seq": p.seq[d.id], "replaces": p.seq[d.id] - 1,
		"scale": scale, "pages": pages,
	})
	if first {
		return 2 * len(pages)
	}
	return len(pages)
}

func (p *pictures) wait(t *testing.T, docID string, count int) []map[string]any {
	t.Helper()
	for len(p.got[docID]) < count {
		p.take(await.Next(t, p.events, fmt.Sprintf("%d pictures or errors of %s", count, docID)))
	}
	return p.got[docID]
}

func (p *pictures) take(event map[string]any) {
	id := event["docId"].(string)
	for _, image := range event["images"].([]any) {
		p.got[id] = append(p.got[id], image.(map[string]any))
	}
}

func revsOf(result map[string]any) []float64 {
	var revs []float64
	for _, page := range result["pages"].([]any) {
		revs = append(revs, page.([]any)[3].(float64))
	}
	return revs
}

func openHostileSet(t *testing.T, set []hostile) {
	a := startApp(t)
	p := newPictures(a)
	dir := t.TempDir()
	answer := a.must("doc.open", map[string]any{"path": write(t, filepath.Join(dir, "healthy.pdf"), pdftest.Text(30))})
	healthy, healthyRevs := opened(answer), revsOf(answer)
	scale := 1.0
	stillRenders := func(t *testing.T) {
		t.Helper()
		// A new scale every time, so that nothing comes from the cache.
		scale += 0.03
		n := p.want(a, healthy, healthyRevs, scale)
		for _, image := range p.wait(t, healthy.id, n) {
			require.Nil(t, image["error"], "the healthy document: %v", image["error"])
		}
	}
	stillRenders(t)

	for i, file := range set {
		t.Run(file.name, func(t *testing.T) {
			a.t = t
			path := write(t, filepath.Join(dir, fmt.Sprintf("%d.pdf", i)), file.data)
			// A file that may be refused may also take longer than any limit, so it gets a short one. What must
			// succeed, like the healthy document, is only asked for with the long one.
			if file.want == anyOutcome {
				a.hurry()
			}
			result := a.call("doc.open", map[string]any{"path": path})
			outcome := "ok"
			if result["ok"] != true {
				outcome = result["code"].(string)
			}
			t.Logf("open: %s", outcome)
			switch file.want {
			case anyOutcome:
				if outcome != "ok" {
					assert.Contains(t, refusals, outcome)
				}
			default:
				assert.Equal(t, file.want, outcome)
			}
			if outcome == "PASSWORD" && file.name == "password.pdf" {
				result = a.call("doc.open", map[string]any{"path": path, "password": pdftest.UserPassword})
				require.Equal(t, true, result["ok"])
				outcome = "ok"
			}
			if outcome != "ok" {
				a.unhurry()
				stillRenders(t)
				return
			}
			d := opened(result)
			a.hurry()
			n := 0
			if len(d.pages) > 0 {
				n = p.want(a, d, revsOf(result), 2)
			}
			var drawn, failed []string
			for _, image := range p.wait(t, d.id, n) {
				if image["error"] != nil {
					failed = append(failed, fmt.Sprint(image["error"]))
				} else {
					drawn = append(drawn, image["page"].(string))
				}
			}
			t.Logf("%d pages, %d pictures, errors %v", len(d.pages), len(drawn), failed)
			a.unhurry()
			stillRenders(t)
			a.hurry()
			use(a, d)
			a.unhurry()
			stillRenders(t)
			t.Logf("peak memory %d MB", a.peakMemory()>>20)
		})
		a.t = t
	}

	peak := a.peakMemory()
	t.Logf("peak memory of the app: %d MB", peak>>20)
	if !pdftest.RaceDetector {
		assert.Less(t, peak, int64(memoryLimit))
	}
	a.quit()
}

// Every request must be answered; a refusal is an answer.
func use(a *app, d *document) {
	a.t.Helper()
	ids := map[string]any{"docId": d.id}
	a.call("doc.properties", ids)
	a.call("doc.outline", ids)
	a.call("annots.scan", map[string]any{"docId": d.id, "scanId": 1})
	if len(d.pages) > 0 {
		a.call("search.start", map[string]any{"docId": d.id, "query": "page", "searchId": 1, "fromPage": d.pages[0]})
	}
	for _, page := range d.pages[:min(3, len(d.pages))] {
		a.call("page.info", map[string]any{"docId": d.id, "page": page})
	}
	if len(d.pages) > 0 {
		// Not the whole text: reading 500 pages takes a minute under the race detector.
		last := d.pages[min(3, len(d.pages))-1]
		a.call("text.copy", map[string]any{"docId": d.id, "unit": "char",
			"from": map[string]any{"page": d.pages[0], "x": 0, "y": 0},
			"to":   map[string]any{"page": last, "x": 10000, "y": 10000}})
	}
	a.call("search.stop", ids)
}

func TestEveryDamagedFixtureLeavesTheHealthyDocumentAlone(t *testing.T) {
	wanted := map[string]string{
		"text.pdf": "ok", "links.pdf": "ok", "mixed.pdf": "ok", "few-larger.pdf": "ok", "annotations.pdf": "ok", "locked.pdf": "ok",
		"locked-annotations.pdf": "ok", "patches.pdf": "ok", "form.pdf": "ok", "form-bare.pdf": "ok",
		"long-contents.pdf": "ok", "titled-contents.pdf": "ok", "review.pdf": "ok",
		"image.pdf": "ok", "huge-page.pdf": "ok", "bad-xref.pdf": "ok", "password.pdf": "PASSWORD",
		"many-pages.pdf": "TOOMANY", "cut-off.pdf": "DAMAGED", "not-a-pdf.pdf": "NOTPDF",
	}
	var set []hostile
	for name, data := range pdftest.Fixtures() {
		require.Contains(t, wanted, name, "a new fixture needs an expected outcome")
		set = append(set, hostile{name, data(), wanted[name]})
	}
	sort.Slice(set, func(i, j int) bool { return set[i].name < set[j].name })
	openHostileSet(t, append(set, damaged()...))
}

func damaged() []hostile {
	text := pdftest.Text(20)
	flip := func(data []byte, from, to int) []byte {
		out := bytes.Clone(data)
		for i := from; i < to && i < len(out); i += 7 {
			out[i] ^= 0x5a
		}
		return out
	}
	image := pdftest.Image()
	locked := pdftest.Password()
	encrypt := bytes.Index(locked, []byte("/O"))
	set := []hostile{
		{"empty", nil, anyOutcome},
		{"header only", []byte("%PDF-1.7\n"), anyOutcome},
		{"binary noise", append([]byte("%PDF-1.7\n"), noise(1<<20)...), anyOutcome},
		{"flipped picture data", flip(image, len(image)/3, len(image)*2/3), anyOutcome},
		{"flipped middle", flip(text, len(text)/3, len(text)/3+4000), anyOutcome},
		{"flipped password keys", flip(locked, max(encrypt, 0), max(encrypt, 0)+200), anyOutcome},
		{"no pages", pdf("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[]/Count 0>>"), anyOutcome},
		{"page tree loop", pdf("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[2 0 R]/Count 5>>"), anyOutcome},
		{"pages that are missing", pdf("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[9 0 R 8 0 R]/Count 2>>"), anyOutcome},
		{"wrong types", pdf("<</Type/Catalog/Pages 2 0 R/Outlines 7/AcroForm(x)>>",
			"<</Type/Pages/Kids[3 0 R]/Count(many)>>",
			"<</Type/Page/Parent 2 0 R/MediaBox(big)/Annots 5/Contents[1 0 R]/Resources 4>>"), anyOutcome},
		{"page of no size", pdf("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>",
			"<</Type/Page/Parent 2 0 R/MediaBox[0 0 0 0]>>"), anyOutcome},
	}
	for _, percent := range []int{10, 30, 90, 99} {
		set = append(set, hostile{fmt.Sprintf("cut at %d percent", percent), text[:len(text)*percent/100], anyOutcome})
	}
	return set
}

func noise(n int) []byte {
	out := make([]byte, n)
	seed := uint32(1)
	for i := range out {
		seed = seed*1103515245 + 12345
		out[i] = byte(seed >> 16)
	}
	return out
}

// The first object is the catalog.
func pdf(objects ...string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	var at []int
	for i, object := range objects {
		at = append(at, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range at {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return b.Bytes()
}

func stream(dict, data string) string {
	return fmt.Sprintf("<<%s/Length %d>>\nstream\n%s\nendstream", dict, len(data), data)
}

// The further objects are numbered from 4 on.
func onePage(attributes string, more ...string) []byte {
	return pdf(slices.Concat([]string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R" + attributes + ">>",
	}, more)...)
}

func bombs() []hostile {
	// Content that inflates to 512 MB from half a megabyte.
	var packed bytes.Buffer
	z, _ := zlib.NewWriterLevel(&packed, zlib.BestCompression)
	chunk := bytes.Repeat([]byte("0 0 1 1 re f\n "), 1<<16)
	for written := 0; written < 512<<20; written += len(chunk) {
		_, _ = z.Write(chunk)
	}
	_ = z.Close()

	// Each form draws the next one ten times.
	forms := []string{}
	const levels = 10
	for i := range levels {
		content := "0 0 1 1 re f"
		resources := ""
		if i < levels-1 {
			content = strings.Repeat("/N Do ", 10)
			resources = fmt.Sprintf("/Resources<</XObject<</N %d 0 R>>>>", 5+i+1)
		}
		forms = append(forms, stream("/Type/XObject/Subtype/Form/BBox[0 0 595 842]"+resources, content))
	}

	annots := make([]string, 0, 60_000)
	refs := make([]string, 0, 60_000)
	for i := range 60_000 {
		annots = append(annots, fmt.Sprintf("<</Type/Annot/Subtype/Square/Rect[%d 10 %d 40]/Contents(c%d)>>", i%500, i%500+30, i))
		refs = append(refs, fmt.Sprintf("%d 0 R", 4+i))
	}

	deep := strings.Repeat("[", 100_000) + strings.Repeat("]", 100_000)
	const a4 = "/MediaBox[0 0 595 842]"
	return []hostile{
		{"content that inflates to 512 MB", onePage(a4+"/Contents 4 0 R",
			stream("/Filter/FlateDecode", packed.String())), anyOutcome},
		{"forms in forms", onePage(a4+"/Contents 4 0 R/Resources<</XObject<</N 5 0 R>>>>",
			append([]string{stream("", "/N Do")}, forms...)...), anyOutcome},
		{"picture that claims 100000 pixels a side", onePage(a4+"/Contents 4 0 R/Resources<</XObject<</I 5 0 R>>>>",
			stream("", "595 0 0 842 0 0 cm /I Do"),
			stream("/Type/XObject/Subtype/Image/Width 100000/Height 100000/ColorSpace/DeviceRGB/BitsPerComponent 8", "abc")),
			anyOutcome},
		{"page a thousand million points wide", onePage("/MediaBox[0 0 1000000000 1000000000]"), anyOutcome},
		{"60000 annotations on a page", onePage(a4+"/Annots["+strings.Join(refs, " ")+"]", annots...), anyOutcome},
		{"100000 nested arrays", onePage(a4+"/PieceInfo "+deep+"/Contents 4 0 R", stream("", deep+" 0 0 9 9 re f")), anyOutcome},
	}
}

// slowPage needs little memory and hours of drawing: every one of its fills blends the whole page.
func slowPage() []byte {
	return onePage("/MediaBox[0 0 595 842]/Contents 4 0 R/Resources<</ExtGState<</G<</ca 0.01/BM/Multiply>>>>>>",
		stream("", "/G gs "+strings.Repeat("0 0 595 842 re f ", 200_000)))
}

func TestAStuckPageLeavesTheHealthyDocumentAnswering(t *testing.T) {
	a := startApp(t)
	p := newPictures(a)
	dir := t.TempDir()
	answer := a.must("doc.open", map[string]any{"path": write(t, filepath.Join(dir, "healthy.pdf"), pdftest.Text(100))})
	healthy, healthyRevs := opened(answer), revsOf(answer)
	answer = a.must("doc.open", map[string]any{"path": write(t, filepath.Join(dir, "slow.pdf"), slowPage())})
	stuck := opened(answer)
	a.hurry()
	n := p.want(a, stuck, revsOf(answer), 2)
	for _, image := range p.wait(t, stuck.id, n) {
		require.Equal(t, "TIMEOUT", image["error"])
	}
	a.unhurry()

	// The calls that hang stay on their workers. Reading all the text allocates enough to start a garbage
	// collection, which has to stop every goroutine.
	for range 3 {
		a.must("text.copy", map[string]any{"docId": healthy.id, "all": true})
	}
	n = p.want(a, healthy, healthyRevs, 1.5)
	for _, image := range p.wait(t, healthy.id, n) {
		require.Nil(t, image["error"])
	}
	a.call("page.info", map[string]any{"docId": stuck.id, "page": stuck.pages[0]})
	a.quit()
}

func zeros(megabytes int) string {
	return string(pdftest.Deflate(make([]byte, megabytes<<20)))
}

// A garbage collection stops every goroutine, and it can't stop one inside WebAssembly. So without checkpoints in there
// a collection that comes during a long call ends only when that call does, and the whole app waits for it.
func TestNoCallIntoPDFiumFreezesTheApp(t *testing.T) {
	var lines strings.Builder
	for i := range 400_000 {
		fmt.Fprintf(&lines, " %d %d l", i*7919%595, i*104729%842)
	}
	const page = "/MediaBox[0 0 595 842]/Contents 4 0 R"
	const fax = "/Type/XObject/Subtype/Image/Width 1728/Height 2000/BitsPerComponent 1/ColorSpace/DeviceGray" +
		"/Filter[/FlateDecode/CCITTFaxDecode]/DecodeParms[<<>><</K 0/Columns 1728/Rows 2000>>]"
	for name, data := range map[string][]byte{
		"one path that takes long": onePage(page, stream("", "[1 1] 0 d 0 0 m"+lines.String()+" S")),
		"a page that loads long":   onePage(page, stream("", strings.Repeat("0 0 1 1 re f\n", 5_000_000))),
		"content unpacked bit by bit": onePage(page,
			stream("/Filter/FlateDecode/DecodeParms<</Predictor 2/Colors 1/BitsPerComponent 1/Columns 1845493752>>", zeros(220))),
		"an empty fax": onePage(page+"/Resources<</XObject<</I 5 0 R>>>>",
			stream("", "595 0 0 842 0 0 cm /I Do"), stream(fax, zeros(250))),
	} {
		t.Run(name, func(t *testing.T) {
			a := startApp(t)
			p := newPictures(a)
			dir := t.TempDir()
			healthy := opened(a.must("doc.open", map[string]any{"path": write(t, filepath.Join(dir, "healthy.pdf"), pdftest.Text(100))}))
			answer := a.must("doc.open", map[string]any{"path": write(t, filepath.Join(dir, "slow.pdf"), data)})
			slow := opened(answer)
			p.want(a, slow, revsOf(answer), 2)
			// Measured in work done and not in time, which a busy machine stretches. A collection that waits for a call
			// to end has nearly all of that call's work done during it.
			var first, last, longest time.Duration
			for first == 0 || len(p.events) == 0 && last-first < enoughWork {
				before, after := a.collect()
				a.call("ping", nil)
				if first == 0 {
					first = before
				}
				last, longest = after, max(longest, after-before)
				// Leaves the processor to the drawing. A slower or faster machine only changes the number of rounds.
				time.Sleep(20 * time.Millisecond) //nolint:forbidigo // the result is the same at any length
			}
			t.Logf("of %v of work on the slow page, the longest collection took %v", last-first, longest)
			assert.Less(t, longest, (last-first)/shareOfOneCollection)
			a.must("text.copy", map[string]any{"docId": healthy.id, "all": true})
			a.quit()
		})
	}
}

// The oversized cases take up to a gigabyte of memory, so they run only on request: DPDF_E2E_OVERSIZED=1.
func TestOversizedContentLeavesTheHealthyDocumentAlone(t *testing.T) {
	if os.Getenv("DPDF_E2E_OVERSIZED") == "" {
		t.Skip("set DPDF_E2E_OVERSIZED=1; peaks at almost 1 GB")
	}
	openHostileSet(t, bombs())
}
