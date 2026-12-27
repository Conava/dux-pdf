package redact

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
)

// Moves are the places where a page moves more than once before it shows something.
type Moves map[[sha256.Size]byte]bool

// MovesOf goes through the content of a page and of its forms.
func MovesOf(ctx context.Context, page Page) (moves Moves, err error) {
	c := &idleCheck{run: newRun(ctx, page), found: Moves{}}
	defer func() { err = c.ended(recover(), err) }()
	c.wholePage(page)
	return c.found, nil
}

// CheckIdle looks for traces of what was removed from a page. Everything that the content sets has to be needed by
// something that it shows, and more than one move in front of it has to be as in the page before. A letter that is gone
// would leave its own move. Of the images that meet an area nothing may be left that a clip hides. Next to an area that
// had text nothing may start or end that is drawn for a part of it.
func CheckIdle(ctx context.Context, made Page, areas []Area, words []Words, before Moves) (err error) {
	c := &idleCheck{run: newRun(ctx, made), before: before, strict: true}
	c.areas = areas
	defer func() { err = c.ended(recover(), err) }()
	for _, area := range areas {
		if m, ok := newMark(area); ok {
			c.marks = append(c.marks, m)
		}
	}
	c.wholePage(made)
	for _, one := range words {
		c.besideText(one)
	}
	return nil
}

type idleCheck struct {
	*run
	strict bool
	found  Moves
	before Moves
	texts  []String
	lines  []idlePart // of all drawings
}

// idlePart is a part of a path. It is straight when it is only a line along the page or a box.
type idlePart struct {
	rect
	straight bool
	corners  []point
}

func (p *idlePart) add(q point) {
	if p.rect = p.with(q); len(p.corners) > 5 {
		return
	}
	p.corners = append(p.corners, q)
	missing := slices.ContainsFunc(p.rect.corners(), func(c point) bool {
		return !slices.ContainsFunc(p.corners, func(q point) bool { return math.Abs(q.x-c.x) < 1e-3 && math.Abs(q.y-c.y) < 1e-3 })
	})
	p.straight = !missing && len(p.corners) <= 5
}

// idleLayer is what is between q and Q, or the content itself.
type idleLayer struct {
	sets  map[string]string // settings that nothing used so far, and what can use them
	at    matrix
	seen  rect
	clips []*shape // exactly
	lead  float64
	thick float64
}

type idleGroup struct {
	op    keyword
	shows bool
	turns []string // that waited in front of it
}

type idleContent struct {
	*idleCheck
	lists  Dict
	layers []*idleLayer
	groups []*idleGroup
	shows  bool
	space  bool     // the last setting is a color space
	turns  []string // matrices since something was shown or clipped
	moves  []string // of text since something was shown
	path   rect
	drawn  pathState
	parts  []idlePart // of the path
	clips  bool
}

func (c *idleCheck) idle(what string) {
	if c.strict {
		panic(failure{fmt.Errorf("%w: %s", ErrTells, what)})
	}
}

func (c *idleCheck) wholePage(page Page) {
	content, joints := c.contents(page.Contents)
	c.content(content, joints, c.dict(page.Resources), identity, c.page, nil, 0)
}

func (c *idleCheck) content(content []byte, joints []int, resources Dict, at matrix, seen rect, clips []*shape, depth int) (shows bool) {
	if depth > maxDepth {
		unsure("too many forms in each other")
	}
	i := &idleContent{idleCheck: c, lists: resources, path: nowhere}
	i.layers = []*idleLayer{{sets: map[string]string{}, at: at, seen: seen, clips: clips, thick: 1}}
	l := &lexer{src: content, joints: joints}
	var args []any
	for {
		value, ok, err := l.next(0)
		if err != nil {
			unsure("the content has %s", err.Error())
		}
		c.spend(1)
		if !ok {
			break
		}
		op, isOperator := value.(keyword)
		switch {
		case !isOperator:
			if args = append(args, value); len(args) > maxOperands {
				unsure("too many operands")
			}
			continue
		case op == "BI" && len(args) == 0:
			if _, _, ok := c.inlineData(l, nil, true); !ok {
				unsure("a damaged image in the content")
			}
			i.shown("")
		case !fits(operators[op], args):
			unsure("an operator with the wrong operands")
		default:
			i.operator(op, args, depth)
		}
		args = args[:0]
	}
	i.unused()
	return i.shows
}

