package pdfwrite

import (
	"context"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Marks returns the areas of marks for redaction, which PDFium doesn't read, by the places of the page and of the
// annotation. An area is left, bottom, right, top. A mark that isn't in the result has only its rectangle.
func Marks(ctx context.Context, data source, password string) (map[int]map[int][][4]float64, error) {
	return alone(ctx, func(ctx context.Context) (map[int]map[int][][4]float64, error) {
		f, err := read(ctx, data, password, model.LISTINFO)
		if err != nil {
			return nil, err
		}
		marks := map[int]map[int][][4]float64{}
		for page := range f.pages {
			_, list, err := f.annots(page)
			if err != nil {
				return nil, err
			}
			for i, o := range list {
				annot, err := f.annotation(o)
				if err != nil {
					return nil, err
				}
				if annot["Subtype"] != types.Name("Redact") {
					continue
				}
				areas, err := f.quadBoxes(annot["QuadPoints"])
				if err != nil {
					return nil, err
				}
				if len(areas) > 0 {
					if marks[page] == nil {
						marks[page] = map[int][][4]float64{}
					}
					marks[page][i] = areas
				}
			}
		}
		return marks, nil
	})
}

// quadBoxes returns nothing when only a part of the list can be read.
func (f *file) quadBoxes(o types.Object) (boxes [][4]float64, err error) {
	list, err := lenient[types.Array](f, o)
	if err != nil || len(list)%8 != 0 {
		return nil, err
	}
	if err := f.spend(len(list)); err != nil {
		return nil, err
	}
	for ; len(list) > 0; list = list[8:] {
		var points [8]float64
		for i := range points {
			n, err := f.Dereference(list[i])
			if err != nil {
				return nil, err
			}
			switch n := n.(type) {
			case types.Integer:
				points[i] = float64(n)
			case types.Float:
				points[i] = float64(n)
			default:
				return nil, nil
			}
		}
		box := [4]float64{points[0], points[1], points[0], points[1]}
		for i := 2; i < len(points); i += 2 {
			box[0], box[1] = min(box[0], points[i]), min(box[1], points[i+1])
			box[2], box[3] = max(box[2], points[i]), max(box[3], points[i+1])
		}
		boxes = append(boxes, box)
	}
	return boxes, nil
}
