package redact

import (
	"bytes"
	"math"
	"slices"
)

// piece is one step of the new content. Each is written as it was, unless something was removed around it.
type piece struct {
	raw   []byte
	more  any   // *shownText, *clipUse or *drawnPath
	needs slots // what a setting sets, or what something that is shown needs
	kind  kind
}

type kind byte

const (
	isGone kind = iota // here was something in an area
	isShown
	isWritten // text
	isEmpty   // it draws nothing
	isSetting
	isTurn
	isClip
	isSave
	isRestore
	isText
	isTextEnd
	isMove
	isBegin
	isEnd
	isOther
)

// shownText is for text that isn't written as it was, or that can need a place of its own.
type shownText struct {
	parts  Array   // from the first glyph that stays to the last one
	gap    float64 // from the last glyph that stayed to the first of these, in the coordinates of the text
	across float64 // the size of the letters in that direction
	here   matrix  // where the first of these is
}

// slots are the parts of the graphics state.
type slots uint32

const (
	setsFill slots = 1 << iota
	setsStroke
	setsWidth
	setsCap
	setsJoin
	setsMiter
	setsDash
	setsFlat
	setsFont
	setsSpacing
	setsWords
	setsStretch
	setsRise
	setsMode
	setsLeading
	setsPlace // the matrix, the clip, and what depends on them
	setsIntent
	setsFillAlpha
	setsStrokeAlpha
	setsBlend
	setsMask
	setsShape
	setsFillOver
	setsStrokeOver
	setsOver
	setsAdjust
	setsSmooth
	setsKnockout
	setsOther  // never known to be replaced by the next one
	countSlots = iota

	needsStroke = setsStroke | setsWidth | setsCap | setsJoin | setsMiter | setsDash
	needsText   = setsFont | setsSpacing | setsWords | setsStretch | setsRise | setsMode
	needsAlways = setsPlace | setsIntent | setsFillAlpha | setsStrokeAlpha | setsBlend | setsMask | setsShape | setsFillOver |
		setsStrokeOver | setsOver | setsAdjust | setsSmooth | setsKnockout | setsOther | setsFlat
)

var settingSlots = map[keyword]slots{
	"g": setsFill, "rg": setsFill, "k": setsFill, "cs": setsFill, "sc": setsFill, "scn": setsFill,
	"G": setsStroke, "RG": setsStroke, "K": setsStroke, "CS": setsStroke, "SC": setsStroke, "SCN": setsStroke,
	"w": setsWidth, "J": setsCap, "j": setsJoin, "M": setsMiter, "d": setsDash, "i": setsFlat, "ri": setsIntent,
	"Tf": setsFont, "Tc": setsSpacing, "Tw": setsWords, "Tz": setsStretch, "Ts": setsRise, "Tr": setsMode, "TL": setsLeading,
}

var graphicsSlots = map[Name]slots{
	"Type": 0, "LW": setsWidth, "LC": setsCap, "LJ": setsJoin, "ML": setsMiter, "D": setsDash, "FL": setsFlat, "RI": setsIntent,
	"Font": setsFont, "ca": setsFillAlpha, "CA": setsStrokeAlpha, "BM": setsBlend, "SMask": setsMask, "AIS": setsShape,
	"op": setsFillOver, "OP": setsStrokeOver, "OPM": setsOver, "SA": setsAdjust, "SM": setsSmooth, "TK": setsKnockout,
}

// split reads one operator again.
func split(raw []byte) (args []any, op keyword) {
	l := &lexer{src: raw}
	for {
		value, ok, err := l.next(0)
		if err != nil || !ok {
			unsure("an operator that can't be read again")
		}
		if op, isOperator := value.(keyword); isOperator {
			return args, op
		}
		args = append(args, value)
	}
}

// change is a setting, a matrix or a clip that nothing needed so far.
type change struct {
	raw   []byte
	sets  slots
	turn  *matrix
	clip  bool
	epoch int
}

// layer is what is between q and Q.
type layer struct {
	waiting    []*change
	last       [countSlots]*change // what was written for each slot
	known      slots               // what isn't as it was outside of the content
	fill, line []byte              // the color spaces
	leading    float64
}

type opener struct {
	raw  []byte
	kind kind
	open bool // it is in the new content
}

type move struct {
	raw   []byte
	epoch int
	whole bool // it doesn't depend on the last line
}

// writing is the state of the text between BT and ET.
type writing struct {
	line  matrix
	moves []move // since something was shown
	from  matrix // the line before them
	base  matrix // the line in the new content
	on    bool   // the new content is behind the last glyph
}