func (i *idleContent) top() *idleLayer { return i.layers[len(i.layers)-1] }

func (i *idleContent) unused() {
	if len(i.top().sets) > 0 {
		i.idle("a setting that nothing uses")
	}
}

func (i *idleContent) operator(op keyword, args []any, depth int) {
	n := floats(args)
	g := i.top()
	point := func(k int) {
		p := g.at.apply(point{n[k], n[k+1]})
		i.path = i.path.with(p)
		if last := len(i.parts) - 1; last >= 0 {
			i.parts[last].add(p)
		}
	}
	switch op {
	case "m", "l", "c", "v", "y", "h", "re":
		if i.strict && (op == "m" || op == "re" || len(i.drawn.parts) > 0) {
			i.drawn.build(op, n)
		}
	}
	afterSpace := i.space
	i.space = false
	switch op {
	case "q", "BT", "BDC", "BMC":
		i.spend(len(i.turns))
		i.groups = append(i.groups, &idleGroup{op: op, turns: slices.Clone(i.turns)})
		if len(args) > 0 {
			i.describes(args, i.lists)
		}
		switch op {
		case "BT":
			i.moves = nil
		case "q":
			next := *g
			next.sets = map[string]string{}
			i.layers = append(i.layers, &next)
		}
	case "Q", "ET", "EMC":
		i.end(op)
	case "cm":
		g.at = matrix(n).then(g.at)
		i.turns = append(i.turns, fmt.Sprintf("%.4f", n))
	case "Tm":
		i.moves = append(i.moves, fmt.Sprintf("%.4f", n))
	case "Td", "TD", "T*", "'", `"`:
		switch op {
		case "TD":
			g.lead = -n[1]
			fallthrough
		case "Td":
			i.moves = append(i.moves, fmt.Sprintf("%.4f", n))
		default:
			i.idle("a new line without its height")
			i.moves = append(i.moves, fmt.Sprintf("%.4f", []float64{0, -g.lead + 0}))
		}
		if len(args) > 0 {
			if text, ok := args[len(args)-1].(String); ok && len(text) > 0 {
				i.shown("text")
			}
		}
	case "TL":
		i.set("TL", "form")
		g.lead = n[0]
	case "Tj":
		if len(args[0].(String)) > 0 {
			i.shown("text")
		}
	case "TJ":
		list := args[0].(Array)
		if len(list) == 0 {
			return
		}
		if _, isNumber := list[len(list)-1].(float64); isNumber {
			i.idle("a gap in front of nothing")
		}
		if slices.ContainsFunc(list, func(part any) bool { text, _ := part.(String); return len(text) > 0 }) {
			i.shown("text")
		}
	case "Tc", "Tw", "Tz", "Ts", "Tr", "Tf":
		i.set(string(op), "text")
	case "g", "rg", "k", "sc", "scn":
		if !afterSpace {
			i.set("fill", "fill text")
		}
	case "cs":
		i.set("fill", "fill text")
		i.space = true
	case "G", "RG", "K", "SC", "SCN":
		if !afterSpace {
			i.set("line", "line text")
		}
	case "CS":
		i.set("line", "line text")
		i.space = true
	case "w", "J", "j", "M", "d":
		if op == "w" {
			g.thick = n[0]
		}
		i.set(string(op), "line text")
	case "gs":
		i.set("gs "+string(args[0].(Name)), "fill line text")
	case "MP", "DP":
		i.describes(args, i.lists)
		i.idle("a note in the content")
	case "m":
		i.parts = append(i.parts, idlePart{rect: nowhere})
		point(0)
	case "l":
		point(0)
	case "c":
		point(0)
		point(2)
		point(4)
	case "v", "y":
		point(0)
		point(2)
	case "re":
		box := g.at.box(rect{n[0], n[1], n[0] + n[2], n[1] + n[3]}.sorted())
		i.path, i.parts = i.path.union(box), append(i.parts, idlePart{rect: box, straight: g.at.upright()})
	case "W", "W*":
		i.clips, i.drawn.clip = true, op
	case "f", "F", "f*", "S", "s", "B", "B*", "b", "b*", "n":
		switch op {
		case "f", "F", "f*":
			i.shown("fill")
		case "S", "s":
			i.shown("line")
		case "n":
		default:
			i.shown("fill line")
		}
		if i.clips {
			i.moved(&i.turns)
			g.seen = g.seen.common(i.path)
			g.clips = i.clipped(g.clips, i.drawn.parts, g.at, i.drawn.clip == "W*")
		} else if op == "n" {
			i.idle("a path that isn't drawn")
		}
		if i.strict && op != "n" {
			by := 0.0
			if op[0] != 'f' && op != "F" {
				by = g.thick * g.at.scale() / 2
			}
			i.spend(len(i.parts))
			for _, part := range i.parts {
				// Only the height counts. The ends of a line don't reach further.
				if part.y1-part.y0 < part.x1-part.x0 {
					part.rect = rect{part.x0, part.y0 - by, part.x1, part.y1 + by}
				} else {
					part.rect = rect{part.x0 - by, part.y0, part.x1 + by, part.y1}
				}
				i.lines = append(i.lines, part)
			}
		}
		i.clips, i.path, i.parts, i.drawn = false, nowhere, nil, pathState{}
	case "sh":
		i.shown("")
	case "Do":
		i.external(args[0].(Name), depth)
	}
}

