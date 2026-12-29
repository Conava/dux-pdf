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
// The new content sets only what the things need that are still shown. The moves and settings of removed letters would
// tell how many there were and how wide. What a clip, the edge of the page or an image's own mask hides of something in
// an area goes too, since nobody can know that it is there. CheckIdle looks for both without knowing how Strip works.
//
// These things are left to the caller: annotations, the structure tree and other pages. Result.Replaced has the objects
// that still have removed content and may stay only for another page. The width of a gap still tells how much was
// removed.
//
// Renew is for the finished document. It has lists and fonts name only what is really shown, and gives glyphs, codes and
// characters new numbers by what they mean, because most programs number them in the order in which a text uses them.
// See checks such a document without knowing how it was made.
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
	// Frame is what can be seen of the page: left, bottom, right, top. When it is empty, that isn't known.
	Frame [4]float64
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
	// Unseen has the places of removed letters that a clip or the edge of the page hid.
	Unseen [][4]float64
	// Drawn has places around drawings and images that something was removed from.
	Drawn [][4]float64
	// Words are the areas that had text. A drawing right above or below may not show where its letters were.
	Words []Words
	// Marked has the places in images and forms that were in an area, in the coordinates of the image or form.
	Marked map[Ref][][4]float64
}

// Watched are places in images and forms, as Result.Marked has them.
type Watched struct {
	Places map[Ref][][4]float64
	Same   map[Ref]Ref          // images that are another one of these once more
	Off    map[Ref]bool         // layers that nobody sees when the file is opened, without their generation
	Seen   map[Ref]map[int]bool // the places that were shown as a whole, by their index
}

// Under returns the places in images and forms that are in an area, like Result.Marked. It also works for a page that
// Strip can't do, as long as its content can be read.
func Under(ctx context.Context, page Page, areas []Area) (places map[Ref][][4]float64, err error) {
	r := newRun(ctx, page)
	r.marked = map[Ref][][4]float64{}
	defer func() {
		if err = r.ended(recover(), err); err != nil {
			places = nil
		}
	}()
	for _, area := range areas {
		if m, ok := newMark(area); ok {
			r.under = append(r.under, m)
		}
	}
	r.goThrough(page)
	return r.marked, nil
}

func newRun(ctx context.Context, page Page) *run {
	visible := rect{page.Frame[0], page.Frame[1], page.Frame[2], page.Frame[3]}
	if visible.x0 >= visible.x1 || visible.y0 >= visible.y1 {
		visible = all
	}
	return &run{
		ctx: ctx, object: page.Object, page: visible, work: maxWork, content: maxContent, pixels: maxPixels,
		fonts: map[Ref]*font{}, streams: map[Ref][]byte{}, worded: map[int]bool{}, replaced: map[Ref]bool{}, shown: map[Ref]bool{},
	}
}

func (r *run) goThrough(page Page) *walker {
	content, joints := r.contents(page.Contents)
	w := &walker{run: r, scope: newScope(r, r.dict(page.Resources)), joints: joints, st: r.start(identity)}
	w.walk(content)
	return w
}

func (r *run) start(ctm matrix) state {
	w := &walker{run: r}
	return state{ctm: ctm, clip: r.page, stretch: 1, thickness: 1, opacity: 1, reaches: w.reaches(r.page)}
}

// Watch notes which of the places a page shows. The rest of an image or form that is cut off can't be seen there, but it
// is in the file.
func Watch(ctx context.Context, page Page, watched *Watched) (err error) {
	r := newRun(ctx, page)
	r.watched = watched
	defer func() { err = r.ended(recover(), err) }()
	r.goThrough(page)
	return nil
}

// inside notes the areas on something that is drawn with its own coordinates.
func (w *walker) inside(marks []mark, value any, at matrix, frame rect) {
	ref, ok := value.(Ref)
	if !ok || w.run.marked == nil {
		return
	}
	if frame == all {
		const far = 1e6 // a form without a frame
		frame = rect{-far, -far, far, far}
	}
	for _, m := range marks {
		if part := bounds(m.in(at).cut(frame.corners())); !part.empty() {
			w.run.marked[ref] = append(w.run.marked[ref], [4]float64{part.x0, part.y0, part.x1, part.y1})
		}
	}
}