// tidier writes the content again so that it has only what the things need that are still shown. Moves, settings, clips
// and groups wait until something needs them. Otherwise those that only removed things needed would tell how many letters
// there were and how wide.
type tidier struct {
	*walker
	new     []byte
	layers  []layer
	openers []*opener
	text    *writing
	epoch   int // counts what was removed
	missing slots
	shows   bool
}

// tidied returns what the content needs from outside, and whether it shows anything.
func (w *walker) tidied() *tidier {
	t := &tidier{walker: w, layers: []layer{{leading: w.began.leading}}}
	if w.depth == 0 {
		t.layers[0].known = math.MaxUint32
	}
	for i := range w.out {
		t.piece(&w.out[i])
	}
	return t
}

func (t *tidier) top() *layer { return &t.layers[len(t.layers)-1] }

func (t *tidier) put(raw []byte) {
	if t.new = append(append(t.new, raw...), '\n'); len(t.new) > 2*maxContent {
		unsure("the new content is too long")
	}
}

func (t *tidier) piece(p *piece) {
	t.spend(1)
	switch p.kind {
	case isGone:
		t.epoch++
	case isSetting:
		t.setting(p)
	case isTurn:
		args, _ := split(p.raw)
		t.wait(&change{raw: p.raw, sets: setsPlace, turn: (*matrix)(floats(args))})
	case isClip:
		raw := p.raw
		if used, ok := p.more.(*clipUse); ok {
			if raw = used.needed(raw); raw == nil {
				t.epoch++
				return
			}
		}
		t.wait(&change{raw: raw, sets: setsPlace, clip: true})
	case isSave:
		next := *t.top()
		t.spend(1 + len(next.waiting))
		next.waiting = slices.Clone(next.waiting)
		t.layers = append(t.layers, next)
		t.openers = append(t.openers, &opener{raw: p.raw, kind: isSave})
	case isBegin:
		t.openers = append(t.openers, &opener{raw: p.raw, kind: isBegin})
	case isText:
		t.text = &writing{line: identity, base: identity}
		t.openers = append(t.openers, &opener{raw: p.raw, kind: isText})
	case isRestore:
		t.layers = t.layers[:len(t.layers)-1]
		t.end(isSave, p.raw)
	case isEnd:
		t.end(isBegin, p.raw)
	case isTextEnd:
		t.end(isText, p.raw)
		t.text = nil
	case isMove:
		t.move(p)
	case isShown, isWritten:
		t.show(p)
	}
}

func (t *tidier) end(kind kind, raw []byte) {
	i := len(t.openers) - 1
	for ; i >= 0 && t.openers[i].kind != kind; i-- {
	}
	if i < 0 {
		return
	}
	if t.openers[i].open {
		if kind == isSave {
			t.pause()
		}
		t.put(raw)
	}
	t.openers = slices.Delete(t.openers, i, i+1)
}

// pause ends the text in the new content, for what can't be inside of it.
func (t *tidier) pause() {
	for _, o := range t.openers {
		if o.kind == isText && o.open {
			t.put([]byte("ET"))
			o.open, t.text.on = false, false
		}
	}
}

func (t *tidier) setting(p *piece) {
	l := t.top()
	c := &change{raw: p.raw, sets: p.needs}
	args, op := split(p.raw)
	space, spaceOf := &l.fill, map[keyword]string{"g": "/DeviceGray cs", "rg": "/DeviceRGB cs", "k": "/DeviceCMYK cs"}
	if p.needs == setsStroke {
		space, spaceOf = &l.line, map[keyword]string{"G": "/DeviceGray CS", "RG": "/DeviceRGB CS", "K": "/DeviceCMYK CS"}
	}
	switch op {
	case "TL":
		l.leading = args[0].(float64)
		l.known |= setsLeading
		return
	case "g", "rg", "k", "G", "RG", "K":
		*space = []byte(spaceOf[op])
	case "cs", "CS":
		*space = p.raw
	case "sc", "scn", "SC", "SCN":
		if *space != nil {
			c.raw = slices.Concat(*space, []byte(" "), p.raw)
		} else {
			t.missing |= p.needs &^ l.known
		}
	}
	t.wait(c)
}

func (t *tidier) wait(c *change) {
	l := t.top()
	c.epoch = t.epoch
	l.known |= c.sets
	t.spend(len(l.waiting))
	anew := c.sets &^ (setsPlace | setsOther)
	l.waiting = slices.DeleteFunc(l.waiting, func(old *change) bool {
		sets := old.sets &^ setsPlace
		return sets != 0 && (sets&^anew == 0 || bytes.Equal(old.raw, c.raw))
	})
	l.waiting = t.joined(append(l.waiting, c))
}