// set notes that something has to be shown now that is one of uses.
func (i *idleContent) set(what, uses string) {
	i.unusedOnly(what)
	i.top().sets[what] = uses
}

func (i *idleContent) unusedOnly(what string) {
	if _, waits := i.top().sets[what]; waits {
		i.idle("a setting that nothing uses")
	}
}

// shown says that something is drawn which needs settings of this kind, or of any.
func (i *idleContent) shown(kind string) {
	i.shows = true
	for _, g := range i.groups {
		g.shows = true
	}
	for _, layer := range i.layers {
		maps.DeleteFunc(layer.sets, func(_, uses string) bool {
			return kind == "" || slices.ContainsFunc(strings.Fields(kind), func(k string) bool { return strings.Contains(uses, k) })
		})
	}
	i.moved(&i.turns)
	if kind == "text" {
		i.moved(&i.moves)
	}
}

func (i *idleContent) moved(moves *[]string) {
	if len(*moves) > 1 {
		all := sha256.Sum256([]byte(strings.Join(*moves, "\n")))
		if i.found != nil {
			i.found[all] = true
		} else if !i.before[all] {
			i.idle("a move to where nothing is")
		}
	}
	*moves = nil
}

func (i *idleContent) end(op keyword) {
	k := len(i.groups) - 1
	for ; k >= 0; k-- {
		if start := i.groups[k].op; start == map[keyword]keyword{"Q": "q", "ET": "BT"}[op] || op == "EMC" && start[0] == 'B' && start != "BT" {
			break
		}
	}
	if k < 0 {
		return
	}
	if !i.groups[k].shows {
		i.idle("a group without anything")
	}
	ended := i.groups[k]
	i.groups = slices.Delete(i.groups, k, k+1)
	switch op {
	case "ET":
		if len(i.moves) > 0 {
			i.idle("a move without text")
		}
		i.moves = nil
	case "Q":
		i.unused()
		i.layers = i.layers[:len(i.layers)-1]
		if ended.shows && len(i.turns) > 0 {
			i.idle("a matrix without anything")
		}
		if i.turns = nil; !ended.shows {
			i.turns = ended.turns
		}
	}
}

