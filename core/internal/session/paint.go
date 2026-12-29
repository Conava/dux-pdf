package session

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"unicode"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdfwrite"
)

// A black box as long as the word it covers tells which word of a list it was. So the box of marked text gets a length
// of its own, where the page without the text shows that this leaves nothing odd and covers nothing else.

// roll returns a random number from 0 to 1. Tests replace it.
var roll = func() float64 {
	var b [8]byte
	_, _ = rand.Read(b[:]) // it never fails
	return float64(binary.LittleEndian.Uint64(b[:])>>11) / (1 << 53)
}

const (
	mostChange  = 5.0  // points at one end
	changeOfRow = 0.25 // of the height of the line, at one end
	leastMargin = 1.0  // points that stay between a longer box and what is next to it
	marginOfRow = 0.08

	paintScale = 4.0  // pixels per point to look at the page with
	paintSide  = 8000 // pixels of the longer side of a page at most
	sameColor  = 3
)

// markedArea is an area of a page of a source.
type markedArea struct {
	source string
	index  int
	area   [4]float64
}

// paint chooses the black boxes of a redaction. What it chose for an area is kept, so that the check and the edit that
// follows it agree, and so that doing it again doesn't give a second length to compare with.
func (s *Session) paint(ctx context.Context, state *doc.State, op *doc.RedactApply) error {
	type copies struct {
		all, marked [][4]float64 // what goes from the page, and what of it is new on one of its copies
	}
	wanted := map[string]map[int]*copies{} // by source and page of it
	fresh := make([][][4]float64, len(op.Pages))
	for i := range op.Pages {
		page := state.Page(op.Pages[i].Page)
		if op.Pages[i].Picture || page.Redacted != nil && page.Redacted.Picture {
			continue // a picture has its areas black in its own pixels
		}
		// What is gone already keeps the box it has.
		var before [][4]float64
		if page.Redacted != nil {
			before = page.Redacted.Areas
		}
		fresh[i] = slices.DeleteFunc(slices.Clone(op.Pages[i].Areas), func(a [4]float64) bool { return slices.Contains(before, a) })
		if wanted[page.Source] == nil {
			wanted[page.Source] = map[int]*copies{}
		}
		one := wanted[page.Source][page.Index]
		if one == nil {
			one = &copies{}
			wanted[page.Source][page.Index] = one
		}
		one.all = slices.Concat(one.all, before, op.Pages[i].Areas)
		one.marked = append(one.marked, fresh[i]...)
	}
	chosen := map[markedArea]doc.Painted{}
	for source, pages := range wanted {
		lines := map[int]textPage{}
		for index, page := range pages {
			found, err := s.textAreas(ctx, source, index, page.marked)
			if err != nil {
				return err
			}
			if len(found.areas) == 0 {
				continue
			}
			found.all = page.all
			if found.others, err = s.annotsOn(ctx, state, op, source, index); err != nil {
				return err
			}
			s.mu.Lock()
			for i := range found.areas {
				if box, ok := s.boxes[markedArea{source, index, found.areas[i].box}]; ok {
					found.areas[i].kept = &box
				}
			}
			s.mu.Unlock()
			lines[index] = found
		}
		if len(lines) == 0 {
			continue
		}
		src := s.Source(source)
		if src == nil {
			return noDocument(s.ID)
		}
		painted, err := s.paintSource(ctx, src, lines)
		if err != nil && ctx.Err() == nil {
			// A damaged file has to be put together first, as for the save.
			painted, err = s.paintPutTogether(ctx, src, lines)
		}
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			// The boxes stay as large as their areas.
			log.Warnf("%s: black boxes keep their size: %v", s.ID, pdfwriteReason(err))
			continue
		}
		for index, found := range painted {
			for _, one := range found {
				chosen[markedArea{source, index, one.Area}] = one.Painted
				s.keepBox(markedArea{source, index, one.Area}, one.drawn)
			}
		}
	}
	for i := range op.Pages {
		page := state.Page(op.Pages[i].Page)
		op.Pages[i].Paint = nil
		for n, area := range fresh[i] {
			one, ok := chosen[markedArea{page.Source, page.Index, area}]
			if ok && one.Black != area && !slices.Contains(fresh[i][:n], area) {
				op.Pages[i].Paint = append(op.Pages[i].Paint, one)
			}
		}
	}
	return nil
}

// keepBox remembers the box of an area. The first one chosen stays.
func (s *Session) keepBox(at markedArea, box doc.Painted) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.boxes == nil {
		s.boxes = map[markedArea]doc.Painted{}
	}
	if _, known := s.boxes[at]; !known {
		s.boxes[at] = box
	}
}

