package appearance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

// The black areas are below all annotations, of which the first is at the bottom. The same input always gives the same
// bytes.
//
// PDFium's FPDF_NewXObjectFromPage moves the lower left corner of the crop box to 0, 0, so the object made from the
// layer has to be moved back by crop[0], crop[1].
func Layer(crop [4]float64, annots []doc.Annot, black ...[4]float64) ([]byte, error) {
	return LayerWithin(context.Background(), math.MaxInt, crop, annots, black...)
}

var ErrTooLarge = errors.New("the annotations take too much space to draw")

// LayerWithin is Layer that ends with ctx, or once the annotations take more than so many bytes. Thousands of them can
// take long to lay out.
func LayerWithin(ctx context.Context, most int, crop [4]float64, annots []doc.Annot, black ...[4]float64) ([]byte, error) {
	return layerWithin(ctx, most, crop, annots, nil, black)
}

// LayerRedacted is LayerWithin for a redacted page. Where a black box is shorter than its area, the rest gets the color
// of the page, over the old content that it hides.
func LayerRedacted(ctx context.Context, most int, crop [4]float64, annots []doc.Annot, redacted *doc.Redacted) ([]byte, error) {
	return layerWithin(ctx, most, crop, annots, redacted.Fills(), redacted.Black())
}

func layerWithin(
	ctx context.Context, most int, crop [4]float64, annots []doc.Annot, fills []doc.Painted, black [][4]float64,
) ([]byte, error) {
	if !writable(crop[:]) {
		return nil, errNumber
	}
	f := &file{}
	catalog, tree, page := f.reserve(), f.reserve(), f.reserve()
	decoded := pictures{}
	var names, content strings.Builder
	for _, fill := range fills {
		if !writable(fill.Area[:]) || fill.Fill == nil {
			return nil, errNumber
		}
		var color [3]float64
		for i, c := range fill.Fill {
			color[i] = float64(c) / 255
		}
		a := fill.Area
		fmt.Fprintf(&content, "q %s rg %s re f Q\n", strings.Trim(numbers(color[:]), "[]"),
			strings.Trim(numbers([]float64{a[0], a[1], a[2] - a[0], a[3] - a[1]}), "[]"))
	}
	for i, area := range black {
		if !writable(area[:]) {
			return nil, errNumber
		}
		box := string(appendNumber(nil, area[0])) + " " + string(appendNumber(nil, area[1])) + " " +
			string(appendNumber(nil, area[2]-area[0])) + " " + string(appendNumber(nil, area[3]-area[1]))
		fmt.Fprintf(&content, "%s re\n", box)
		if i == len(black)-1 {
			content.WriteString("f\n")
		}
	}
	for i := range annots {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		form, err := build(&annots[i], decoded)
		if err != nil {
			return nil, fmt.Errorf("draw %s: %w", annots[i].ID, err)
		}
		if most -= len(form.Content); most < 0 {
			return nil, ErrTooLarge
		}
		fmt.Fprintf(&names, "/F%d %d 0 R", i, f.addForm(&form))
		fmt.Fprintf(&content, "/F%d Do\n", i)
	}
	f.set(catalog, fmt.Sprintf("<</Type/Catalog/Pages %d 0 R>>", tree))
	f.set(tree, fmt.Sprintf("<</Type/Pages/Count 1/Kids[%d 0 R]>>", page))
	f.set(page, fmt.Sprintf("<</Type/Page/Parent %d 0 R/MediaBox%s/Resources<</XObject<<%s>>>>/Contents %d 0 R>>",
		tree, numbers(crop[:]), names.String(), f.addStream("", []byte(content.String()))))
	return f.bytes(catalog), nil
}

// Nothing is compressed, since it is only read once, from memory.
type file struct {
	objects  [][]byte
	pictures map[*Picture]int
}

func (f *file) add(object string) int {
	f.objects = append(f.objects, []byte(object))
	return len(f.objects)
}

func (f *file) reserve() int { return f.add("") }

func (f *file) set(number int, object string) { f.objects[number-1] = []byte(object) }

func (f *file) addStream(entries string, data []byte) int {
	object := fmt.Appendf(make([]byte, 0, len(entries)+len(data)+64), "<<%s/Length %d>>\nstream\n", entries, len(data))
	f.objects = append(f.objects, append(append(object, data...), "\nendstream"...))
	return len(f.objects)
}

func (f *file) addForm(form *Form) int {
	var resources strings.Builder
	if form.Blend != "" {
		fmt.Fprintf(&resources, "/ExtGState<</%s<</BM/%s/ca %s>>>>", form.Blend, form.Blend, appendNumber(nil, form.Opacity))
	}
	if len(form.Pictures) > 0 {
		resources.WriteString("/XObject<<")
		for i, picture := range form.Pictures {
			fmt.Fprintf(&resources, "/%s %d 0 R", PictureName(i), f.addPicture(picture))
		}
		resources.WriteString(">>")
	}
	return f.addStream(fmt.Sprintf("/Type/XObject/Subtype/Form/BBox%s/Resources<<%s>>", numbers(form.BBox[:]), resources.String()), form.Content)
}

func (f *file) addPicture(p *Picture) int {
	if number, ok := f.pictures[p]; ok {
		return number
	}
	entries := fmt.Sprintf("/Type/XObject/Subtype/Image/Width %d/Height %d/BitsPerComponent 8", p.Width, p.Height)
	mask := f.addStream(entries+"/ColorSpace/DeviceGray", p.Alpha)
	number := f.addStream(fmt.Sprintf("%s/ColorSpace/DeviceRGB/SMask %d 0 R", entries, mask), p.RGB)
	if f.pictures == nil {
		f.pictures = map[*Picture]int{}
	}
	f.pictures[p] = number
	return number
}

func (f *file) bytes(catalog int) []byte {
	size := 256
	for _, object := range f.objects {
		size += len(object) + 48
	}
	out := bytes.NewBuffer(make([]byte, 0, size))
	out.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(f.objects))
	for i, object := range f.objects {
		offsets[i] = out.Len()
		fmt.Fprintf(out, "%d 0 obj\n", i+1)
		out.Write(object)
		out.WriteString("\nendobj\n")
	}
	start := out.Len()
	fmt.Fprintf(out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, offset := range offsets {
		fmt.Fprintf(out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(out, "trailer\n<</Size %d/Root %d 0 R>>\nstartxref\n%s\n%%%%EOF\n", len(offsets)+1, catalog, strconv.Itoa(start))
	return out.Bytes()
}

func numbers(list []float64) string {
	out := []byte{'['}
	for i, n := range list {
		if i > 0 {
			out = append(out, ' ')
		}
		out = appendNumber(out, n)
	}
	return string(append(out, ']'))
}