// joined puts a matrix that only removed things needed together with the next one.
func (t *tidier) joined(waiting []*change) []*change {
	last := -1
	for i := 0; i < len(waiting); i++ {
		c := waiting[i]
		if c.sets&setsPlace == 0 {
			continue
		}
		if last < 0 || c.turn == nil || waiting[last].turn == nil || waiting[last].epoch == t.epoch {
			last = i
			continue
		}
		m := c.turn.then(*waiting[last].turn)
		waiting = slices.Clone(waiting)
		waiting[i] = &change{raw: appendMatrix(m, "cm"), sets: setsPlace, turn: &m, epoch: -1}
		waiting = slices.Delete(waiting, last, last+1)
		if i--; m.near(identity) {
			waiting = slices.Delete(waiting, i, i+1)
			i--
			for last--; last >= 0 && waiting[last].sets&setsPlace == 0; last-- {
			}
			continue
		}
		last = i
	}
	return waiting
}

func (t *tidier) move(p *piece) {
	args, op := split(p.raw)
	n, l, text := floats(args), t.top(), t.text
	next := move{raw: p.raw, epoch: t.epoch}
	by := func(x, y float64) matrix { return matrix{1, 0, 0, 1, x, y}.then(text.line) }
	var line matrix
	switch op {
	case "Tm":
		line, next.whole = matrix(n), true
	case "T*":
		t.missing |= setsLeading &^ l.known
		line = by(0, -l.leading)
		next.raw = append(appendNumber([]byte("0 "), -l.leading, 9), " Td"...)
	case "TD":
		l.leading = -n[1]
		l.known |= setsLeading
		line = by(n[0], n[1])
		next.raw = append(slices.Clone(p.raw[:len(p.raw)-2]), "Td"...)
	default:
		line = by(n[0], n[1])
	}
	if len(text.moves) == 0 {
		text.from = text.line
	}
	text.line, text.moves = line, append(text.moves, next)
}

// show writes something that is shown behind all that it needs.
func (t *tidier) show(p *piece) {
	t.shows = true
	needs, writes := p.needs|needsAlways, p.kind == isWritten
	l := t.top()
	t.missing |= needs &^ l.known
	l.waiting = t.joined(l.waiting)
	raw := p.raw
	if path, ok := p.more.(*drawnPath); ok {
		if x, y, ok := l.onlyMoved(); ok {
			raw, needs = path.by(x, y), needs&^setsPlace
		}
	}
	place := slices.ContainsFunc(l.waiting, func(c *change) bool { return c.sets&setsPlace != 0 })
	groups, text := false, -1
	for i, o := range t.openers {
		if o.kind == isText {
			text = i
		}
		groups = groups || o.kind == isSave && !o.open
	}
	if place || groups || !writes {
		t.pause()
	}
	if groups && text >= 0 {
		o := t.openers[text]
		t.openers = append(slices.Delete(t.openers, text, text+1), o)
	}
	level := 0
	for _, o := range t.openers {
		if o.kind == isSave {
			level++
		}
		if o.open || o.kind == isText && !writes {
			continue
		}
		switch o.kind {
		case isSave:
			t.flushOutside(level-1, needs)
		case isText:
			t.flush(needs)
			t.text.base, t.text.on = identity, false
		}
		t.put(o.raw)
		if o.kind == isBegin {
			t.uses(o.raw)
		}
		o.open = true
	}
	t.flush(needs)
	if needs&setsLeading != 0 {
		t.put(append(appendNumber(nil, l.leading, 9), " TL"...))
	}
	if writes {
		t.write(p)
	} else {
		t.put(raw)
		t.named(raw)
	}
}

// onlyMoved tells how far the matrices that wait move things, when they do nothing else.
func (l *layer) onlyMoved() (x, y float64, ok bool) {
	for _, c := range l.waiting {
		if c.sets&setsPlace == 0 {
			continue
		}
		if c.turn == nil || (matrix{c.turn[0], c.turn[1], c.turn[2], c.turn[3]}) != identity {
			return 0, 0, false
		}
		x, y = x+c.turn[4], y+c.turn[5]
	}
	return x, y, true
}

func taken(waiting []*change, needs slots) []bool {
	take := make([]bool, len(waiting))
	for i := len(waiting) - 1; i >= 0; i-- {
		if waiting[i].sets&needs != 0 {
			take[i] = true
			needs |= waiting[i].sets
		}
	}
	return take
}

func (t *tidier) flush(needs slots) {
	l := t.top()
	if len(l.waiting) == 0 {
		return
	}
	t.spend(len(l.waiting))
	take := taken(l.waiting, needs)
	var left []*change
	for i, c := range l.waiting {
		if take[i] {
			t.writeChange(c, len(t.layers)-1)
		} else {
			left = append(left, c)
		}
	}
	l.waiting = left
}

