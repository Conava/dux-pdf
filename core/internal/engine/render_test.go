package engine

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/klippa-app/go-pdfium/requests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/appearance"
	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func TestALayerAndHiddenAnnotationsLeaveNothingBehind(t *testing.T) {
	e := startEngine(t)
	require.NoError(t, e.With(t.Context(), openFixture(t, pdftest.Annotations()), Interactive, func(d Doc) error {
		box, err := d.Box(0)
		require.NoError(t, err)
		draw := func(hide []int, layer []byte) []byte {
			const w, h = 595, 842
			pixels := make([]byte, w*h*4)
			require.NoError(t, d.Render(RenderRequest{Hide: hide, Layer: layer, W: w, H: h, Width: w, Height: h}, pixels))
			return pixels
		}
		highlight := func(y float64) []byte {
			layer, err := appearance.Layer(box.Crop, []doc.Annot{{
				Kind: doc.Highlight, Color: "#00ff00", Quads: [][8]float64{{60, y + 20, 300, y + 20, 60, y, 300, y}},
			}})
			require.NoError(t, err)
			return layer
		}
		plain := draw(nil, nil)
		annots, err := d.Annots(0)
		require.NoError(t, err)
		first := highlight(750)
		dressed := draw([]int{0, 3}, first)
		assert.Greater(t, largestDifference(plain, dressed), 100)
		assert.Zero(t, largestDifference(plain, draw(nil, nil)))
		for i := range 2 * maxLayers {
			assert.NotZero(t, largestDifference(plain, draw(nil, highlight(100+float64(i)*30))))
		}
		assert.Zero(t, largestDifference(dressed, draw([]int{0, 3}, first)), "also after others took its place")
		assert.Zero(t, largestDifference(plain, draw([]int{99}, nil)), "an index the page doesn't have")
		assert.Zero(t, largestDifference(plain, draw(nil, nil)))
		again, err := d.Annots(0)
		require.NoError(t, err)
		assert.Equal(t, annots, again)

		// Each comes right after a tile that hides annotations and has a layer.
		for name, use := range map[string]func(Doc) (any, error){
			"annotations": func(d Doc) (any, error) { return d.Annots(0) },
			"links":       func(d Doc) (any, error) { return d.Links(0) },
			"text":        func(d Doc) (any, error) { return d.Text(0) },
			"box":         func(d Doc) (any, error) { return d.Box(0) },
		} {
			var want any
			require.NoError(t, e.With(t.Context(), openFixture(t, pdftest.Annotations()), Interactive, func(fresh Doc) error {
				want, err = use(fresh)
				return err
			}))
			assert.Zero(t, largestDifference(dressed, draw([]int{0, 3}, first)), name)
			got, err := use(d)
			require.NoError(t, err)
			assert.Equal(t, want, got, name)
		}
		for name, other := range map[string]RenderRequest{
			"without the layer": {Hide: []int{0, 3}}, "with another layer": {Hide: []int{0, 3}, Layer: highlight(100)},
			"without hiding": {Layer: first}, "hiding less": {Hide: []int{0}, Layer: first},
		} {
			assert.Zero(t, largestDifference(dressed, draw([]int{0, 3}, first)), name)
			assert.NotZero(t, largestDifference(dressed, draw(other.Hide, other.Layer)), name)
		}
		assert.Zero(t, largestDifference(dressed, draw([]int{0, 3}, first)))
		assert.Zero(t, largestDifference(dressed, draw([]int{0, 3}, first)), "a second tile")

		bad := RenderRequest{Layer: []byte("%PDF-1.7 broken"), W: 10, H: 10, Width: 10, Height: 10}
		assert.Error(t, d.Render(bad, make([]byte, 400)))
		assert.Zero(t, largestDifference(plain, draw(nil, nil)))
		return nil
	}))
}