// keepExact makes the boxes of these areas as large as the areas from now on.
func (s *Session) keepExact(source string, index int, painted []doc.Painted) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range painted {
		s.boxes[markedArea{source, index, p.Area}] = doc.Painted{Area: p.Area, Black: p.Area}
	}
}

// annotsOn returns where the annotations and fields are that stay on any copy of a page.
func (s *Session) annotsOn(ctx context.Context, state *doc.State, op *doc.RedactApply, source string, index int) ([][4]float64, error) {
	var places [][4]float64
	for _, page := range state.Pages {
		if page.Source != source || page.Index != index {
			continue
		}
		file, err := s.filePage(ctx, engine.Background, page)
		if err != nil {
			return nil, err
		}
		gone := map[string]bool{}
		for _, with := range op.Pages {
			if with.Page == page.ID {
				for _, id := range with.Annots {
					gone[id] = true
				}
			}
		}
		for i, a := range file.annots {
			popup := a.Kind == "" && a.Parent >= 0
			if _, deleted := slices.BinarySearch(page.Deleted, i); !deleted && !popup && !gone[page.AnnotID(i)] {
				places = append(places, a.Rect)
			}
		}
		for _, o := range page.Changed {
			if !gone[o.Annot.ID] {
				places = append(places, o.Annot.Rect)
			}
		}
		for _, a := range page.Added {
			if !gone[a.ID] {
				places = append(places, a.Rect)
			}
		}
	}
	return places, nil
}

// pdfwriteReason leaves out what an error could have of the file.
func pdfwriteReason(err error) string {
	if errors.Is(err, pdfwrite.ErrTooLarge) {
		return pdfwrite.ErrTooLarge.Error()
	}
	return "the page can't be looked at without its text"
}

// textPage is a page with the areas of it that are one line of text each.
type textPage struct {
	all    [][4]float64 // what goes from the page
	areas  []textArea
	chars  [][4]float64 // the boxes of all that can be seen of its text
	others [][4]float64 // where its annotations and fields are
}

// paintedArea is the box of an area as it is now, and as it was drawn by chance.
type paintedArea struct {
	doc.Painted
	drawn doc.Painted
}

type textArea struct {
	box  [4]float64
	up   int          // the direction of the line: 0 along x, 1 along y
	kept *doc.Painted // the box that was chosen for it before
}

// textAreas picks the areas that a selection of text made: they are exactly around the characters in them. An area that
// the user drew stays as it is.
func (s *Session) textAreas(ctx context.Context, source string, index int, areas [][4]float64) (textPage, error) {
	var found textPage
	src := s.Source(source)
	if src == nil {
		return found, noDocument(s.ID)
	}
	var text engine.PageText
	if err := s.store.Engine.With(ctx, src, engine.Background, func(d engine.Doc) (err error) {
		text, err = d.Text(index)
		return err
	}); err != nil {
		return found, err
	}
	for i, r := range text.Runes {
		if b := text.Boxes[i]; r != 0 && !unicode.IsSpace(r) && b != ([4]float64{}) {
			found.chars = append(found.chars, b)
		}
	}
	for n, area := range areas {
		if slices.Contains(areas[:n], area) {
			continue
		}
		around := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		turns, letters, mixed := 0, 0, false
		for i, r := range text.Runes {
			b := text.Boxes[i]
			if b == ([4]float64{}) || !within(b, area) {
				continue
			}
			around = [4]float64{min(around[0], b[0]), min(around[1], b[1]), max(around[2], b[2]), max(around[3], b[3])}
			if unicode.IsSpace(r) {
				continue
			}
			mixed = mixed || letters > 0 && int(text.Turns[i])%2 != turns
			turns, letters = int(text.Turns[i])%2, letters+1
		}
		exact := letters > 0 && !mixed
		for i := range area {
			exact = exact && math.Abs(area[i]-around[i]) < 0.5
		}
		if exact {
			found.areas = append(found.areas, textArea{box: area, up: turns})
		}
	}
	return found, nil
}

func (s *Session) paintPutTogether(ctx context.Context, src *engine.Source, pages map[int]textPage) (map[int][]paintedArea, error) {
	data, err := s.putTogether(ctx, src)
	if err != nil {
		return nil, err
	}
	whole, err := engine.NewSource(data, data.Size(), src.Password())
	if err != nil {
		return nil, err
	}
	defer s.store.Engine.Forget(whole)
	return s.paintSource(ctx, whole, pages)
}

