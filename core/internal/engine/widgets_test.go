package engine

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/appearance"
	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// One top test, so that PDFium is compiled and started once for all of these.
func TestFormFields(t *testing.T) {
	cache := pdftest.CompileCache(t.TempDir())
	e := New(cache)
	t.Cleanup(func() { assert.NoError(t, e.Close()) })
	use := func(t *testing.T, src *Source, fn func(Doc)) {
		t.Helper()
		// Only assert inside: a failed require would leave the engine waiting.
		require.NoError(t, e.With(context.Background(), src, Interactive, func(d Doc) error {
			fn(d)
			return nil
		}))
	}

	t.Run("filled fields are on the page, and fields that aren't for the screen are not", func(t *testing.T) {
		use(t, formSource(t, pdftest.Form()), func(d Doc) {
			pages := []formPicture{drawForm(t, d, RenderRequest{Page: 0}), drawForm(t, d, RenderRequest{Page: 1}), drawForm(t, d, RenderRequest{Page: 2})}
			for _, look := range pdftest.FormLooks() {
				assert.Equal(t, look.Color, pages[look.Page].at(look), look.Name)
			}
			for _, look := range pdftest.FormUnseen() {
				assert.Equal(t, paper, pages[look.Page].at(look), look.Name)
			}
		})
	})

	t.Run("fields without a look get one", func(t *testing.T) {
		use(t, formSource(t, pdftest.BareForm()), func(d Doc) {
			for _, look := range pdftest.FormLooks() {
				page := drawForm(t, d, RenderRequest{Page: look.Page})
				switch look.Name {
				case "text", "drop-down", "list", "turned", "cropped":
					assert.True(t, page.marked(look), "%s is empty", look.Name)
				default:
					assert.Equal(t, look.Color, page.at(look), look.Name)
				}
			}
		})
	})

	t.Run("later tiles and drawings after other pages are the same", func(t *testing.T) {
		for _, data := range [][]byte{pdftest.Form(), pdftest.BareForm()} {
			use(t, formSource(t, data), func(d Doc) {
				first := drawForm(t, d, RenderRequest{Page: 0})
				assert.Equal(t, pdftest.FormLooks()[1].Color, first.at(pdftest.FormLooks()[1]))
				assert.Equal(t, first, drawForm(t, d, RenderRequest{Page: 0}), "a second time")
				tile := drawForm(t, d, RenderRequest{Page: 0, X: 40, Y: 100, Width: 300, Height: 200})
				for row := range 200 {
					part := first.pixels[((100+row)*first.width+40)*4:][:300*4]
					require.LessOrEqual(t, formDifference(part, tile.pixels[row*300*4:][:300*4]), 2, "row %d", row)
				}
				drawForm(t, d, RenderRequest{Page: 1})
				_, err := d.Text(2)
				assert.NoError(t, err)
				assert.Equal(t, first, drawForm(t, d, RenderRequest{Page: 0}), "after other pages")
			})
		}
	})

	t.Run("a hidden field is left out, and a layer lies on top", func(t *testing.T) {
		src := formSource(t, pdftest.Form())
		use(t, src, func(d Doc) {
			looks := pdftest.FormLooks()
			annots, err := d.Annots(0)
			assert.NoError(t, err)
			var hide []int
			for _, annot := range annots {
				if annot.Rect == looks[0].Rect {
					hide = append(hide, annot.Index)
				}
			}
			assert.Len(t, hide, 1)
			box, err := d.Box(0)
			assert.NoError(t, err)
			layer, err := appearance.Layer(box.Crop, []doc.Annot{
				{Kind: doc.Ink, Color: "#000000", Width: 14, Strokes: [][]float64{{60, 670, 80, 670}}},
			})
			assert.NoError(t, err)

			plain := drawForm(t, d, RenderRequest{})
			assert.Equal(t, looks[0].Color, plain.at(looks[0]))
			hidden := drawForm(t, d, RenderRequest{Hide: hide, Layer: layer})
			assert.Equal(t, paper, hidden.at(looks[0]))
			assert.Equal(t, [3]byte{}, hidden.at(looks[1]), "the layer is under the field")
			assert.Equal(t, looks[2].Color, hidden.at(looks[2]))
			assert.Equal(t, plain, drawForm(t, d, RenderRequest{}))

			bad := RenderRequest{Layer: []byte("%PDF-1.7 broken"), W: 10, H: 10, Width: 10, Height: 10}
			assert.Error(t, d.Render(bad, make([]byte, 400)))
			assert.Equal(t, plain, drawForm(t, d, RenderRequest{}), "after a drawing that failed")
		})
	})

	t.Run("drawing changes neither the annotations nor what is assembled", func(t *testing.T) {
		src := formSource(t, pdftest.Form())
		assembled := func() *Source {
			var out bytes.Buffer
			require.NoError(t, e.Assemble(context.Background(), Assembly{
				Base: src, Pages: []AssemblyPage{{Source: src, Index: 0}, {Source: src, Index: 1}, {Source: src, Index: 2}},
			}, &out))
			return formSource(t, out.Bytes())
		}
		var before []RawAnnot
		use(t, formSource(t, pdftest.Form()), func(d Doc) {
			var err error
			before, err = d.Annots(0)
			assert.NoError(t, err)
		})
		use(t, src, func(d Doc) {
			assert.Equal(t, pdftest.FormLooks()[0].Color, drawForm(t, d, RenderRequest{}).at(pdftest.FormLooks()[0]))
			after, err := d.Annots(0)
			assert.NoError(t, err)
			assert.Equal(t, before, after)
		})
		var saved []RawAnnot
		use(t, assembled(), func(d Doc) {
			var err error
			saved, err = d.Annots(0)
			assert.NoError(t, err)
			assert.Equal(t, pdftest.FormLooks()[0].Color, drawForm(t, d, RenderRequest{}).at(pdftest.FormLooks()[0]))
		})
		assert.Equal(t, before, saved)
		for _, annot := range saved[1:] {
			assert.Equal(t, "Widget", annot.Subtype)
		}
	})

	t.Run("pages that list the same fields both show them", func(t *testing.T) {
		const page = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 400]/Annots 5 0 R/Resources<<>>>>"
		file := formFile(
			"<</Type/Catalog/Pages 2 0 R>>",
			"<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]>>",
			page, page,
			"[6 0 R 6 0 R]",
			"<</Type/Annot/Subtype/Widget/FT/Tx/F 4/Rect[100 100 200 200]/AP<</N 7 0 R>>>>",
			"<</Type/XObject/Subtype/Form/BBox[0 0 100 100]/Resources<<>>/Length 26>>\nstream\n1 0 0 rg 0 0 100 100 re f\nendstream",
		)
		use(t, formSource(t, file), func(d Doc) {
			middle := pdftest.Look{Rect: [4]float64{100, 100, 200, 200}}
			draw := func(index int) {
				r := RenderRequest{Page: index, W: 400, H: 400, Width: 400, Height: 400}
				assert.Equal(t, [3]byte{255, 0, 0}, drawForm(t, d, r).at(middle), "page %d", index)
			}
			draw(0)
			// Page 2 was never drawn here, and names what page 1 was drawn with.
			annots, err := d.Annots(1)
			assert.NoError(t, err)
			if assert.Len(t, annots, 2) {
				assert.Equal(t, "Widget", annots[0].Subtype)
			}
			draw(1)
			draw(0)
		})
	})

	t.Run("thousands of fields are all drawn", func(t *testing.T) {
		use(t, formSource(t, pdftest.ManyFields(5000)), func(d Doc) {
			page := drawForm(t, d, RenderRequest{})
			for _, i := range []int{0, 2500, 4999} {
				x, y := float64(10+i%100*5), float64(820-i/100*5)
				assert.Equal(t, [3]byte{255, 0, 0}, page.at(pdftest.Look{Rect: [4]float64{x, y, x + 4, y + 4}}), "field %d", i)
			}
		})
	})

	t.Run("a drawing that is cut off leaves nothing behind", func(t *testing.T) {
		rt, err := startPDFium(cache, sharedMemory)
		require.NoError(t, err)
		defer rt.close()
		inst, err := rt.start()
		require.NoError(t, err)
		for _, data := range [][]byte{pdftest.ManyFields(2000), pdftest.BareForm()} {
			opened, err := inst.open(formSource(t, data))
			require.NoError(t, err)
			whole := RenderRequest{W: 595, H: 842, Width: 595, Height: 842}
			_, _, err = opened.draw(whole, func() bool { return true })
			assert.Equal(t, CodeTimeout, CodeOf(err))
			pixels, _, err := opened.draw(whole, func() bool { return false })
			require.NoError(t, err)
			got := bytes.Clone(pixels)

			fresh, err := inst.open(formSource(t, data))
			require.NoError(t, err)
			want, _, err := fresh.draw(whole, func() bool { return false })
			require.NoError(t, err)
			assert.Zero(t, formDifference(want, got))
			x, y := 11, 842-822 // the first of the many fields, and blank paper in the other file
			if len(data) < 100_000 {
				x, y = 70, 842-670 // the ticked box
			}
			assert.NotEqual(t, paper, formPicture{got, 595, 842}.pixel(x, y))
			opened.close()
			fresh.close()
		}
	})
}

