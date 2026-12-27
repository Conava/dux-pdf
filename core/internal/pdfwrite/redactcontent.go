package pdfwrite

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	removal "github.com/Conava/dux-pdf/core/internal/redact"
)

// Content is what a page shows without what was in its areas, which are black.
type Content struct {
	// Changed has places outside of the areas that may look different, as left, bottom, right, top.
	Changed [][4]float64

	stripped removal.Result
	kept     types.Array // the objects of the file it still uses
}

var stripPage = removal.Strip // tests replace it

// Strip removes what is in the areas of pages, which are given by their places in the file. For a page that can't be
// done, refused has the reason, without any text of the page. The result is only for this file as it is.
func Strip(ctx context.Context, data *io.SectionReader, password string, areas map[int][][4]float64) (done map[int]*Content, refused map[int]error, err error) {
	done, refused = map[int]*Content{}, map[int]error{}
	_, err = alone(ctx, func(ctx context.Context) (struct{}, error) {
		f, err := read(ctx, data, password, model.LISTINFO)
		if err != nil {
			return struct{}{}, err
		}
		for _, page := range slices.Sorted(maps.Keys(areas)) {
			if page < 0 || page >= len(f.pages) {
				return struct{}{}, fmt.Errorf("no page %d to redact", page+1)
			}
			content, err := f.strip(page, areas[page])
			switch {
			case errors.Is(err, removal.ErrUnsure):
				refused[page] = err
			case err != nil:
				return struct{}{}, fmt.Errorf("page %d: %w", page+1, err)
			default:
				done[page] = content
			}
		}
		return struct{}{}, nil
	})
	if err != nil {
		return nil, nil, err
	}
	return done, refused, nil
}

func (f *file) strip(page int, areas [][4]float64) (*Content, error) {
	d, err := f.DereferenceDict(f.pages[page])
	if err != nil {
		return nil, err
	}
	resources, err := f.inherited(d, "Resources")
	if err != nil {
		return nil, err
	}
	from := removal.Page{Object: func(ref removal.Ref) (any, error) {
		found, err := f.Dereference(*types.NewIndirectRef(ref.Number, ref.Generation))
		if err != nil {
			return nil, err
		}
		return toRedact(found, 0)
	}}
	if from.Contents, err = toRedact(d["Contents"], 0); err != nil {
		return nil, err
	}
	if from.Resources, err = toRedact(resources, 0); err != nil {
		return nil, err
	}
	marks := make([]removal.Area, len(areas))
	for i, a := range areas {
		marks[i] = removal.Box(a[0], a[1], a[2], a[3])
	}
	result, err := stripPage(f.ctx, from, marks)
	if err != nil {
		return nil, err
	}
	result.Content = append(result.Content, blackened(areas)...)
	c := &Content{Changed: result.Changed, stripped: result}
	c.uses(result.Resources)
	for _, stream := range result.New {
		c.uses(stream.Dict)
	}
	return c, nil
}

func blackened(areas [][4]float64) []byte {
	out := []byte("\nq\n0 g\n")
	for _, a := range areas {
		out = fmt.Appendf(out, "%s %s %s %s re\n", rounded(a[0], 4), rounded(a[1], 4), rounded(a[2]-a[0], 4), rounded(a[3]-a[1], 4))
	}
	return append(out, "f\nQ\n"...)
}

func (c *Content) uses(value any) {
	switch v := value.(type) {
	case removal.Ref:
		c.kept = append(c.kept, *types.NewIndirectRef(v.Number, v.Generation))
	case removal.Array:
		for _, entry := range v {
			c.uses(entry)
		}
	case removal.Dict:
		for _, entry := range v {
			c.uses(entry)
		}
	}
}

func toRedact(o types.Object, depth int) (any, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("%w: objects too deep in each other", removal.ErrUnsure)
	}
	switch o := o.(type) {
	case nil:
		return nil, nil
	case types.Boolean:
		return bool(o), nil
	case types.Integer:
		return float64(o), nil
	case types.Float:
		return float64(o), nil
	case types.Name:
		return removal.Name(o), nil
	case types.StringLiteral, types.HexLiteral:
		text, ok := unescaped(o)
		if !ok {
			return nil, fmt.Errorf("%w: a damaged string", removal.ErrUnsure)
		}
		return removal.String(text), nil
	case types.IndirectRef:
		return removal.Ref{Number: o.ObjectNumber.Value(), Generation: o.GenerationNumber.Value()}, nil
	case types.Array:
		list := make(removal.Array, len(o))
		for i, entry := range o {
			value, err := toRedact(entry, depth+1)
			if err != nil {
				return nil, err
			}
			list[i] = value
		}
		return list, nil
	case types.Dict:
		return dictToRedact(o, depth)
	case types.StreamDict:
		d, err := dictToRedact(o.Dict, depth)
		return &removal.Stream{Dict: d, Data: o.Raw}, err
	}
	return nil, fmt.Errorf("%w: an object of an unknown kind", removal.ErrUnsure)
}

func dictToRedact(from types.Dict, depth int) (removal.Dict, error) {
	d := make(removal.Dict, len(from))
	for key, entry := range from {
		value, err := toRedact(entry, depth+1)
		if err != nil {
			return nil, err
		}
		d[removal.Name(key)] = value
	}
	return d, nil
}

// stripped writes the new content, and returns what the page gets.
func (w *writer) stripped(c *Content) (content types.IndirectRef, resources types.Dict, err error) {
	written := map[*removal.Stream]types.IndirectRef{}
	for _, stream := range c.stripped.New {
		d, err := fromRedact(stream.Dict, written)
		if err != nil {
			return content, nil, err
		}
		length := int64(len(stream.Data))
		made := types.StreamDict{Dict: d.(types.Dict), Raw: stream.Data, StreamLength: &length}
		made.Dict["Length"] = types.Integer(length)
		if written[stream], err = w.add(made); err != nil {
			return content, nil, err
		}
	}
	made, err := fromRedact(c.stripped.Resources, written)
	if err != nil {
		return content, nil, err
	}
	resources, _ = made.(types.Dict)
	content, err = w.stream(c.stripped.Content, types.Dict{})
	return content, resources, errors.Join(err, w.spend(elements(resources, 0)))
}

func fromRedact(value any, written map[*removal.Stream]types.IndirectRef) (types.Object, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case bool:
		return types.Boolean(v), nil
	case float64:
		if v == math.Trunc(v) && math.Abs(v) < math.MaxInt32 {
			return types.Integer(int(v)), nil
		}
		return types.Float(v), nil
	case removal.Name:
		return types.Name(v), nil
	case removal.String:
		return types.NewHexLiteral(v), nil
	case removal.Ref:
		return *types.NewIndirectRef(v.Number, v.Generation), nil
	case *removal.Stream:
		ref, ok := written[v]
		if !ok {
			return nil, errors.New("a new object is used before it is written")
		}
		return ref, nil
	case removal.Array:
		list := make(types.Array, len(v))
		for i, entry := range v {
			o, err := fromRedact(entry, written)
			if err != nil {
				return nil, err
			}
			list[i] = o
		}
		return list, nil
	case removal.Dict:
		d := make(types.Dict, len(v))
		for key, entry := range v {
			o, err := fromRedact(entry, written)
			if err != nil {
				return nil, err
			}
			d[string(key)] = o
		}
		return d, nil
	}
	return nil, fmt.Errorf("a %T can't be written", value)
}
