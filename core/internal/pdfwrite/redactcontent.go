package pdfwrite

import (
	"bytes"
	"cmp"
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

// Content is what a page shows without what was in its areas, with the black boxes of Stripping.Black.
type Content struct {
	// Drawn has places around drawings and images that something was removed from.
	Drawn [][4]float64
	// Changed has places outside of the areas that may look different, as left, bottom, right, top.
	Changed [][4]float64
	// Unseen has places of removed letters that nobody could see, behind a clip or beside the page.
	Unseen [][4]float64

	stripped removal.Result
	kept     types.Array // the objects of the file it still uses
}

var stripPage = removal.Strip // tests replace it

// Stripping says what Strip is to do. Pages are given by their places in the file.
type Stripping struct {
	Areas map[int][][4]float64
	// Black has what is drawn black on a page. A page that isn't in it gets its areas black.
	Black map[int][][4]float64
	// Struck are the areas of all pages that something was redacted on, also of those that become pictures or are gone.
	Struck map[int][][4]float64
	Others []int // the pages that the document shows as they are
}

// Strip removes what is in the areas of pages. For a page that can't be done, refused has the reason, without any text
// of the page. The result is only for this file as it is. also are the pages that still show an image or form in an area,
// and a *PartlyShown is returned when that can't stay.
func Strip(ctx context.Context, data *io.SectionReader, password string, what Stripping) (done map[int]*Content, refused map[int]error, also []int, err error) {
	done, refused = map[int]*Content{}, map[int]error{}
	_, err = sharing(ctx, shareOf(data.Size()), func(ctx context.Context) (struct{}, error) {
		f, err := read(ctx, data, password, model.LISTINFO)
		if err != nil {
			return struct{}{}, err
		}
		for _, page := range slices.Sorted(maps.Keys(what.Areas)) {
			black, chosen := what.Black[page]
			if !chosen {
				black = what.Areas[page]
			}
			content, err := f.strip(page, what.Areas[page], black)
			switch {
			case errors.Is(err, removal.ErrUnsure):
				refused[page] = err
			case err != nil:
				return struct{}{}, fmt.Errorf("page %d: %w", page+1, err)
			default:
				done[page] = content
			}
		}
		also, err = f.stillShown(what, done, refused)
		return struct{}{}, err
	})
	if err != nil {
		return nil, nil, nil, err
	}
	return done, refused, also, nil
}

// PartlyShown says that an image or form was in an area, while these other pages show it without that place. It would
// stay in the file without being seen.
type PartlyShown struct{ Pages []int }

func (*PartlyShown) Error() string {
	return "another page has the same picture, but shows only a part of it"
}

var errCut = fmt.Errorf("%w: a picture in an area is shown once more, but only a part of it", removal.ErrUnsure)

// stillShown looks at everything that still shows an image or form that was in an area, and returns the pages that do. A
// redacted page that has only a part of it is refused, so that it becomes a picture.
func (f *file) stillShown(what Stripping, done map[int]*Content, refused map[int]error) (also []int, err error) {
	tree, err := f.pageTree()
	if err != nil {
		return nil, err
	}
	places, err := f.placesIn(tree, what, done)
	if err != nil || len(places.all) == 0 {
		return nil, err
	}
	off, err := f.layersOff()
	if err != nil {
		return nil, err
	}
	seen := map[removal.Ref]map[int]bool{}
	users := map[removal.Ref][]int{}
	for _, page := range slices.Concat(what.Others, slices.Sorted(maps.Keys(done))) {
		used, err := f.shownBy(tree, page, done[page])
		if err != nil {
			return nil, err
		}
		some := map[removal.Ref]bool{}
		for number := range used {
			ref := removal.Ref{Number: number}
			if first, twin := places.same[ref]; twin {
				ref = first
			}
			if places.all[ref] != nil && !some[ref] {
				some[ref] = true
				users[ref] = append(users[ref], page)
			}
		}
		if len(some) == 0 {
			continue
		}
		from, err := f.toWatch(page)
		if err != nil {
			return nil, err
		}
		if content := done[page]; content != nil {
			from.Contents = &removal.Stream{Dict: removal.Dict{}, Data: content.stripped.Content}
			from.Resources = content.stripped.Resources
		}
		watched := &removal.Watched{Places: places.all, Same: places.same, Off: off, Seen: map[removal.Ref]map[int]bool{}}
		// What can't be followed counts as not seen.
		if err := removal.Watch(f.ctx, from, watched); err != nil && !errors.Is(err, removal.ErrUnsure) {
			return nil, err
		}
		shows := false
		for ref, list := range watched.Seen {
			if seen[ref] == nil {
				seen[ref] = map[int]bool{}
			}
			for place := range list {
				seen[ref][place] = true
				shows = shows || places.certain[ref][place]
			}
		}
		if shows {
			also = append(also, page)
		}
	}
	partly := map[int]bool{}
	for ref, pages := range users {
		missing := false
		for place := range places.needed[ref] {
			missing = missing || !seen[ref][place]
		}
		if !missing {
			continue
		}
		for _, page := range pages {
			if done[page] == nil && refused[page] == nil {
				partly[page] = true
				continue
			}
			delete(done, page)
			refused[page] = errCut
		}
	}
	if len(partly) > 0 {
		return nil, &PartlyShown{slices.Sorted(maps.Keys(partly))}
	}
	return also, nil
}

// marked has what of images and forms was in an area.
type marked struct {
	all  map[removal.Ref][][4]float64
	same map[removal.Ref]removal.Ref // the images that are one of these once more
	// Both have places by their index. The needed ones have to be shown somewhere, and the certain ones were in an area.
	needed, certain map[removal.Ref]map[int]bool
}

func (m *marked) add(ref removal.Ref, needed, certain bool, places ...[4]float64) {
	ref.Generation = 0
	for _, place := range places {
		at := len(m.all[ref])
		m.all[ref] = append(m.all[ref], place)
		for list, is := range map[*map[removal.Ref]map[int]bool]bool{&m.needed: needed, &m.certain: certain} {
			if !is {
				continue
			}
			if (*list)[ref] == nil {
				(*list)[ref] = map[int]bool{}
			}
			(*list)[ref][at] = true
		}
	}
}

func (f *file) placesIn(tree map[int]bool, what Stripping, done map[int]*Content) (*marked, error) {
	found := &marked{
		all: map[removal.Ref][][4]float64{}, same: map[removal.Ref]removal.Ref{},
		needed: map[removal.Ref]map[int]bool{}, certain: map[removal.Ref]map[int]bool{},
	}
	for _, page := range slices.Sorted(maps.Keys(what.Struck)) {
		content, areas := done[page], what.Struck[page]
		if content == nil || !slices.Equal(areas, what.Areas[page]) {
			var err error
			if content, err = f.strip(page, areas, nil); errors.Is(err, removal.ErrUnsure) {
				if err := f.guessPlaces(tree, page, areas, found); err != nil {
					return nil, err
				}
				continue
			} else if err != nil {
				return nil, fmt.Errorf("page %d: %w", page+1, err)
			}
		}
		for ref, places := range content.stripped.Marked {
			found.add(ref, true, true, places...)
		}
	}
	return found, f.findTwins(found)
}

// guessPlaces is for a page that can't be stripped. Any of its images can be in an area, also in a way that isn't
// understood.
func (f *file) guessPlaces(tree map[int]bool, page int, areas [][4]float64, found *marked) error {
	used, err := f.shownBy(tree, page, nil)
	if err != nil {
		return err
	}
	for number := range used {
		if _, ok := f.image(number); ok {
			found.add(removal.Ref{Number: number}, true, false, [4]float64{0, 0, 1, 1})
		}
	}
	from, err := f.toWatch(page)
	if err != nil {
		return err
	}
	under, err := removal.Under(f.ctx, from, toMarks(areas))
	if err != nil && !errors.Is(err, removal.ErrUnsure) {
		return err
	}
	for ref, places := range under {
		found.add(ref, false, true, places...)
	}
	return nil
}

func (f *file) image(number int) (types.StreamDict, bool) {
	entry := f.Table[number]
	if entry == nil || entry.Free {
		return types.StreamDict{}, false
	}
	stream, ok := entry.Object.(types.StreamDict)
	return stream, ok && stream.Dict["Subtype"] == types.Name("Image")
}

// findTwins looks for images that the file has more than once, which some programs write for each page.
func (f *file) findTwins(found *marked) error {
	bySize := map[int][]removal.Ref{}
	for _, ref := range slices.SortedFunc(maps.Keys(found.all), func(a, b removal.Ref) int { return cmp.Compare(a.Number, b.Number) }) {
		if stream, ok := f.image(ref.Number); ok && len(stream.Raw) > 0 {
			bySize[len(stream.Raw)] = append(bySize[len(stream.Raw)], ref)
		}
	}
	for number := range f.Table {
		stream, ok := f.image(number)
		ref := removal.Ref{Number: number}
		if !ok || found.all[ref] != nil {
			continue
		}
		for _, first := range bySize[len(stream.Raw)] {
			if err := f.spend(1 + len(stream.Raw)>>10); err != nil {
				return err
			}
			if known, _ := f.image(first.Number); bytes.Equal(known.Raw, stream.Raw) {
				found.same[ref] = first
				break
			}
		}
	}
	return nil
}

// shownBy returns the numbers of the objects that a page and its annotations use, with content in place of its own. tree
// is the pageTree.
func (f *file) shownBy(tree map[int]bool, page int, content *Content) (map[int]bool, error) {
	if page < 0 || page >= len(f.pages) {
		return nil, fmt.Errorf("no page %d", page+1)
	}
	used := f.tracer(tree, true)
	if content != nil {
		return used.seen, used.from(content.kept...)
	}
	_, annots, err := f.annots(page)
	if err != nil {
		return nil, err
	}
	return used.seen, used.page(f.pages[page], annots)
}

func (f *file) toWatch(page int) (from removal.Page, err error) {
	d, err := f.DereferenceDict(f.pages[page])
	if err != nil {
		return from, err
	}
	return f.toStrip(d)
}

// layersOff returns the layers that are hidden when the file is opened.
func (f *file) layersOff() (off map[removal.Ref]bool, err error) {
	off = map[removal.Ref]bool{}
	catalog, err := f.Catalog()
	if err != nil {
		return nil, err
	}
	g := newGuide(f)
	g.read(func() {
		layers, _ := g.at(catalog["OCProperties"]).(types.Dict)
		config, _ := g.at(layers["D"]).(types.Dict)
		note := func(list types.Array, hidden bool) {
			for _, o := range list {
				if ref, ok := o.(types.IndirectRef); ok {
					off[removal.Ref{Number: ref.ObjectNumber.Value()}] = hidden
				}
			}
		}
		if startsHidden(config) {
			note(g.list(layers["OCGs"]), true)
			note(g.list(config["ON"]), false)
		}
		note(g.list(config["OFF"]), true)
	})
	return off, f.ctx.Err()
}

// visible returns what is shown of a page: left, bottom, right, top.
func (f *file) visible(d types.Dict) (frame [4]float64, err error) {
	frame = [4]float64{math.Inf(-1), math.Inf(-1), math.Inf(1), math.Inf(1)}
	for _, key := range []string{"MediaBox", "CropBox"} {
		o, err := f.inherited(d, key)
		if err != nil {
			return frame, err
		}
		list, err := lenient[types.Array](f, o)
		if err != nil {
			return frame, err
		}
		if len(list) != 4 {
			continue
		}
		var side [4]float64
		for i, o := range list {
			n, err := f.Dereference(o)
			if err != nil {
				return frame, err
			}
			switch n := n.(type) {
			case types.Integer:
				side[i] = float64(n)
			case types.Float:
				side[i] = float64(n)
			}
		}
		left, bottom := max(frame[0], min(side[0], side[2])), max(frame[1], min(side[1], side[3]))
		right, top := min(frame[2], max(side[0], side[2])), min(frame[3], max(side[1], side[3]))
		if left < right && bottom < top {
			frame = [4]float64{left, bottom, right, top}
		}
	}
	return frame, nil
}

func toMarks(areas [][4]float64) []removal.Area {
	marks := make([]removal.Area, len(areas))
	for i, a := range areas {
		marks[i] = removal.Box(a[0], a[1], a[2], a[3])
	}
	return marks
}

func (f *file) strip(page int, areas, black [][4]float64) (*Content, error) {
	if page < 0 || page >= len(f.pages) {
		return nil, fmt.Errorf("no page %d to redact", page+1)
	}
	d, err := f.DereferenceDict(f.pages[page])
	if err != nil {
		return nil, err
	}
	from, err := f.toStrip(d)
	if err != nil {
		return nil, err
	}
	result, err := stripPage(f.ctx, from, toMarks(areas))
	if err != nil {
		return nil, err
	}
	if result.Removed {
		if err := tellsNothing(f.ctx, from, result, toMarks(areas)); err != nil {
			return nil, err
		}
	}
	// The boxes come last: how long they are is chosen, so they tell nothing about what was there.
	if len(black) > 0 {
		result.Content = append(result.Content, blackened(black)...)
	}
	c := &Content{Changed: result.Changed, Unseen: result.Unseen, Drawn: result.Drawn, stripped: result}
	c.uses(result.Resources)
	for _, stream := range result.New {
		c.uses(stream.Dict)
	}
	return c, nil
}

// tellsNothing looks at the new content of a page, which could still show how long a removed word was.
func tellsNothing(ctx context.Context, from removal.Page, made removal.Result, marks []removal.Area) error {
	moves, err := removal.MovesOf(ctx, from)
	if err != nil {
		return err
	}
	from.Contents, from.Resources = &removal.Stream{Dict: removal.Dict{}, Data: made.Content}, made.Resources
	if err := removal.CheckIdle(ctx, from, marks, made.Words, moves); errors.Is(err, removal.ErrTells) {
		return fmt.Errorf("%w: %v", removal.ErrUnsure, err)
	} else if err != nil {
		return err
	}
	return nil
}

// toStrip gives a page the form that the redact package takes.
func (f *file) toStrip(d types.Dict) (from removal.Page, err error) {
	resources, err := f.inherited(d, "Resources")
	if err != nil {
		return from, err
	}
	from.Object = func(ref removal.Ref) (any, error) {
		found, err := f.Dereference(*types.NewIndirectRef(ref.Number, ref.Generation))
		if err != nil {
			return nil, err
		}
		return toRedact(found, 0)
	}
	if from.Contents, err = toRedact(d["Contents"], 0); err != nil {
		return from, err
	}
	if from.Resources, err = toRedact(resources, 0); err != nil {
		return from, err
	}
	from.Frame, err = f.visible(d)
	return from, err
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
		made, err := streamFrom(stream, written)
		if err != nil {
			return content, nil, err
		}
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

// Descriptions returns the texts for other programs, such as screen readers, that each page has in its content. For a
// page that can't be read there are none.
func Descriptions(ctx context.Context, data *io.SectionReader, password string) ([][]string, error) {
	return sharing(ctx, shareOf(data.Size()), func(ctx context.Context) ([][]string, error) {
		f, err := read(ctx, data, password, model.LISTINFO)
		if err != nil {
			return nil, err
		}
		all := make([][]string, len(f.pages))
		for i := range f.pages {
			from, err := f.toWatch(i)
			if err != nil {
				return nil, err
			}
			texts, err := removal.Descriptions(ctx, from)
			if err != nil && !errors.Is(err, removal.ErrUnsure) {
				return nil, err
			}
			for _, text := range texts {
				all[i] = append(all[i], readable(text))
			}
		}
		return all, nil
	})
}