var paper = [3]byte{255, 255, 255}

type formPicture struct {
	pixels        []byte
	width, height int
}

// Without a size the page is drawn whole, at one pixel per point.
func drawForm(t *testing.T, d Doc, r RenderRequest) formPicture {
	t.Helper()
	if r.W == 0 {
		box, err := d.Box(r.Page)
		assert.NoError(t, err)
		r.W, r.H = int(box.Width), int(box.Height)
		if r.Width == 0 {
			r.Width, r.Height = r.W, r.H
		}
	}
	pixels := make([]byte, r.Width*r.Height*4)
	assert.NoError(t, d.Render(r, pixels))
	for i := 3; i < len(pixels); i += 4 {
		pixels[i] = 0 // undefined
	}
	return formPicture{pixels, r.Width, r.Height}
}

// pixel is red, green and blue.
func (p formPicture) pixel(x, y int) [3]byte {
	at := (y*p.width + x) * 4
	return [3]byte{p.pixels[at+2], p.pixels[at+1], p.pixels[at]}
}

// onScreen is the look's place in a picture of Form's pages at one pixel per point: left, top, right, bottom.
func (p formPicture) onScreen(look pdftest.Look) (int, int, int, int) {
	r := look.Rect
	switch look.Page {
	case 1: // turned by 90
		return int(r[1]), int(r[0]), int(r[3]), int(r[2])
	case 2: // crop box 60 80 500 700
		return int(r[0]) - 60, 700 - int(r[3]), int(r[2]) - 60, 700 - int(r[1])
	}
	return int(r[0]), p.height - int(r[3]), int(r[2]), p.height - int(r[1])
}

func (p formPicture) at(look pdftest.Look) [3]byte {
	left, top, right, bottom := p.onScreen(look)
	return p.pixel((left+right)/2, (top+bottom)/2)
}

// marked says whether anything is drawn in the look's place.
func (p formPicture) marked(look pdftest.Look) bool {
	left, top, right, bottom := p.onScreen(look)
	for y := top; y < bottom; y++ {
		for x := left; x < right; x++ {
			if p.pixel(x, y) != paper {
				return true
			}
		}
	}
	return false
}

// The fourth byte says nothing.
func formDifference(a, b []byte) int {
	largest := 0
	for i := range a {
		if i%4 != 3 {
			largest = max(largest, int(a[i])-int(b[i]), int(b[i])-int(a[i]))
		}
	}
	return largest
}

func formSource(t *testing.T, data []byte) *Source {
	t.Helper()
	src, err := NewSource(bytes.NewReader(data), int64(len(data)), "")
	require.NoError(t, err)
	return src
}

// The first object is the catalog.
func formFile(objects ...string) []byte {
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
