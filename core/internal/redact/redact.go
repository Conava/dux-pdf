// Package redact removes what is in the marked areas of a page from the page's content, and keeps the rest as it was.
//
// Strip takes a page as its two entries Contents and Resources, and a function that looks up objects. It changes
// nothing. The result has a new content stream and new resources. They name only what the new content still uses, so
// the page has to get them instead of its old ones, also where it inherited those. A *Stream anywhere in them is a new
// object: write each entry of Result.New once, in that order, and a reference where it is used. The new content leaves
// the graphics state as it found it, so black shapes for the areas can be added behind it.
//
// An area takes the glyphs, the parts of drawings and the pixels in it. Text next to an area stays, so areas needn't be
// larger than the marked words. What is on the edge of an area can go although a part of it can be seen outside.
// Result.Changed has the places where the look may differ for that reason.
//
// ErrUnsure means that the page can't be done this way, and nothing about it can be used. Its text says why and never
// has anything from the page.
//
// These things are left to the caller: annotations, the structure tree and other pages. Result.Replaced has the objects
// that still have removed content and may stay only for another page. A font keeps the outlines of its glyphs, which
// tell which letters were used. The width of a gap still tells how much was removed.
package redact

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
)

// ErrUnsure is returned when a page has something that isn't understood well enough to be certain.
var ErrUnsure = errors.New("the page can't be redacted safely")

// Limits for hostile files. Going over one is an ErrUnsure.
const (
	maxContent = 32 << 20  // bytes of the content of the page and of all forms, unpacked
	maxOther   = 64 << 20  // bytes of a font, a table or a color space, unpacked
	maxImage   = 256 << 20 // bytes of a changed image, unpacked
	maxPixels  = 512 << 20 // of all of them
	maxWork    = 60_000_000
	maxDepth   = 10 // forms in forms
	maxAreas   = 10_000
	maxChanged = 2000 // more places are put together
)

// Area is a convex shape on the page, as four points in any order. They are in the coordinates of the page's content,
// which have nothing to do with the page's rotation or crop box.
type Area [8]float64

func Box(left, bottom, right, top float64) Area {
	return Area{left, top, right, top, left, bottom, right, bottom}
}

type Page struct {
	// The values of the page's entries, or what it inherits.
	Contents, Resources any
	// Object returns what a reference leads to, as one of the types of this package.
	Object func(Ref) (any, error)
}

type Result struct {
	Content   []byte // not packed
	Resources Dict
	New       []*Stream // the forms, images and tables in Resources, each behind those it uses itself
	Removed   bool      // whether anything was in the areas
	// The objects that still have what was removed. They have to go from the file, unless another page shows them.
	Replaced []Ref
	// Places around removed things, as left, bottom, right, top. Outside of the areas only they can look different.
	Changed [][4]float64
}

