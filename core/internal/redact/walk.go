package redact

import (
	"bytes"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode/utf16"
)

// operators has the types of the operands: number, Name, string, array, properties, and color for any numbers with or
// without a name behind them.
var operators = map[keyword]string{
	"b": "", "B": "", "b*": "", "B*": "", "BDC": "Np", "BMC": "N", "BT": "", "BX": "", "c": "nnnnnn", "cm": "nnnnnn",
	"CS": "N", "cs": "N", "d": "an", "Do": "N", "DP": "Np", "EMC": "", "ET": "", "EX": "", "f": "", "F": "", "f*": "",
	"G": "n", "g": "n", "gs": "N", "h": "", "i": "n", "j": "n", "J": "n", "K": "nnnn", "k": "nnnn", "l": "nn", "m": "nn",
	"M": "n", "MP": "N", "n": "", "q": "", "Q": "", "re": "nnnn", "RG": "nnn", "rg": "nnn", "ri": "N", "s": "", "S": "",
	"SC": "c", "sc": "c", "SCN": "c", "scn": "c", "sh": "N", "T*": "", "Tc": "n", "Td": "nn", "TD": "nn", "Tf": "Nn",
	"Tj": "s", "TJ": "a", "TL": "n", "Tm": "nnnnnn", "Tr": "n", "Ts": "n", "Tw": "n", "Tz": "n", "v": "nnnn", "w": "n",
	"W": "", "W*": "", "y": "nnnn", "'": "s", `"`: "nns", "d0": "nn", "d1": "nnnnnn",
}

const maxOperands = 64