// Both pages have the same list of annotations, and that names one of them twice.
func TestALayerStaysOnItsPageWhenPagesShareTheirAnnotations(t *testing.T) {
	const page = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 400]/Annots 5 0 R/Resources<<>>"
	file := pdfFile(
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]>>",
		page+">>", page+"/Contents 8 0 R>>",
		"[6 0 R 6 0 R]",
		"<</Type/Annot/Subtype/Stamp/F 4/Rect[100 100 200 200]/AP<</N 7 0 R>>>>",
		pdfStream("/Type/XObject/Subtype/Form/BBox[0 0 100 100]/Resources<<>>", "0.5 0.8 1 rg 0 0 100 100 re f"),
		pdfStream("", "0 1 0 rg 300 300 50 50 re f"),
	)
	layer, err := appearance.Layer([4]float64{0, 0, 400, 400}, []doc.Annot{
		{Kind: doc.Ink, Color: "#ff0000", Width: 10, Strokes: [][]float64{{210, 180, 290, 180}}},
	})
	require.NoError(t, err)
	require.NoError(t, startEngine(t).With(t.Context(), openFixture(t, file), Interactive, func(d Doc) error {
		draw := func(r RenderRequest) []byte {
			r.W, r.H, r.Width, r.Height = 400, 400, 400, 400
			pixels := make([]byte, 400*400*4)
			require.NoError(t, d.Render(r, pixels))
			return pixels
		}
		first, second := draw(RenderRequest{}), draw(RenderRequest{Page: 1})
		assert.False(t, blank(first))
		dressed := draw(RenderRequest{Hide: []int{0, 1}, Layer: layer})
		assert.NotZero(t, largestDifference(first, dressed))
		assert.NotZero(t, largestDifference(dressed, draw(RenderRequest{Page: 1, Hide: []int{0, 1}, Layer: layer})))
		assert.Zero(t, largestDifference(dressed, draw(RenderRequest{Hide: []int{0, 1}, Layer: layer})))
		assert.Zero(t, largestDifference(second, draw(RenderRequest{Page: 1})), "the other page")
		assert.Zero(t, largestDifference(first, draw(RenderRequest{})), "the page itself")
		return nil
	}))
}

func TestClosingAPageWithALayerLeavesNothingBehind(t *testing.T) {
	rt, err := startPDFium(compiled, sharedMemory)
	require.NoError(t, err)
	defer rt.close()
	inst, err := rt.start()
	require.NoError(t, err)
	layer, err := appearance.Layer([4]float64{0, 0, 400, 400}, []doc.Annot{
		{Kind: doc.Ink, Color: "#ff0000", Width: 10, Strokes: [][]float64{{110, 180, 190, 180}}},
	})
	require.NoError(t, err)
	open := func() document {
		d, err := inst.open(openFixture(t, opaque("")))
		require.NoError(t, err)
		return d
	}
	draw := func(d document, r RenderRequest) []byte {
		r.W, r.H, r.Width, r.Height = 400, 400, 400, 400
		pixels, _, err := d.draw(r, never)
		require.NoError(t, err)
		return bytes.Clone(pixels)
	}
	first, second := open(), open()
	plain := draw(first, RenderRequest{})
	dressed := draw(first, RenderRequest{Hide: []int{0}, Layer: layer})
	assert.NotZero(t, largestDifference(plain, dressed))
	first.(*pdfiumDoc).unload(0) // as when memory runs short
	assert.Zero(t, largestDifference(plain, draw(first, RenderRequest{})), "loaded again")

	assert.Zero(t, largestDifference(dressed, draw(first, RenderRequest{Hide: []int{0}, Layer: layer})))
	first.close()
	assert.False(t, inst.broken())
	assert.Zero(t, largestDifference(plain, draw(second, RenderRequest{})), "the worker still draws as before")
}

func opaque(attributes string) []byte {
	return pdfFile(
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 400]"+attributes+"/Annots[4 0 R]/Resources<<>>>>",
		"<</Type/Annot/Subtype/Stamp/F 4/Rect[100 100 200 200]/AP<</N 5 0 R>>>>",
		pdfStream("/Type/XObject/Subtype/Form/BBox[0 0 100 100]/Resources<<>>", "0.5 0.8 1 rg 0 0 100 100 re f"),
	)
}

func pdfStream(entries, data string) string {
	return fmt.Sprintf("<<%s/Length %d>>\nstream\n%s\nendstream", entries, len(data), data)
}