// Strip is safe for concurrent use as long as page.Object is.
func Strip(ctx context.Context, page Page, areas []Area) (result Result, err error) {
	defer func() {
		switch problem := recover().(type) {
		case nil:
			return
		case failure:
			err = problem.error
		default:
			// The value could have text of the page.
			err = fmt.Errorf("%w: %s", ErrUnsure, unexpected)
		}
		result = Result{}
	}()
	r := &run{
		ctx: ctx, object: page.Object, work: maxWork, content: maxContent, pixels: maxPixels,
		fonts: map[Ref]*font{}, streams: map[Ref][]byte{}, replaced: map[Ref]bool{}, shown: map[Ref]bool{},
	}
	if len(areas) > maxAreas {
		return Result{}, fmt.Errorf("%d areas, the limit is %d", len(areas), maxAreas)
	}
	for _, area := range areas {
		m, ok := newMark(area)
		if !ok {
			return Result{}, errors.New("an area is empty")
		}
		r.marks = append(r.marks, m)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	content, joints := r.contents(page.Contents)
	w := &walker{run: r, scope: newScope(r, r.dict(page.Resources)), joints: joints, st: startState(identity)}
	w.walk(content)
	result = Result{
		Content: w.written(), Resources: w.scope.rebuilt(), New: r.added, Removed: r.removed, Changed: r.changed,
	}
	r.checkReplaced(result)
	result.Replaced = slices.SortedFunc(maps.Keys(r.replaced), func(a, b Ref) int {
		return cmp.Or(cmp.Compare(a.Number, b.Number), cmp.Compare(a.Generation, b.Generation))
	})
	return result, nil
}

// checkReplaced fails when the new resources still lead to an object with removed content, for example through a list
// that a form shares with the page.
func (r *run) checkReplaced(result Result) {
	seen := map[Ref]bool{}
	var look func(value any, depth int)
	look = func(value any, depth int) {
		if r.spend(1); depth > 100 {
			unsure("objects too deep in each other")
		}
		switch v := value.(type) {
		case Ref:
			if seen[v] {
				return
			}
			seen[v] = true
			if !r.shown[v] && r.replaced[v] {
				unsure("something else uses the removed content")
			}
			if stream, ok := r.get(v).(*Stream); ok && r.shown[v] && r.name(stream.Dict["Subtype"]) == "Image" {
				return
			}
			look(r.get(v), depth+1)
		case Array:
			for _, entry := range v {
				look(entry, depth+1)
			}
		case Dict:
			for _, entry := range v {
				look(entry, depth+1)
			}
		case *Stream:
			look(v.Dict, depth+1)
		}
	}
	look(result.Resources, 0)
}

const unexpected = "unexpected damage"

type failure struct{ error }

func unsure(format string, args ...any) {
	panic(failure{fmt.Errorf("%w: "+format, append([]any{ErrUnsure}, args...)...)})
}

// run is what the walk through a page and its forms shares.
type run struct {
	ctx     context.Context
	object  func(Ref) (any, error)
	marks   []mark
	fonts   map[Ref]*font
	streams map[Ref][]byte
	work    int
	content int
	pixels  int
	added   []*Stream
	removed bool
	changed [][4]float64
	// Objects of the file that a new one took the place of, and those that are shown as they are. One can be both.
	replaced, shown map[Ref]bool
}

func (r *run) replace(value any) {
	if ref, ok := value.(Ref); ok {
		r.replaced[ref] = true
	}
}

func (r *run) spend(n int) {
	before := r.work
	r.work -= n
	if r.work < 0 {
		unsure("too much to go through")
	}
	if before>>12 != r.work>>12 {
		if err := r.ctx.Err(); err != nil {
			panic(failure{err})
		}
	}
}

func (r *run) took(box rect) {
	r.removed = true
	if !(box.x0 < box.x1 && box.y0 < box.y1) {
		return
	}
	if last := len(r.changed) - 1; last >= maxChanged {
		before := r.changed[last]
		box = box.union(rect{before[0], before[1], before[2], before[3]})
		r.changed = r.changed[:last]
	}
	r.changed = append(r.changed, [4]float64{box.x0, box.y0, box.x1, box.y1})
}

// get follows references.
func (r *run) get(value any) any {
	for range 20 {
		ref, ok := value.(Ref)
		if !ok {
			return value
		}
		r.spend(1)
		var err error
		if value, err = r.object(ref); err != nil {
			if stop := r.ctx.Err(); stop != nil {
				panic(failure{stop})
			}
			unsure("an object can't be read")
		}
	}
	unsure("references in a circle")
	return nil
}

func get[T any](r *run, value any) (T, bool) {
	found, ok := r.get(value).(T)
	return found, ok
}

func (r *run) dict(value any) Dict {
	switch found := r.get(value).(type) {
	case Dict:
		return found
	case *Stream:
		return found.Dict
	}
	return nil
}

func (r *run) number(value any, otherwise float64) float64 {
	if found, ok := r.get(value).(float64); ok && !math.IsNaN(found) && !math.IsInf(found, 0) {
		return found
	}
	return otherwise
}

func (r *run) name(value any) Name {
	found, _ := get[Name](r, value)
	return found
}

func (r *run) numbers(value any, count int) ([]float64, bool) {
	list, _ := get[Array](r, value)
	if len(list) != count {
		return nil, false
	}
	found := make([]float64, count)
	for i := range list {
		if found[i] = r.number(list[i], math.NaN()); math.IsNaN(found[i]) {
			return nil, false
		}
	}
	return found, true
}

// unpacked returns the content of a stream that no image filter is used on, and remembers it for the next time.
func (r *run) unpacked(value any, most int) ([]byte, bool) {
	ref, isRef := value.(Ref)
	if data, ok := r.streams[ref]; ok && isRef {
		return data, true
	}
	stream, ok := get[*Stream](r, value)
	if !ok || stream == nil {
		return nil, false
	}
	data, image := r.decode(stream.Dict, stream.Data, most)
	if image != nil {
		return nil, false
	}
	if isRef {
		r.streams[ref] = data
	}
	return data, true
}

// contents joins the streams of a page. A joint is a place where one ended.
func (r *run) contents(value any) (content []byte, joints []int) {
	list := Array{value}
	switch found := r.get(value).(type) {
	case nil:
		return nil, nil
	case Array:
		list = found
	case *Stream:
	default:
		unsure("the page has no usable content")
	}
	for _, part := range list {
		data, ok := r.unpacked(part, r.content)
		if !ok {
			unsure("a part of the content can't be read")
		}
		if r.content -= len(data) + 1; r.content < 0 {
			unsure("the content is too long")
		}
		if len(list) == 1 {
			return data, nil
		}
		// The parts are separated like words.
		content = append(append(content, data...), '\n')
		joints = append(joints, len(content)-1)
	}
	return content, joints
}

func (r *run) add(stream *Stream) *Stream {
	r.added = append(r.added, stream)
	return stream
}

func sortedKeys[V any](m map[Name]V) []Name {
	keys := make([]Name, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