// flushOutside writes what is needed and was set in front of a group there, so that the next group needn't have it again.
func (t *tidier) flushOutside(level int, needs slots) {
	outer, inner := &t.layers[level], t.top()
	t.spend(len(outer.waiting) + len(inner.waiting))
	wanted := map[*change]bool{}
	for i, take := range taken(inner.waiting, needs) {
		wanted[inner.waiting[i]] = take
	}
	var left []*change
	written := map[*change]bool{}
	kept := slots(0)
	for _, c := range outer.waiting {
		if wanted[c] && kept&c.sets == 0 {
			t.writeChange(c, level)
			written[c] = true
			continue
		}
		left = append(left, c)
		kept |= c.sets
	}
	outer.waiting = left
	for i := level + 1; i < len(t.layers); i++ {
		t.spend(len(t.layers[i].waiting))
		t.layers[i].waiting = slices.DeleteFunc(t.layers[i].waiting, func(c *change) bool { return written[c] })
	}
}

func (t *tidier) writeChange(c *change, level int) {
	if c.turn != nil || c.clip {
		t.put(c.raw)
		return
	}
	anew := c.sets&(setsPlace|setsOther) != 0
	for i := range countSlots {
		if c.sets&(1<<i) != 0 {
			last := t.layers[level].last[i]
			anew = anew || last == nil || !bytes.Equal(last.raw, c.raw)
			for j := level; j < len(t.layers); j++ {
				t.layers[j].last[i] = c
			}
		}
	}
	if anew {
		t.put(c.raw)
		t.uses(c.raw)
	}
}

// write shows text at its place.
func (t *tidier) write(p *piece) {
	text := t.text
	s, _ := p.more.(*shownText)
	place, gap := text.line, 0.0
	if s != nil {
		place, gap = s.here, s.gap
	}
	moves := text.moves
	same := len(moves) > 0 && (moves[0].whole || text.base == text.from) &&
		!slices.ContainsFunc(moves, func(m move) bool { return m.epoch != t.epoch })
	switch {
	case same:
		for _, m := range moves {
			t.put(m.raw)
		}
		text.base = text.line
	case len(moves) == 0 && text.on:
	default:
		gap = 0
		if text.on || !place.near(identity) || text.base != identity {
			t.put(appendMatrix(place, "Tm"))
		}
		text.base = place
	}
	text.moves, text.on = nil, true
	if s == nil {
		t.put(p.raw)
		return
	}
	parts := s.parts
	if gap != 0 {
		if s.across == 0 {
			unsure("removed text in front of text without a size")
		}
		parts = append(Array{-gap * 1000 / s.across}, parts...)
	}
	t.put(append(appendValue(nil, parts), " TJ"...))
}

// uses keeps in the resources what operators name.
func (w *walker) uses(raw []byte) {
	if bytes.IndexByte(raw, '/') < 0 {
		return
	}
	l := &lexer{src: raw}
	var names []Name
	for {
		value, ok, err := l.next(0)
		if err != nil || !ok {
			return
		}
		op, isOperator := value.(keyword)
		if !isOperator {
			name, _ := value.(Name)
			names = append(names, name)
			continue
		}
		if len(names) > 0 {
			w.use(op, names)
		}
		names = nil
	}
}

func (w *walker) use(op keyword, names []Name) {
	name := names[len(names)-1]
	if op == "Tf" {
		w.scope.font(names[0]).set = true
	}
	if name == "" {
		return
	}
	switch op {
	case "gs":
		w.scope.use("ExtGState", name)
	case "cs", "CS":
		w.scope.use("ColorSpace", name)
	case "sc", "scn", "SC", "SCN":
		w.scope.use("Pattern", name)
	case "sh":
		w.scope.use("Shading", name)
	case "Do":
		w.scope.use("XObject", name)
	case "BDC", "DP":
		w.scope.use("Properties", name)
	}
}

// named is uses for what is shown, which can be long.
func (w *walker) named(raw []byte) {
	if bytes.HasSuffix(raw, []byte("Do")) || bytes.HasSuffix(raw, []byte("sh")) {
		w.uses(raw)
	}
}

func floats(args []any) (numbers []float64) {
	for _, arg := range args {
		if number, ok := arg.(float64); ok {
			numbers = append(numbers, number)
		}
	}
	return numbers
}

func appendMatrix(m matrix, op string) []byte {
	var out []byte
	for _, number := range m {
		out = append(appendNumber(out, number, 9), ' ')
	}
	return append(out, op...)
}

func (m matrix) near(o matrix) bool {
	for i := range m {
		if math.Abs(m[i]-o[i]) > 1e-9 {
			return false
		}
	}
	return true
}