// paintSource makes the pages without what goes, looks at them and chooses the boxes.
func (s *Session) paintSource(ctx context.Context, src *engine.Source, pages map[int]textPage) (map[int][]paintedArea, error) {
	_, info, err := s.store.describe(ctx, src)
	if err != nil {
		return nil, err
	}
	stripping := pdfwrite.Stripping{Areas: map[int][][4]float64{}, Black: map[int][][4]float64{}, Struck: map[int][][4]float64{}}
	for index, page := range pages {
		stripping.Areas[index], stripping.Struck[index], stripping.Black[index] = page.all, page.all, nil
	}
	contents, _, _, err := pdfwrite.Strip(ctx, src.Reader(), src.Password(), stripping)
	if err != nil {
		return nil, err
	}
	redactions := map[int]pdfwrite.Redaction{}
	for index, content := range contents {
		redactions[index] = pdfwrite.Redaction{Content: content}
	}
	painted := make(map[int][]paintedArea, len(pages))
	if len(redactions) == 0 {
		return painted, nil // they become pictures
	}
	data, _, err := pdfwrite.Prepare(ctx, src.Reader(), src.Password(), pdfwrite.Preparation{
		Encrypted: info.Encrypted, Redactions: redactions, Redacted: true,
	})
	if err != nil {
		return nil, err
	}
	bare, err := engine.NewSource(data, data.Size(), src.Password())
	if err != nil {
		return nil, err
	}
	defer s.store.Engine.Forget(bare)
	for index, content := range contents {
		page := pages[index]
		if err := s.store.Engine.With(ctx, bare, engine.Background, func(d engine.Doc) error {
			box, err := d.Box(index)
			if err != nil {
				return err
			}
			for _, area := range page.areas {
				if err := ctx.Err(); err != nil {
					return err
				}
				if drawnNear(area, content.Drawn) {
					continue
				}
				found, err := lookAt(d, index, box, area)
				if err != nil {
					return err
				}
				room := freeRoom(area, found, page.chars, page.others)
				var one paintedArea
				if area.kept != nil {
					one.drawn = *area.kept
					one.Painted = fit(area, one.drawn, found.color, room)
				} else {
					one.drawn = choose(area, found.color, room)
					one.Painted = one.drawn
				}
				painted[index] = append(painted[index], one)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return painted, nil
}

// drawnNear tells whether a drawing or an image lost something at an area or right beside its line, like an underline.
// A box of another length would look odd there.
func drawnNear(area textArea, places [][4]float64) bool {
	const edge = 0.5
	a, across := area.box, 1-area.up
	beside := changeOfRow * 2 * (a[across+2] - a[across])
	a[across] -= beside
	a[across+2] += beside
	return slices.ContainsFunc(places, func(p [4]float64) bool {
		return p[0] < a[2]-edge && p[2] > a[0]+edge && p[1] < a[3]-edge && p[3] > a[1]+edge
	})
}

// surroundings is what the page without the text shows at and beside an area.
type surroundings struct {
	color *[3]uint8  // of all of the area, nil when it has more than one
	room  [2]float64 // how many points beyond its start and end are empty
}

// lookAt draws an area and what is beside it along its line.
func lookAt(d engine.Doc, index int, page engine.PageBox, area textArea) (found surroundings, err error) {
	crop := page.Crop
	width, height := crop[2]-crop[0], crop[3]-crop[1]
	scale := min(paintScale, paintSide/max(width, height))
	w, h := max(int(math.Round(width*scale)), 1), max(int(math.Round(height*scale)), 1)
	perX, perY := float64(w)/width, float64(h)/height
	row := area.box[3-area.up] - area.box[1-area.up]
	reach := min(changeOfRow*row, mostChange) + max(leastMargin, marginOfRow*row) + 1
	wide := area.box
	wide[area.up] -= reach
	wide[area.up+2] += reach
	// The pixels that are completely in a box.
	inside := func(box [4]float64) (left, top, right, bottom int) {
		return int(math.Ceil((box[0] - crop[0]) * perX)), int(math.Ceil((crop[3] - box[3]) * perY)),
			int(math.Floor((box[2] - crop[0]) * perX)), int(math.Floor((crop[3] - box[1]) * perY))
	}
	left, top, right, bottom := inside(wide)
	left, top, right, bottom = max(left, 0), max(top, 0), min(right, w), min(bottom, h)
	al, at, ar, ab := inside(area.box)
	al, at, ar, ab = max(al, left), max(at, top), min(ar, right), min(ab, bottom)
	if al >= ar || at >= ab {
		return found, nil
	}
	pixels := make([]byte, 4*(right-left)*(bottom-top))
	if err := d.Render(engine.RenderRequest{
		Page: index, Rotation: -page.Rotation, Bare: true, W: w, H: h, X: left, Y: top, Width: right - left, Height: bottom - top,
	}, pixels); err != nil {
		return found, err
	}
	pixel := func(x, y int) [3]uint8 {
		i := 4 * ((y-top)*(right-left) + x - left)
		return [3]uint8{pixels[i+2], pixels[i+1], pixels[i]}
	}
	same := func(a, b [3]uint8) bool {
		for i := range a {
			if max(a[i], b[i])-min(a[i], b[i]) > sameColor {
				return false
			}
		}
		return true
	}
	// Lines and columns of pixels, counted along the line of the text. Rows go down the page, user space goes up.
	from, to, low, high, first, end := al, ar, left, right, at, ab
	at2 := func(along, across int) [3]uint8 { return pixel(along, across) }
	per := perX
	if area.up == 1 {
		from, to, low, high, first, end = at, ab, top, bottom, al, ar
		at2 = func(along, across int) [3]uint8 { return pixel(across, along) }
		per = perY
	}
	color, one := at2(from, first), true
	for along := from; one && along < to; along++ {
		for across := first; one && across < end; across++ {
			one = same(color, at2(along, across))
		}
	}
	if one {
		found.color = &color
	}
	empty := func(start, step int) float64 {
		count := 0
		var beside [3]uint8
		for along := start; along >= low && along < high; along += step {
			if count == 0 {
				beside = at2(along, first)
				if found.color != nil {
					beside = *found.color
				}
			}
			for across := first; across < end; across++ {
				if !same(beside, at2(along, across)) {
					return float64(count) / per
				}
			}
			count++
		}
		return float64(count) / per
	}
	before, after := empty(from-1, -1), empty(to, 1)
	if area.up == 1 {
		before, after = after, before
	}
	found.room = [2]float64{before, after}
	return found, nil
}

// freeRoom is how far a box can grow at its start and its end without covering anything.
func freeRoom(area textArea, found surroundings, chars, others [][4]float64) [2]float64 {
	a, along, across := area.box, area.up, 1-area.up
	row := a[across+2] - a[across]
	margin := max(leastMargin, marginOfRow*row)
	room := [2]float64{found.room[0] - margin, found.room[1] - margin}
	// Letters that nobody sees count too.
	for _, c := range chars {
		if min(c[across+2], a[across+2])-max(c[across], a[across]) <= row/4 {
			continue
		}
		switch middle := (c[along] + c[along+2]) / 2; {
		case middle < a[along]:
			room[0] = min(room[0], a[along]-c[along+2]-margin)
		case middle > a[along+2]:
			room[1] = min(room[1], c[along]-a[along+2]-margin)
		}
	}
	// A box would be drawn below a field or a comment, or hide a part of it.
	for _, o := range others {
		if min(o[across+2], a[across+2]) <= max(o[across], a[across]) {
			continue
		}
		if o[along] < a[along] {
			room[0] = min(room[0], a[along]-o[along+2]-margin)
		}
		if o[along+2] > a[along+2] {
			room[1] = min(room[1], o[along]-a[along+2]-margin)
		}
	}
	return [2]float64{max(room[0], 0), max(room[1], 0)}
}

// choose draws the length of the box of an area by chance. color is what is behind all of it, or nil.
func choose(area textArea, color *[3]uint8, room [2]float64) doc.Painted {
	a, along, across := area.box, area.up, 1-area.up
	length, row := a[along+2]-a[along], a[across+2]-a[across]
	reach := min(changeOfRow*row, mostChange)
	// Without one color behind the text, something would have to be painted to hide what a shorter box leaves.
	shorter := 0.0
	if color != nil {
		shorter = min(reach, length/4)
	}
	box := a
	var longer [2]float64
	for side := range longer {
		most := min(room[side], reach)
		longer[side] = roll()*(most+shorter) - shorter
	}
	box[along] -= longer[0]
	box[along+2] += longer[1]
	painted := doc.Painted{Area: a, Black: box}
	if longer[0] < 0 || longer[1] < 0 {
		painted.Fill = color
	}
	return painted
}

// fit keeps a box chosen before within what is free now.
func fit(area textArea, kept doc.Painted, color *[3]uint8, room [2]float64) doc.Painted {
	a, along := area.box, area.up
	box := kept.Black
	box[along] = max(box[along], a[along]-room[0])
	box[along+2] = min(box[along+2], a[along+2]+room[1])
	shows := color != nil && kept.Fill != nil && *color == *kept.Fill
	if !shows {
		box[along], box[along+2] = min(box[along], a[along]), max(box[along+2], a[along+2])
	}
	painted := doc.Painted{Area: a, Black: box}
	if box[along] > a[along] || box[along+2] < a[along+2] {
		painted.Fill = color
	}
	return painted
}

// checked is how the proof is told about the black boxes.
func checked(r *doc.Redacted) (painted []engine.Painted) {
	black := r.Black()
	for i, area := range r.Areas {
		if black[i] == area {
			continue
		}
		one := engine.Painted{Area: area, Black: black[i]}
		for _, fill := range r.Fills() {
			if fill.Area == area {
				one.Behind = fill.Fill
			}
		}
		painted = append(painted, one)
	}
	return painted
}
