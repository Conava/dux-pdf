package engine

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// One top test, so that PDFium is compiled and started once for all of these.
func TestPrint(t *testing.T) {
	cache := pdftest.CompileCache(t.TempDir())
	e := New(cache)
	t.Cleanup(func() { assert.NoError(t, e.Close()) })

	printed := func(t *testing.T, data []byte, sheet Sheet) *Source {
		t.Helper()
		var out bytes.Buffer
		require.NoError(t, e.Print(context.Background(), formSource(t, data), sheet, &out))
		return formSource(t, out.Bytes())
	}
	// Each page at one pixel per point, and its size.
	pictures := func(t *testing.T, src *Source) (all []formPicture) {
		t.Helper()
		require.NoError(t, e.With(context.Background(), src, Interactive, func(d Doc) error {
			boxes, err := d.Pages()
			if !assert.NoError(t, err) {
				return nil
			}
			for i := range boxes {
				all = append(all, drawForm(t, d, RenderRequest{Page: i}))
			}
			return nil
		}))
		return all
	}
	annots := func(t *testing.T, src *Source) (count int) {
		t.Helper()
		require.NoError(t, e.With(context.Background(), src, Interactive, func(d Doc) error {
			boxes, err := d.Pages()
			if !assert.NoError(t, err) {
				return nil
			}
			for i := range boxes {
				found, err := d.Annots(i)
				assert.NoError(t, err)
				count += len(found)
			}
			return nil
		}))
		return count
	}
	all := func(count int) []int {
		pages := make([]int, count)
		for i := range pages {
			pages[i] = i
		}
		return pages
	}

	t.Run("printed pages look like the pages on screen, and keep no annotations", func(t *testing.T) {
		for name, data := range map[string][]byte{
			"fields":                pdftest.Form(),
			"fields without a look": pdftest.BareForm(),
			"annotations":           pdftest.Annotations(),
			"turned and cropped":    pdftest.Mixed(),
			"turned, cropped, marked": formFile(
				"<</Type/Catalog/Pages 2 0 R>>",
				"<</Type/Pages/Count 1/Kids[3 0 R]>>",
				"<</Type/Page/Parent 2 0 R/MediaBox[0 0 700 900]/CropBox[60 80 500 700]/Rotate 270/Resources<<>>/Annots[4 0 R 5 0 R 6 0 R]/Contents 8 0 R>>",
				"<</Type/Annot/Subtype/Highlight/F 4/Rect[100 500 300 530]/QuadPoints[100 530 300 530 100 500 300 500]/C[1 0.85 0.2]>>",
				"<</Type/Annot/Subtype/Widget/FT/Tx/F 4/Rect[100 300 300 340]/AP<</N 7 0 R>>>>",
				"<</Type/Annot/Subtype/Square/F 4/Rect[300 100 360 200]/C[0 0.3 0.8]/BS<</W 4>>>>",
				pdfStream("/Type/XObject/Subtype/Form/BBox[0 0 200 40]/Resources<<>>", "1 0 0 rg 0 0 120 40 re f"),
				pdfStream("", "0 0.5 0 rg 80 100 30 60 re f"),
			),
		} {
			t.Run(name, func(t *testing.T) {
				var count int
				require.NoError(t, e.With(context.Background(), formSource(t, data), Interactive, func(d Doc) error {
					boxes, err := d.Pages()
					count = len(boxes)
					return err
				}))
				screen := pictures(t, formSource(t, data))
				out := printed(t, data, Sheet{Pages: all(count)})
				sheets := pictures(t, out)

				require.Len(t, sheets, len(screen))
				if strings.HasPrefix(name, "fields") {
					only := pdftest.FormUnseen()[1] // for print only
					assert.Equal(t, only.Color, sheets[0].at(only), only.Name)
					left, top, right, bottom := sheets[0].onScreen(only)
					for y := top - 1; y <= bottom; y++ {
						for x := left - 1; x <= right; x++ {
							at := (y*sheets[0].width + x) * 4
							copy(sheets[0].pixels[at:at+4], screen[0].pixels[at:at+4])
						}
					}
				}
				for i := range screen {
					require.Equal(t, screen[i].width, sheets[i].width, "page %d", i+1)
					require.Equal(t, screen[i].height, sheets[i].height, "page %d", i+1)
					assert.LessOrEqual(t, differing(screen[i], sheets[i]), len(screen[i].pixels)/4/2000, "page %d", i+1)
				}
				assert.Zero(t, annots(t, out))
			})
		}
	})

	t.Run("pages print in the order asked for, also more than once", func(t *testing.T) {
		out := printed(t, colored(4), Sheet{Pages: []int{2, 0, 2, 3, -1}})

		got := pictures(t, out)
		require.Len(t, got, 5)
		for i, want := range []int{2, 0, 2, 3} {
			assert.Equal(t, shade(want), got[i].pixel(300, 400), "sheet %d", i+1)
		}
		assert.Equal(t, paper, got[4].pixel(300, 400), "an empty place")
	})

	t.Run("several pages on a sheet lie in the order of the layout", func(t *testing.T) {
		// Each layout names the places of the first pages on paper with cols by rows of them.
		place := func(layout string, p, cols, rows int) (col, row int) {
			switch layout[:2] {
			case "lr", "rl":
				col, row = p%cols, p/cols
			default:
				col, row = p/rows, p%rows
			}
			if strings.Contains(layout, "rl") {
				col = cols - 1 - col
			}
			if strings.Contains(layout, "bt") {
				row = rows - 1 - row
			}
			return col, row
		}
		check := func(t *testing.T, got formPicture, layout string, cols, rows int, pages []int) {
			t.Helper()
			for p := range cols * rows {
				col, row := place(layout, p, cols, rows)
				x, y := (2*col+1)*got.width/cols/2, (2*row+1)*got.height/rows/2
				want := paper
				if p < len(pages) && pages[p] >= 0 {
					want = shade(pages[p])
				}
				assert.Equal(t, want, got.pixel(x, y), "%s: place %d", layout, p)
			}
		}
		data := colored(16)
		for per, grid := range map[int][4]int{2: {2, 1, 800, 600}, 4: {2, 2, 600, 800}, 6: {3, 2, 800, 600}, 9: {3, 3, 600, 800}, 16: {4, 4, 600, 800}} {
			t.Run(fmt.Sprint(per), func(t *testing.T) {
				pages := all(per + 1) // one more, so a second sheet with empty places
				if per >= 16 {
					pages = append(all(16), 5)
				}
				got := pictures(t, printed(t, data, Sheet{Pages: pages, PerSheet: per, Paper: [2]float64{600, 800}}))
				require.Len(t, got, 2)
				for i, sheet := range got {
					require.Equal(t, grid[2], sheet.width)
					require.Equal(t, grid[3], sheet.height)
					check(t, sheet, "lrtb", grid[0], grid[1], pages[i*per:min((i+1)*per, len(pages))])
				}
			})
		}
		for _, layout := range []string{"lrtb", "lrbt", "rltb", "rlbt", "tblr", "tbrl", "btlr", "btrl"} {
			t.Run(layout, func(t *testing.T) {
				pages := []int{0, 1, 2, 3, -1, 4, 5, 6}
				got := pictures(t, printed(t, data, Sheet{Pages: pages, PerSheet: 6, Layout: layout, Paper: [2]float64{600, 800}}))
				require.Len(t, got, 2)
				check(t, got[0], layout, 3, 2, pages[:6])
				check(t, got[1], layout, 3, 2, pages[6:])
			})
		}
	})

	t.Run("turned and cropped pages stay so on a sheet", func(t *testing.T) {
		data := pdftest.Mixed()
		screen := pictures(t, formSource(t, data))
		for _, index := range []int{4, 5, 6, 7, 8} { // turned by 90, 180 and 270, cropped, and both
			w, h := float64(screen[index].width), float64(screen[index].height)
			got := pictures(t, printed(t, data, Sheet{Pages: []int{index, index, index, index}, PerSheet: 4, Paper: [2]float64{2 * w, 2 * h}}))
			require.Len(t, got, 1)
			require.Equal(t, 2*screen[index].width, got[0].width)
			cell := formPicture{width: screen[index].width, height: screen[index].height}
			for y := range cell.height {
				at := y * got[0].width * 4
				cell.pixels = append(cell.pixels, got[0].pixels[at:at+cell.width*4]...)
			}
			assert.LessOrEqual(t, differing(screen[index], cell), cell.width*cell.height/500, "page %d", index+1)
		}
	})

	t.Run("without paper, sheets have the size of the first page", func(t *testing.T) {
		got := pictures(t, printed(t, colored(4), Sheet{Pages: all(4), PerSheet: 4}))
		require.Len(t, got, 1)
		assert.Equal(t, 600, got[0].width)
		assert.Equal(t, 800, got[0].height)
	})

	t.Run("scaling shrinks and grows around the middle and keeps the page size", func(t *testing.T) {
		// Red all over the media box, of which the crop box shows a part. In it a green square at the lower left.
		data := formFile(
			"<</Type/Catalog/Pages 2 0 R>>",
			"<</Type/Pages/Count 1/Kids[3 0 R]>>",
			"<</Type/Page/Parent 2 0 R/MediaBox[0 0 500 500]/CropBox[100 100 400 400]/Resources<<>>/Contents 4 0 R>>",
			pdfStream("", "1 0 0 rg 0 0 500 500 re f 0 1 0 rg 100 100 60 60 re f"),
		)
		red, green := [3]byte{255, 0, 0}, [3]byte{0, 255, 0}

		small := pictures(t, printed(t, data, Sheet{Pages: []int{0, 0}, Scale: 0.5}))
		require.Len(t, small, 2)
		for _, page := range small {
			require.Equal(t, 300, page.width)
			assert.Equal(t, red, page.pixel(150, 150))
			assert.Equal(t, green, page.pixel(90, 210))
			assert.Equal(t, paper, page.pixel(70, 150), "outside of the shrunk page")
			assert.Equal(t, paper, page.pixel(30, 270))
		}

		large := pictures(t, printed(t, data, Sheet{Pages: []int{0}, Scale: 2}))
		require.Len(t, large, 1)
		require.Equal(t, 300, large[0].width)
		assert.Equal(t, red, large[0].pixel(150, 150))
		assert.Equal(t, red, large[0].pixel(10, 290), "the square grew out of the page")
	})

	t.Run("pages that share their content are each scaled once", func(t *testing.T) {
		const page = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 400]/Resources<<>>/Contents 5 0 R>>"
		data := formFile(
			"<</Type/Catalog/Pages 2 0 R>>",
			"<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]>>",
			page, page,
			"[6 0 R]",
			pdfStream("", "1 0 0 rg 0 0 400 400 re f"),
		)

		got := pictures(t, printed(t, data, Sheet{Pages: []int{0, 1, 0}, Scale: 0.5}))

		require.Len(t, got, 3)
		for i, page := range got {
			assert.Equal(t, [3]byte{255, 0, 0}, page.pixel(120, 200), "page %d", i+1)
			assert.Equal(t, paper, page.pixel(80, 200), "page %d", i+1)
		}
	})

	t.Run("only what is meant for print is on the paper", func(t *testing.T) {
		square := func(flags, x int, more string) string {
			return fmt.Sprintf("<</Type/Annot/Subtype/Square/F %d/Rect[%d 100 %d 200]/AP<</N 4 0 R>>%s>>", flags, x, x+100, more)
		}
		data := formFile(
			"<</Type/Catalog/Pages 2 0 R>>",
			"<</Type/Pages/Count 1/Kids[3 0 R]>>",
			"<</Type/Page/Parent 2 0 R/MediaBox[0 0 800 300]/Resources<<>>/Annots[5 0 R 6 0 R 7 0 R 8 0 R 9 0 R 10 0 R]>>",
			pdfStream("/Type/XObject/Subtype/Form/BBox[0 0 100 100]/Resources<<>>", "1 0 0 rg 0 0 100 100 re f"),
			square(4, 0, ""),
			square(0, 100, ""),  // no print flag
			square(6, 200, ""),  // hidden
			square(36, 300, ""), // for print only
			strings.Replace(square(4, 400, "/Parent 5 0 R"), "/Square", "/Popup", 1),
			"<</Type/Annot/Subtype/Link/Rect[500 100 600 200]/A<</S/URI/URI(https://example.org)>>>>",
		)

		out := printed(t, data, Sheet{Pages: []int{0}})

		got := pictures(t, out)
		require.Len(t, got, 1)
		red := [3]byte{255, 0, 0}
		for x, want := range map[int][3]byte{50: red, 150: paper, 250: paper, 350: red, 450: paper, 550: paper} {
			assert.Equal(t, want, got[0].pixel(x, 150), "at %d", x)
		}
		assert.Zero(t, annots(t, out))
	})

	t.Run("a protected file prints as an open one", func(t *testing.T) {
		data := pdftest.Password() // encryption differs on every run
		src, err := NewSource(bytes.NewReader(data), int64(len(data)), pdftest.UserPassword)
		require.NoError(t, err)

		var out bytes.Buffer
		require.NoError(t, e.Print(context.Background(), src, Sheet{Pages: []int{0, 1}}, &out))

		assert.NotContains(t, out.String(), "/Encrypt")
		assert.Len(t, pictures(t, formSource(t, out.Bytes())), 2)
	})

	t.Run("what can't be printed is refused", func(t *testing.T) {
		src := formSource(t, colored(2))
		for name, refused := range map[string]struct {
			sheet Sheet
			code  string
		}{
			"no pages":         {Sheet{}, CodeDamaged},
			"a missing page":   {Sheet{Pages: []int{0, 2}}, CodeDamaged},
			"too many pages":   {Sheet{Pages: make([]int, maxPages+1)}, CodeTooMany},
			"five on a sheet":  {Sheet{Pages: []int{0}, PerSheet: 5}, CodeDamaged},
			"paper of no size": {Sheet{Pages: []int{0}, PerSheet: 2, Paper: [2]float64{-1, 10}}, CodeDamaged},
		} {
			var out bytes.Buffer
			err := e.Print(context.Background(), src, refused.sheet, &out)
			assert.Equal(t, refused.code, CodeOf(err), "%s: %v", name, err)
			assert.Zero(t, out.Len(), name)
		}
	})
}