func (i *idleContent) external(name Name, depth int) {
	list, _ := get[Dict](i.run, i.lists["XObject"])
	stream, ok := get[*Stream](i.run, list[name])
	if !ok {
		return
	}
	g := i.top()
	_, isNew := list[name].(*Stream)
	switch i.name(stream.Dict["Subtype"]) {
	case "Image":
		if box := g.at.box(rect{0, 0, 1, 1}); i.strict && i.near(box) {
			i.cropped(stream, g.at, g.seen, g.clips)
		}
		i.shown("")
	case "Form":
		if i.strict && !isNew {
			i.shown("")
			return
		}
		at := g.at
		if m, ok := i.numbers(stream.Dict["Matrix"], 6); ok {
			at = matrix(m).then(at)
		}
		seen, clips := g.seen, g.clips
		if box, ok := i.numbers(stream.Dict["BBox"], 4); ok {
			frame := rect{box[0], box[1], box[2], box[3]}.sorted()
			seen = seen.common(at.box(frame))
			clips = i.clipped(clips, []subpath{boxPath(frame)}, at, false)
		}
		resources, ok := get[Dict](i.run, stream.Dict["Resources"])
		if !ok {
			resources = i.lists
		}
		content, ok := i.unpacked(list[name], maxContent)
		if !ok {
			unsure("a form that can't be read")
		}
		if i.run.content -= len(content); i.run.content < 0 {
			unsure("the content is too long")
		}
		if i.content(content, nil, resources, at, seen, clips, depth+1) {
			i.shown("")
		} else {
			i.idle("a form without anything")
		}
	}
}

// cropped fails when the part of an image that can't be seen has a picture of its own. The pixels there have to be those
// at the edge. First the clip counts as the box around it.
func (i *idleContent) cropped(stream *Stream, at matrix, seen rect, clips []*shape) {
	back, ok := at.inverse()
	if !ok || seen.empty() {
		i.idle("an image that nobody sees")
		return
	}
	p := i.picture(stream, false)
	photo := p.lines != nil || p.quality > 0
	p.exact()
	if i.uncovered(stream, p, photo, at, clips) {
		i.idle("a part of an image that nobody sees")
	}
	inner := back.box(seen.finite())
	w, h := float64(p.width), float64(p.height)
	const around = 1
	x0, x1 := int(max(math.Floor(inner.x0*w)-around, 0)), int(min(math.Ceil(inner.x1*w)+around, w))
	y0, y1 := int(max(math.Floor((1-inner.y1)*h)-around, 0)), int(min(math.Ceil((1-inner.y0)*h)+around, h))
	if x0 >= x1 || y0 >= y1 {
		i.idle("an image that nobody sees")
		return
	}
	i.spend(p.height * (1 + p.width/8))
	away, count := 0, 0
	for y := range p.height {
		row, edge := p.data[y*p.row:][:p.row], p.data[min(max(y, y0), y1-1)*p.row:][:p.row]
		for x := range p.width {
			if x >= x0 && x < x1 && y >= y0 && y < y1 {
				continue
			}
			count++
			for c := range p.colors {
				a, b := p.value(row, x*p.colors+c), p.value(edge, min(max(x, x0), x1-1)*p.colors+c)
				away += int(max(a, b) - min(a, b))
			}
		}
	}
	const mostAway = 12 // on average, since a JPEG isn't exact
	if away > 0 && (!photo || away > mostAway*count*p.colors) {
		i.idle("a part of an image that nobody sees")
	}
}

// clipped adds a clip in its exact shape.
func (c *idleCheck) clipped(clips []*shape, path []subpath, at matrix, evenOdd bool) []*shape {
	if !c.strict {
		return nil
	}
	w := &walker{run: c.run, st: state{ctm: at, clip: all, shapes: clips}}
	w.clipTo(path, evenOdd)
	return w.st.shapes
}

