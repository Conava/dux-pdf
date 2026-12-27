package pdfwrite

import (
	"context"
	"fmt"
	"math"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/Conava/dux-pdf/core/internal/engine"
)

// MaxCloud is the largest intensity of a cloudy border that is drawn. The specification suggests 0 to 2.
const MaxCloud = 2

const (
	maxEndingName = 64
	maxDashLength = 8 // entries of a pattern
)

// Boxes returns what PDFium can't read of the text boxes with a callout or a cloudy border, by the places of the page
// and of the annotation.
func Boxes(ctx context.Context, data source, password string) (map[int]map[int]engine.BoxEntries, error) {
	return alone(ctx, func(ctx context.Context) (map[int]map[int]engine.BoxEntries, error) {
		f, err := read(ctx, data, password, model.LISTINFO)
		if err != nil {
			return nil, err
		}
		boxes := map[int]map[int]engine.BoxEntries{}
		for page := range f.pages {
			_, list, err := f.annots(page)
			if err != nil {
				return nil, err
			}
			for i, o := range list {
				d, err := f.annotation(o)
				if err != nil {
					return nil, err
				}
				if d["Subtype"] != types.Name("FreeText") ||
					d["CL"] == nil && d["LE"] == nil && d["BE"] == nil && d[engine.PaddingKey] == nil {
					continue
				}
				entries, err := f.boxEntries(d)
				if err != nil {
					return nil, err
				}
				if boxes[page] == nil {
					boxes[page] = map[int]engine.BoxEntries{}
				}
				boxes[page][i] = entries
			}
		}
		return boxes, nil
	})
}

func (f *file) boxEntries(d types.Dict) (e engine.BoxEntries, err error) {
	var rect, insets, line, fill, interior, border, dash []float64
	for _, list := range []struct {
		from types.Object
		into *[]float64
		most int
	}{
		{d["Rect"], &rect, 4}, {d["RD"], &insets, 4}, {d["CL"], &line, 6}, {d["C"], &fill, 4}, {d["IC"], &interior, 4},
		{d["Border"], &border, 4},
	} {
		if *list.into, err = f.fewNumbers(list.from, list.most); err != nil {
			return e, err
		}
	}
	if len(rect) == 4 {
		e.Rect = [4]float64{min(rect[0], rect[2]), min(rect[1], rect[3]), max(rect[0], rect[2]), max(rect[1], rect[3])}
	}
	if len(insets) == 4 && min(insets[0], insets[1], insets[2], insets[3]) >= 0 {
		e.Insets = [4]float64(insets)
	}
	e.Line, e.Fill, e.EndingFill = engine.UsableLine(line), colorOf(fill), colorOf(interior)
	_, e.Drawn = d["AP"]
	e.Width = 1
	if len(border) >= 3 {
		e.Radius, e.Width = max(min(border[0], border[1]), 0), border[2]
	}
	style, err := lenient[types.Dict](f, d["BS"])
	if err != nil {
		return e, err
	}
	if style != nil {
		e.Width = 1
		if width, err := f.fewNumbers(types.Array{style["W"]}, 1); err != nil {
			return e, err
		} else if len(width) == 1 {
			e.Width = width[0]
		}
		kind, err := lenient[types.Name](f, style["S"])
		if err != nil {
			return e, err
		}
		if kind == "D" {
			if dash, err = f.fewNumbers(style["D"], maxDashLength); err != nil {
				return e, err
			}
			if dash == nil {
				dash = []float64{3}
			}
		}
	}
	e.Width = max(min(e.Width, 1e4), 0)
	e.Dash = engine.Dashes(dash)
	if e.Cloud, err = f.cloud(d); err != nil {
		return e, err
	}
	ending := d["LE"]
	if list, err := lenient[types.Array](f, ending); err != nil {
		return e, err
	} else if len(list) > 0 {
		ending = list[0]
	}
	name, err := f.Dereference(ending)
	if f.stopped(err) {
		return e, err
	}
	if name, ok := name.(types.Name); ok && name != "None" {
		e.Ending = string(name[:min(len(name), maxEndingName)])
	}
	return e, nil
}

// cloud is the intensity of a cloudy border effect, 0 without one.
func (f *file) cloud(d types.Dict) (float64, error) {
	effect, err := lenient[types.Dict](f, d["BE"])
	if effect == nil || err != nil {
		return 0, err
	}
	kind, err := lenient[types.Name](f, effect["S"])
	if kind != "C" || err != nil {
		return 0, err
	}
	intensity, err := f.fewNumbers(types.Array{effect["I"]}, 1)
	if len(intensity) != 1 || !(intensity[0] > 0) {
		return 0, err
	}
	return min(intensity[0], MaxCloud), nil
}

// fewNumbers is nil for anything but a list of up to so many finite numbers.
func (f *file) fewNumbers(o types.Object, most int) ([]float64, error) {
	list, err := lenient[types.Array](f, o)
	if err != nil || len(list) == 0 || len(list) > most {
		return nil, err
	}
	if err := f.spend(len(list)); err != nil {
		return nil, fmt.Errorf("text box: %w", err)
	}
	numbers := make([]float64, len(list))
	for i := range list {
		found, err := f.Dereference(list[i])
		if f.stopped(err) {
			return nil, err
		}
		switch n := found.(type) {
		case types.Integer:
			numbers[i] = float64(n)
		case types.Float:
			numbers[i] = float64(n)
		default:
			return nil, nil
		}
		if !(math.Abs(numbers[i]) <= 1e7) {
			return nil, nil
		}
	}
	return numbers, nil
}

// colorOf is "" for none, which is also an empty list.
func colorOf(parts []float64) string {
	part := func(n float64) int { return int(math.Round(min(max(n, 0), 1) * 255)) }
	switch len(parts) {
	case 1:
		return fmt.Sprintf("#%02x%02x%02x", part(parts[0]), part(parts[0]), part(parts[0]))
	case 3:
		return fmt.Sprintf("#%02x%02x%02x", part(parts[0]), part(parts[1]), part(parts[2]))
	case 4:
		white := 1 - min(max(parts[3], 0), 1)
		return fmt.Sprintf("#%02x%02x%02x", part((1-parts[0])*white), part((1-parts[1])*white), part((1-parts[2])*white))
	}
	return ""
}