func fits(kind string, args []any) bool {
	if kind == "c" {
		if count := len(args); count > 0 {
			if _, ok := args[count-1].(Name); ok {
				args = args[:count-1]
			}
		}
		return !slices.ContainsFunc(args, func(arg any) bool { _, ok := arg.(float64); return !ok })
	}
	if len(kind) != len(args) {
		return false
	}
	for i, arg := range args {
		ok := false
		switch kind[i] {
		case 'n':
			_, ok = arg.(float64)
		case 'N':
			_, ok = arg.(Name)
		case 's':
			_, ok = arg.(String)
		case 'a':
			_, ok = arg.(Array)
		case 'p':
			if _, ok = arg.(Name); !ok {
				_, ok = arg.(Dict)
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

type state struct {
	ctm                    matrix
	clip                   rect // on the page, at least as large as what is really visible
	font                   *fontUse
	size, stretch, spacing float64
	wordSpacing, rise      float64
	leading                float64
	mode                   float64
	thickness, opacity     float64
	dash                   Array
	phase                  float64
	// The color is a pattern that could show or hide something.
	fillOdd, strokeOdd bool
	shapes             []*shape   // the clips
	uses               []*clipUse // those that meet an area
	reaches            bool       // an area meets what the clips leave
	unseen             bool       // nothing can be seen here at all
	fill, line         string     // the operators that set the colors
	set                Name       // the last list of settings
}

// tight is content that sets only what it needs.
type tight struct {
	body []byte
	used usedNames
}

type saved struct {
	state
	text textState
}

// walker goes through one content stream and writes it again.
type walker struct {
	*run
	scope   *scope
	joints  []int
	depth   int
	st      state
	stack   []saved
	path    pathState
	text    textState
	marked  []*marked
	out     []piece
	began   state
	waiting []*drawing
	body    []byte // the new content
	needs   slots  // what it takes from outside
	tight   *tight
	shows   bool
	changed bool // it can't stay as it was
	hit     bool // something was in an area
	at      matrix
	frame   rect     // of the form, in its own coordinates
	used    *clipUse // the same as a clip
}

func (w *walker) emit(raw []byte) { w.step(piece{raw: raw, kind: isOther}) }

func (w *walker) step(p piece) { w.out = append(w.out, p) }

// touched notes that something here was in an area.
func (w *walker) touched() {
	w.changed, w.hit = true, true
	w.step(piece{kind: isGone})
	for _, m := range w.marked {
		m.touched = true
	}
}

func (w *walker) walk(content []byte) {
	w.began = w.st
	l := &lexer{src: content, joints: w.joints}
	var args []any
	start, comments := 0, 0
	for {
		l.skipSpace()
		if len(args) == 0 {
			start, comments = l.at, l.comments
		}
		value, ok, err := l.next(0)
		if err != nil {
			unsure("the content has %s", err.Error())
		}
		w.spend(1 + (l.at-start)>>8)
		if !ok {
			break
		}
		op, isOperator := value.(keyword)
		if !isOperator {
			if args = append(args, value); len(args) > maxOperands {
				unsure("too many operands")
			}
			continue
		}
		if op == "BI" && len(args) == 0 {
			w.inlineImage(l)
			continue
		}
		kind, known := operators[op]
		if !known {
			unsure("an unknown operator")
		}
		if !fits(kind, args) {
			unsure("an operator with the wrong operands")
		}
		raw := content[start:l.at]
		if comments != l.comments {
			raw = nil
			for _, arg := range args {
				raw = append(appendValue(raw, arg), ' ')
			}
			raw = append(raw, op...)
		}
		w.operator(op, args, raw)
		args = args[:0]
	}
	w.finish()
}

func (w *walker) finish() {
	if w.text.on {
		w.step(piece{raw: []byte("ET"), kind: isTextEnd})
	}
	for len(w.marked) > 0 {
		w.endMarked()
		w.step(piece{raw: []byte("EMC"), kind: isEnd})
	}
	for range w.stack {
		w.step(piece{raw: []byte("Q"), kind: isRestore})
	}
	if len(w.marks) == 0 {
		return
	}
	w.besideText()
	if w.hit || w.depth > 0 {
		t := w.tidied()
		w.needs, w.shows = t.missing&^setsLeading, t.shows
		if !w.hit {
			w.needs = t.missing // the height of lines is only known to content that stays as it was
		}
		if w.hit {
			w.body, w.out = t.new, nil
			return
		}
		w.tight = &tight{t.new, w.scope.takeUsed()}
	}
	for i := range w.out {
		if p := &w.out[i]; p.kind == isSetting || p.kind == isBegin {
			w.uses(p.raw)
		} else if p.kind != isGone && len(p.raw) > 0 {
			w.named(p.raw)
		}
	}
}

func (w *walker) written() []byte {
	if w.hit && len(w.body) == 0 {
		return []byte{}
	}
	if w.hit {
		return slices.Concat([]byte("q\n"), w.body, []byte("Q\n"))
	}
	size := 4
	for i := range w.out {
		size += len(w.out[i].raw) + 1
	}
	out := append(make([]byte, 0, size), "q\n"...)
	for i := range w.out {
		if raw := w.out[i].raw; raw != nil {
			out = append(append(out, raw...), '\n')
		}
	}
	return append(out, "Q\n"...)
}

func (w *walker) operator(op keyword, args []any, raw []byte) {
	numbers := make([]float64, 0, 6)
	for _, arg := range args {
		if number, ok := arg.(float64); ok {
			numbers = append(numbers, number)
		}
	}
	kind := isOther
	needs := slots(0)
	if len(w.path.raw) > 0 && (op == "cm" || op == "q" || op == "Q" || op == "BT" || op == "ET" || op == "Do" || op == "gs") {
		unsure("a drawing with something else inside")
	}
	switch op {
	case "m", "l", "c", "v", "y", "h", "re":
		w.path.build(op, numbers)
		w.path.raw = append(append(w.path.raw, raw...), '\n')
		return
	case "W", "W*":
		w.path.clip = op
		return
	case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*", "n":
		w.interrupts()
		w.paint(op)
		return
	case "q":
		if len(w.stack) > 10_000 {
			unsure("too many saved states")
		}
		w.stack = append(w.stack, saved{w.st, w.text})
		w.interrupts()
		kind = isSave
	case "Q":
		if !w.restore() {
			return
		}
		w.interrupts()
		kind = isRestore
	case "cm":
		w.st.ctm = matrix(numbers).then(w.st.ctm)
		w.interrupts()
		kind = isTurn
	case "d":
		w.st.dash, w.st.phase = args[0].(Array), numbers[0]
	case "w":
		w.st.thickness = math.Abs(numbers[0])
	case "gs":
		w.graphics(args[0].(Name), raw)
		return
	case "g", "rg", "k", "cs":
		w.st.fillOdd = false
	case "G", "RG", "K", "CS":
		w.st.strokeOdd = false
	case "sc", "scn":
		w.st.fillOdd = w.oddColor(args)
	case "SC", "SCN":
		w.st.strokeOdd = w.oddColor(args)
	case "sh":
		w.interrupts()
		w.shade(args[0].(Name))
		w.noteShown(all)
		kind = isShown
	case "Do":
		w.interrupts()
		w.external(args[0].(Name), raw)
		return
	case "MP":
		raw = appendValue(nil, neutralTag(args[0].(Name)))
		raw = append(raw, " MP"...)
	case "BDC", "BMC":
		if op == "BMC" {
			raw = append(appendValue(nil, neutralTag(args[0].(Name))), " BMC"...)
		}
		w.beginMarked(op, args)
		kind = isBegin
	case "EMC":
		if len(w.marked) == 0 {
			return
		}
		w.endMarked()
		kind = isEnd
	case "DP":
		p := w.properties(args, false)
		w.uses(p.operator("DP"))
		w.emit(p.operator("DP"))
		return
	case "d0", "d1":
		return
	case "BT":
		w.textOperator(op, args, numbers, raw)
		kind = isText
	case "ET":
		w.textOperator(op, args, numbers, raw)
		kind = isTextEnd
	case "Td", "TD", "Tm", "T*":
		w.textOperator(op, args, numbers, raw)
		kind = isMove
	default:
		if w.textOperator(op, args, numbers, raw) {
			return
		}
	}
	if sets, ok := settingSlots[op]; ok {
		kind, needs = isSetting, sets
		w.colored(op, sets, raw)
	}
	w.step(piece{raw: raw, kind: kind, needs: needs})
}

// colored notes how the color was set, only to tell drawings with the same look from others.
func (w *walker) colored(op keyword, sets slots, raw []byte) {
	color := &w.st.fill
	switch sets {
	case setsFill:
	case setsStroke:
		color = &w.st.line
	default:
		return
	}
	switch op {
	case "sc", "scn", "SC", "SCN":
		space, _, _ := strings.Cut(*color, "\n")
		*color = space + "\n" + string(raw)
	default:
		*color = string(raw)
	}
}

// interrupts notes something inside of text that text can't have in it.
func (w *walker) interrupts() {
	if w.text.on {
		w.text.split = true
	}
}

func (w *walker) restore() bool {
	if len(w.stack) == 0 {
		return false
	}
	last := w.stack[len(w.stack)-1]
	w.stack = w.stack[:len(w.stack)-1]
	w.st = last.state
	// Some programs keep the place of the text in the saved state and some don't.
	w.text.split, last.text.split = false, false
	if w.text.on && last.text != w.text {
		w.text.lost = true
	}
	return true
}

func (w *walker) graphics(name Name, raw []byte) {
	d := w.dict(w.scope.find("ExtGState", name))
	if font, _ := get[Array](w.run, d["Font"]); len(font) == 2 {
		w.st.font = w.scope.unnamedFont(font[0])
		w.st.size = w.number(font[1], 0)
	}
	w.st.thickness = math.Abs(w.number(d["LW"], w.st.thickness))
	w.st.opacity = w.number(d["ca"], w.st.opacity)
	if dash, _ := get[Array](w.run, d["D"]); len(dash) == 2 {
		list, _ := get[Array](w.run, dash[0])
		w.st.dash, w.st.phase = list, w.number(dash[1], 0)
	}
	w.st.set = name
	sets := slots(0)
	for key := range d {
		slot, known := graphicsSlots[key]
		if !known {
			slot = setsOther
		}
		sets |= slot
	}
	if mask, ok := get[Dict](w.run, d["SMask"]); ok {
		w.interrupts()
		sets |= setsPlace // the mask is where the matrix says
		if group := w.softMask(mask["G"]); group != nil {
			mask, d = maps.Clone(mask), maps.Clone(d)
			mask["G"] = group
			d["SMask"] = mask
			raw = append(appendValue(nil, w.scope.new("ExtGState", d)), " gs"...)
		}
	}
	w.step(piece{raw: raw, kind: isSetting, needs: sets})
}

// softMask returns a new group when the one that the mask is made of has something in an area.
func (w *walker) softMask(group any) *Stream {
	stream, ok := get[*Stream](w.run, group)
	if !ok {
		unsure("a soft mask that can't be read")
	}
	inner := w.form(group, stream, w.start(w.st.ctm))
	if !inner.changed && !inner.scope.surplus() {
		w.scope.merge(inner.scope)
		return nil
	}
	if w.changed = true; inner.hit {
		w.replace(group)
		w.touched()
	}
	return w.add(inner.asForm(stream.Dict))
}

// oddColor tells whether the operands name a pattern that is more than a gradient or a few lines.
func (w *walker) oddColor(args []any) bool {
	if len(args) == 0 {
		return false
	}
	name, ok := args[len(args)-1].(Name)
	if !ok {
		return false
	}
	value := w.scope.find("Pattern", name)
	if odd, known := w.scope.odd[name]; known {
		return odd
	}
	odd := w.oddPattern(value)
	w.scope.odd[name] = odd
	return odd
}

func (w *walker) oddPattern(value any) bool {
	d := w.dict(value)
	switch w.number(d["PatternType"], 0) {
	case 1:
		content, ok := w.unpacked(value, maxOther)
		return !ok || !w.onlyLines(content)
	case 2:
		return !w.gradient(d["Shading"])
	}
	return true
}

// onlyLines is true for a pattern of a few straight lines, like the hatching in a diagram.
func (w *walker) onlyLines(content []byte) bool {
	l := &lexer{src: content}
	named := false
	for range 60 {
		value, ok, err := l.next(0)
		if err != nil {
			return false
		}
		if !ok {
			return true
		}
		op, isOperator := value.(keyword)
		if !isOperator {
			_, named = value.(Name)
			continue
		}
		if named && (op == "scn" || op == "SCN") {
			return false
		}
		if !slices.Contains(strings.Fields("q Q cm m l h re S s f f* F B B* b b* n W W* g G rg RG k K cs CS sc SC scn SCN w J j M d i"), string(op)) {
			return false
		}
	}
	return false
}

// gradient is true for a shading that runs along a line or between two circles. The others can hold any picture.
func (r *run) gradient(value any) bool {
	kind := r.number(r.dict(value)["ShadingType"], 0)
	return kind == 2 || kind == 3
}

func (w *walker) shade(name Name) {
	if !w.gradient(w.scope.find("Shading", name)) && w.near(w.st.clip) {
		unsure("a shading in an area")
	}
}

func (w *walker) external(name Name, raw []byte) {
	value := w.scope.find("XObject", name)
	stream, ok := get[*Stream](w.run, value)
	if !ok {
		// Nothing is drawn, and the name leads nowhere.
		return
	}
	kind, needs := isShown, slots(0)
	switch w.name(stream.Dict["Subtype"]) {
	case "Image":
		w.watch(value, w.st.ctm, stream.Dict)
		w.inside(w.under, value, w.st.ctm, rect{0, 0, 1, 1})
		if w.goesUnseen(w.st.ctm.box(rect{0, 0, 1, 1})) {
			w.replace(value)
			w.dropped()
			return
		}
		w.noteShown(w.st.ctm.box(rect{0, 0, 1, 1}))
		needs = w.imageNeeds(stream.Dict)
		if !w.overImage() {
			break
		}
		made, visible := w.image(stream)
		if !visible {
			w.inside(w.marks, value, w.st.ctm, rect{0, 0, 1, 1})
			w.replace(value)
			w.dropped()
			return
		}
		if made != nil {
			w.inside(w.marks, value, w.st.ctm, rect{0, 0, 1, 1})
			w.replace(value)
			w.put(made, needs)
			return
		}
	case "Form":
		inner := w.form(value, stream, w.st)
		w.inside(w.under, value, inner.at, inner.frame)
		needs = inner.needs
		if !inner.shows {
			kind = isEmpty
		}
		if !inner.changed && !inner.scope.surplus() {
			w.scope.merge(inner.scope)
			break
		}
		if inner.hit {
			w.inside(w.marks, value, inner.at, inner.frame)
			w.replace(value)
		}
		if w.changed = true; inner.hit {
			w.touched()
			if !inner.shows {
				return
			}
		}
		w.put(w.add(inner.asForm(stream.Dict)), needs&^setsLeading)
		return
	default:
		unsure("an object that is no image and no form")
	}
	if ref, ok := value.(Ref); ok {
		w.shown[ref] = true
	}
	w.step(piece{raw: raw, kind: kind, needs: needs})
}

// dropped notes that something was removed which nobody could see.
func (w *walker) dropped() {
	w.touched()
	w.took(nowhere)
}

func (r *run) imageNeeds(d Dict) slots {
	if r.get(either(d, "ImageMask", "IM")) == true {
		return setsFill
	}
	return 0
}

func (w *walker) put(stream *Stream, needs slots) {
	w.step(piece{raw: append(appendValue(nil, w.scope.new("XObject", stream)), " Do"...), kind: isShown, needs: needs})
}

// form walks through a form as it is drawn here. A form that is used twice is done twice, each time for its place.
func (w *walker) form(value any, stream *Stream, st state) *walker {
	if w.depth >= maxDepth {
		unsure("too many forms in each other")
	}
	w.spend(100)
	content, ok := w.unpacked(value, w.content)
	if !ok {
		unsure("a form that can't be read")
	}
	if w.content -= len(content); w.content < 0 {
		unsure("the content is too long")
	}
	matrixOf, ok := w.numbers(stream.Dict["Matrix"], 6)
	if !ok {
		if w.get(stream.Dict["Matrix"]) != nil {
			unsure("a form with a damaged matrix")
		}
		matrixOf = identity[:]
	}
	st.ctm = matrix(matrixOf).then(st.ctm)
	frame := all
	if box, ok := w.numbers(stream.Dict["BBox"], 4); ok {
		frame = rect{min(box[0], box[2]), min(box[1], box[3]), max(box[0], box[2]), max(box[1], box[3])}
	}
	if _, isGroup := get[Dict](w.run, stream.Dict["Group"]); isGroup && st.opacity == 0 || w.off(stream.Dict["OC"]) || w.offAround() {
		st.unseen = true
	}
	inner := &walker{run: w.run, depth: w.depth + 1, st: st, at: st.ctm, frame: frame}
	if frame != all {
		corners := frame.corners()
		var box []subpath
		if len(corners) == 4 {
			box = []subpath{{start: corners[0], edges: []edge{line(corners[0], corners[1]), line(corners[1], corners[2]), line(corners[2], corners[3])}, closed: true}}
		}
		inner.clipTo(box, false)
		inner.used = inner.useClip(frame, "")
	}
	inner.watch(value, st.ctm, nil)
	if own, ok := get[Dict](w.run, stream.Dict["Resources"]); ok {
		inner.scope = newScope(w.run, own)
	} else {
		inner.scope = newScope(w.run, w.scope.all)
		inner.scope.lent = true
	}
	inner.walk(content)
	return inner
}

func (w *walker) asForm(old Dict) *Stream {
	d := kept(old, "Type", "Subtype", "FormType", "BBox", "Matrix", "Group", "OC", "StructParent", "StructParents")
	if w.hit && w.used != nil {
		left := w.used.left()
		d["BBox"] = Array{left.x0, left.y0, left.x1, left.y1}
	}
	if !w.hit {
		// Nothing was removed here, but the content is written anew anyway.
		w.hit, w.body = true, w.tight.body
		w.scope.putUsed(w.tight.used)
	}
	d["Resources"] = w.scope.rebuilt()
	return packed(d, w.written())
}

func kept(old Dict, keys ...Name) Dict {
	d := Dict{}
	for _, key := range keys {
		if value, ok := old[key]; ok {
			d[key] = value
		}
	}
	return d
}

// marked is a sequence of marked content that is still open.
type marked struct {
	item    int
	props   properties
	begins  bool // it has properties
	off     bool // a layer that isn't shown
	glyphs  int
	touched bool
}

// knownTags are those of the format. Programs add names of styles, which somebody chose.
var knownTags = strings.Fields("OC Artifact Span Tx Document DocumentFragment Part Art Sect Div BlockQuote Caption TOC TOCI Index NonStruct Private Aside " +
	"Title Sub P H H1 H2 H3 H4 H5 H6 L LI Lbl LBody Table TR TH TD THead TBody TFoot Quote Note FENote Reference BibEntry Code Link Annot Ruby RB RT RP " +
	"Warichu WT WP Em Strong Figure Formula Form ReversedChars Clip")

func neutralTag(tag Name) Name {
	if slices.Contains(knownTags, string(tag)) {
		return tag
	}
	return "Span"
}

type properties struct {
	tag    Name
	named  Name // in the resources, for those that stay there
	values Dict
	text   String // ActualText, when it can stay
}

func (p properties) operator(op string) []byte {
	out := append(appendValue(nil, p.tag), ' ')
	if p.named != "" {
		out = appendValue(out, p.named)
	} else {
		values := kept(p.values, sortedKeys(p.values)...)
		if p.text != nil {
			values["ActualText"] = p.text
		}
		out = appendValue(out, values)
	}
	return append(append(out, ' '), op...)
}

// properties leaves out every text, since it can repeat what is in an area.
func (w *walker) properties(args []any, sequence bool) properties {
	p := properties{tag: neutralTag(args[0].(Name)), values: Dict{}}
	list, _ := args[1].(Dict)
	name, named := args[1].(Name)
	if named {
		value := w.scope.find("Properties", name)
		list = w.dict(value)
		if kind := w.name(list["Type"]); kind == "OCG" || kind == "OCMD" {
			p.named = name
			return p
		}
	}
	for _, key := range []Name{"MCID", "Type", "Subtype", "BBox", "Attached"} {
		switch value := w.get(list[key]).(type) {
		case float64, Name:
			p.values[key] = value
		case Array:
			if key == "BBox" || key == "Attached" {
				if _, ok := w.numbers(value, 4); ok || len(value) <= 4 && allNames(value) {
					p.values[key] = value
				}
			}
		}
	}
	if text, ok := get[String](w.run, list["ActualText"]); ok && sequence {
		p.text = append(String{}, text...)
	}
	for key := range list {
		if _, stays := p.values[key]; !stays && (key != "ActualText" || !sequence) && key != "Lang" {
			w.changed = true
		}
	}
	return p
}

func allNames(list Array) bool {
	return !slices.ContainsFunc(list, func(entry any) bool { _, ok := entry.(Name); return !ok })
}

func (w *walker) beginMarked(op keyword, args []any) {
	if len(w.marked) > 1000 {
		unsure("too much marked content in each other")
	}
	m := &marked{item: len(w.out)}
	if op == "BDC" {
		m.props, m.begins = w.properties(args, true), true
		if name, ok := args[1].(Name); ok && args[0] == Name("OC") {
			m.off = w.off(w.scope.find("Properties", name))
		}
	}
	w.marked = append(w.marked, m)
}

func (w *walker) offAround() bool {
	return slices.ContainsFunc(w.marked, func(m *marked) bool { return m.off })
}

// off tells whether a layer is off when the file is opened, or one of those that it depends on.
func (r *run) off(layer any) bool {
	if r.watched == nil || layer == nil {
		return false
	}
	off := func(value any) bool {
		ref, _ := value.(Ref)
		return r.watched.Off[Ref{Number: ref.Number}]
	}
	if off(layer) {
		return true
	}
	groups := r.dict(layer)["OCGs"]
	if list, ok := get[Array](r, groups); ok {
		return slices.ContainsFunc(list, off)
	}
	return off(groups)
}

// endMarked keeps the text that stands for a sequence only where it can't say more than the glyphs that are still there.
func (w *walker) endMarked() {
	m := w.marked[len(w.marked)-1]
	w.marked = w.marked[:len(w.marked)-1]
	if !m.begins {
		return
	}
	if m.props.text != nil && (m.touched || m.glyphs == 0 || textLength(m.props.text) > 3*m.glyphs+2) {
		m.props.text = nil
		w.changed = true
	}
	if m.touched {
		delete(m.props.values, "BBox") // of what was there
	}
	w.out[m.item].raw = m.props.operator("BDC")
}

func textLength(text String) int {
	if !bytes.HasPrefix(text, []byte{0xfe, 0xff}) {
		return len(text)
	}
	units := make([]uint16, 0, len(text)/2)
	for i := 2; i+1 < len(text); i += 2 {
		units = append(units, uint16(text[i])<<8|uint16(text[i+1]))
	}
	return len(utf16.Decode(units))
}