func (w *walker) watch(value any, at matrix, d Dict) {
	ref, ok := value.(Ref)
	ref.Generation = 0
	if !ok || w.watched == nil {
		return
	}
	if first, twin := w.watched.Same[ref]; twin {
		ref = first
	}
	if w.watched.Places[ref] == nil {
		return
	}
	if w.watched.Seen[ref] == nil {
		w.watched.Seen[ref] = map[int]bool{}
	}
	if w.st.opacity == 0 || w.st.unseen || w.offAround() || w.off(d["OC"]) {
		return
	}
	shapes := w.st.shapes
	if w.page != all {
		shapes = append(slices.Clip(shapes), &shape{box: w.page, plain: true, edges: sidesOf(w.page)})
	}
	for i, p := range w.watched.Places[ref] {
		corners := rect{p[0], p[1], p[2], p[3]}.corners()
		for j := range corners {
			corners[j] = at.apply(corners[j])
		}
		w.spend(1 + len(shapes))
		if box := bounds(corners); box.x1-box.x0 < 1 || box.y1-box.y0 < 1 {
			continue // too small to be seen
		}
		if !slices.ContainsFunc(shapes, func(s *shape) bool { w.spend(len(s.edges)); return !s.shows(corners) }) {
			w.watched.Seen[ref][i] = true
		}
	}
}

// Strip is safe for concurrent use as long as page.Object is.
func Strip(ctx context.Context, page Page, areas []Area) (result Result, err error) {
	result, goes, err := strip(ctx, page, areas, nil)
	if err != nil || len(goes) == 0 {
		return result, err
	}
	// Which spaces go is only known after all of the content.
	result, _, err = strip(ctx, page, areas, goes)
	return result, err
}

// strip is Strip without the letters in drop, by their place among all letters. goes are the spaces that should be in it.
func strip(ctx context.Context, page Page, areas []Area, drop map[int]bool) (result Result, goes map[int]bool, err error) {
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
	r := newRun(ctx, page)
	r.marked = map[Ref][][4]float64{}
	if len(areas) > maxAreas {
		return Result{}, nil, fmt.Errorf("%d areas, the limit is %d", len(areas), maxAreas)
	}
	for _, area := range areas {
		m, ok := newMark(area)
		if !ok {
			return Result{}, nil, errors.New("an area is empty")
		}
		r.marks = append(r.marks, m)
	}
	r.areas, r.drop = areas, drop
	if err := ctx.Err(); err != nil {
		return Result{}, nil, err
	}
	w := r.goThrough(page)
	resources := w.scope.rebuilt()
	result = Result{
		Content: w.written(), Resources: resources, New: r.usedStreams(resources), Removed: r.removed, Changed: r.changed, Unseen: r.unseen, Drawn: r.drawn, Marked: r.marked, Words: r.words(),
	}
	r.checkReplaced(result)
	result.Replaced = slices.SortedFunc(maps.Keys(r.replaced), func(a, b Ref) int {
		return cmp.Or(cmp.Compare(a.Number, b.Number), cmp.Compare(a.Generation, b.Generation))
	})
	if drop == nil {
		goes = r.trailing()
	}
	return result, goes, nil
}

// usedStreams returns the new streams that are still used. One of them can have been for something that went later.
func (r *run) usedStreams(resources Dict) (used []*Stream) {
	found := map[*Stream]bool{}
	var look func(value any)
	look = func(value any) {
		r.spend(1)
		switch v := value.(type) {
		case Array:
			for _, entry := range v {
				look(entry)
			}
		case Dict:
			for _, entry := range v {
				look(entry)
			}
		case *Stream:
			if !found[v] {
				found[v] = true
				look(v.Dict)
			}
		}
	}
	look(resources)
	for _, stream := range r.added {
		if found[stream] {
			used = append(used, stream)
		}
	}
	return used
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
	page    rect // what can be seen of it
	object  func(Ref) (any, error)
	marks   []mark
	fonts   map[Ref]*font
	streams map[Ref][]byte
	signs   map[Ref]string // of lists of resources
	work    int
	content int
	pixels  int
	areas   []Area
	worded  map[int]bool // the areas that text was removed from, and whether it ran up or down
	added   []*Stream
	removed bool
	changed [][4]float64
	unseen  [][4]float64
	drawn   [][4]float64
	// Objects of the file that a new one took the place of, and those that are shown as they are. One can be both.
	replaced, shown map[Ref]bool
	marked          map[Ref][][4]float64
	watched         *Watched
	under           []mark // of areas that nothing is removed from

	// For trailing.
	glyphs, parts int
	spots         []spot
	unplaced      bool // it isn't known for all letters where they are
	drop          map[int]bool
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
	r.changed = withPlace(r.changed, box)
}

// tookDrawing is took for what isn't a letter. box is where it was.
func (r *run) tookDrawing(box, changed rect) {
	r.drawn = withPlace(r.drawn, box)
	r.took(changed)
}

func withPlace(places [][4]float64, box rect) [][4]float64 {
	if last := len(places) - 1; last >= maxChanged {
		before := places[last]
		box = box.union(rect{before[0], before[1], before[2], before[3]})
		places = places[:last]
	}
	return append(places, [4]float64{box.x0, box.y0, box.x1, box.y1})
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