// The first object is the catalog.
func pdfFile(objects ...string) []byte {
	var file bytes.Buffer
	file.WriteString("%PDF-1.7\n")
	offsets := []int{}
	for i, object := range objects {
		offsets = append(offsets, file.Len())
		fmt.Fprintf(&file, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	start := file.Len()
	fmt.Fprintf(&file, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&file, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&file, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, start)
	return file.Bytes()
}

func TestALayerLiesOverTheAnnotationsOfTheFile(t *testing.T) {
	e := startEngine(t)
	for _, attributes := range []string{"", "/Rotate 90", "/Rotate 180", "/Rotate 270/CropBox[50 60 350 380]"} {
		require.NoError(t, e.With(t.Context(), openFixture(t, opaque(attributes)), Interactive, func(d Doc) error {
			box, err := d.Box(0)
			require.NoError(t, err)
			layer, err := appearance.Layer(box.Crop, []doc.Annot{
				{Kind: doc.Ink, Color: "#ff0000", Width: 10, Strokes: [][]float64{{110, 180, 190, 180}}},
				{Kind: doc.Highlight, Color: "#ffff00", Quads: [][8]float64{{110, 150, 190, 150, 110, 120, 190, 120}}},
			})
			require.NoError(t, err)
			w, h := int(box.Width), int(box.Height)
			pixels := make([]byte, w*h*4)
			require.NoError(t, d.Render(RenderRequest{Layer: layer, W: w, H: h, Width: w, Height: h}, pixels))
			at := func(ux, uy float64) [3]byte {
				x, y := doc.Geometry{Crop: box.Crop, Rotation: box.Rotation}.ToPage(ux, uy)
				i := (int(y)*w + int(x)) * 4
				return [3]byte{pixels[i+2], pixels[i+1], pixels[i]}
			}
			assert.Equal(t, [3]byte{255, 0, 0}, at(150, 180), "ink %s", attributes)
			assert.Equal(t, [3]byte{128, 204, 255}, at(105, 105), "stamp %s", attributes)
			marked := at(150, 135)
			assert.InDelta(t, 128, marked[0], 2, "Multiply keeps the red of the stamp")
			assert.Less(t, marked[2], byte(140), "highlight %s", attributes)
			return nil
		}))
	}
}

func never() bool { return false }

// blended fills the whole page many times, about 1.5 ms each at 595 by 842.
func blended(fills int) []byte {
	return onePage("/MediaBox[0 0 595 842]/Resources<</ExtGState<</G<</ca 0.01>>>>>>", "",
		"/G gs "+strings.Repeat("0 0 595 842 re f ", fills))
}

// The further objects are numbered from 5 on.
func onePage(attributes, contentEntries, content string, more ...string) []byte {
	return pdfFile(append([]string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/Contents 4 0 R" + attributes + ">>",
		pdfStream(contentEntries, content),
	}, more...)...)
}

// onCheckpoint calls do at every checkpoint PDFium reaches, with the number of those so far. A checkpoint is where
// Go can stop a long call, for example for a garbage collection, and where an interrupted call ends. Their number
// depends on the file alone. The returned function ends the counting and has to run before the instance closes.
func onCheckpoint(t *testing.T, inst instance, do func(n int)) (end func()) {
	t.Helper()
	in := inst.(*pdfiumInstance).in
	n := 0
	// Every checkpoint asks this function for the time.
	_, err := in.FSDK_SetTimeFunction(&requests.FSDK_SetTimeFunction{Function: func() int64 {
		n++
		do(n)
		return 0
	}})
	require.NoError(t, err)
	return func() { _, _ = in.FSDK_SetTimeFunction(&requests.FSDK_SetTimeFunction{}) }
}

func TestASlowPageStopsWhenToldAndFreezesNothing(t *testing.T) {
	rt, err := startPDFium(compiled, sharedMemory)
	require.NoError(t, err)
	defer rt.close()
	inst, err := rt.start()
	require.NoError(t, err)
	open := func(data []byte) document {
		d, err := inst.open(openFixture(t, data))
		require.NoError(t, err)
		return d
	}
	healthy, slow := open(pdftest.Mixed()), open(blended(3000))
	request := RenderRequest{W: 595, H: 842, Width: 595, Height: 842}
	picture := func() []byte {
		pixels, _, err := healthy.draw(request, never)
		require.NoError(t, err)
		return bytes.Clone(pixels)
	}
	before := picture()

	// Counted and not timed, because how long the drawing goes on between two questions depends on the machine.
	const enough = 5
	asked, checkpoints := 0, 0
	end := onCheckpoint(t, inst, func(n int) { checkpoints = n })
	_, _, err = slow.draw(request, func() bool {
		asked++
		return asked >= enough
	})
	end()
	assert.Equal(t, CodeTimeout, CodeOf(err))
	assert.Equal(t, enough, asked, "it asks at least every 600 fills, and stops at the first yes")
	assert.Greater(t, checkpoints, 100_000, "Go could not stop the drawing often enough, so it would freeze the app")

	assert.False(t, inst.broken())
	assert.True(t, bytes.Equal(before, picture()), "the worker still draws as before")
}