// differing counts pixels that are clearly not the same.
func differing(a, b formPicture) (count int) {
	for i := 0; i < len(a.pixels); i += 4 {
		if formDifference(a.pixels[i:i+4], b.pixels[i:i+4]) > 32 {
			count++
		}
	}
	return count
}

// shade is the color of page i of colored.
func shade(i int) [3]byte {
	return [3]byte{byte(255 * (i % 2)), byte(51 * (i / 2 % 4)), byte(51 * (i / 8 % 4))}
}

// colored has pages of 600 by 800 points, each filled with its own color.
func colored(pages int) []byte {
	kids := []string{}
	objects := []string{"<</Type/Catalog/Pages 2 0 R>>", ""}
	for i := range pages {
		at := len(objects) + 1
		kids = append(kids, fmt.Sprintf("%d 0 R", at))
		c := shade(i)
		objects = append(objects,
			fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 600 800]/Resources<<>>/Contents %d 0 R>>", at+1),
			pdfStream("", fmt.Sprintf("%g %g %g rg 0 0 600 800 re f", float64(c[0])/255, float64(c[1])/255, float64(c[2])/255)))
	}
	objects[1] = fmt.Sprintf("<</Type/Pages/Count %d/Kids[%s]>>", pages, strings.Join(kids, " "))
	return formFile(objects...)
}