// uncovered hides once more what the exact clip and the masks of an image leave nothing of. If that changes much
// anywhere, there was something. Parts of a JPEG are never exactly the same, but all pixels of a small block together are.
func (i *idleContent) uncovered(stream *Stream, p *picture, photo bool, at matrix, clips []*shape) bool {
	w := &walker{run: i.run, st: state{ctm: at, clip: all, shapes: clips}}
	var masks []*picture
	for name, inverse := range map[Name]bool{"SMask": false, "Mask": true} {
		mask, ok := get[*Stream](i.run, stream.Dict[name])
		if !ok {
			continue
		}
		m := i.picture(mask, true)
		m.black = []uint32{0}
		if inverse != i.inverted(mask.Dict) {
			m.black = []uint32{1<<m.depth - 1}
		}
		masks = append(masks, m)
	}
	again := *p
	again.data = slices.Clone(p.data)
	if !w.hide(&again, masks) {
		return true
	}
	if !photo {
		return !bytes.Equal(again.data, p.data)
	}
	const block, most = 8, 24
	i.spend(p.height * (1 + p.width/8))
	for top := 0; top < p.height; top += block {
		away := make([]int, p.width/block+1)
		for y := top; y < min(top+block, p.height); y++ {
			a, b := p.data[y*p.row:][:p.row], again.data[y*p.row:][:p.row]
			for x := range p.width * p.colors {
				from, to := p.value(a, x), again.value(b, x)
				away[x/p.colors/block] += int(max(from, to) - min(from, to))
			}
		}
		if slices.Max(away) > most*block*block*p.colors {
			return true
		}
	}
	return false
}

// besideText fails when a line or a background right at an area ends inside of its width, or when there are several small
// things. A row that is the same all along the line knows nothing about the letters.
func (c *idleCheck) besideText(words Words) {
	area, lines := words.Area.box(), c.lines
	if words.Upright {
		area, lines = area.turned(), slices.Clone(c.lines)
		for i := range lines {
			lines[i].rect = lines[i].turned()
		}
	}
	const side = 1.1
	high := area.y1 - area.y0
	far := min(0.4*high, 12)
	c.spend(len(lines))
	rows := map[[2]float64][]idlePart{}
	for _, l := range lines {
		if l.y0 < area.y0-far || l.y1 > area.y1+far || l.y0 > area.y0 && l.y1 < area.y1 || l.empty() {
			continue
		}
		key := [2]float64{math.Round(l.y0), math.Round(l.y1)}
		rows[key] = append(rows[key], l)
	}
	var others []float64 // where other areas end that touch this one
	c.spend(len(c.areas))
	for _, other := range c.areas {
		box := other.box()
		if words.Upright {
			box = box.turned()
		}
		if box.meets(area.grown(far)) {
			others = append(others, box.x0, box.x1)
		}
	}
	inside := func(x float64) bool {
		return x > area.x0+side && x < area.x1-side && !slices.ContainsFunc(others, func(o float64) bool { return math.Abs(o-x) < side/2 })
	}
	for _, row := range rows {
		slices.SortFunc(row, func(a, b idlePart) int { return cmp.Compare(a.x0, b.x0) })
		ends, small := 0, 0
		for _, l := range row {
			wide, tall := l.x1-l.x0, l.y1-l.y0
			through := l.y0 <= area.y0 && l.y1 >= area.y1
			switch {
			case !inside(l.x0) && !inside(l.x1):
			case l.straight && wide >= 2*tall && l.y0 < area.y1+0.1, l.straight && through:
				ends++
			case tall < 2*wide && l.x0 > area.x0-side && l.x1 < area.x1+side:
				small++
			}
		}
		steady := len(row) >= 5 && row[0].x0 < area.x0 && row[len(row)-1].x1 > area.x1
		for i := 2; i < len(row) && steady; i++ {
			steady = math.Abs(row[i].x0-2*row[i-1].x0+row[i-2].x0) < 0.2
		}
		if (ends > 0 || small > 1) && !steady {
			c.idle("a drawing for a part of the removed text")
		}
	}
}
