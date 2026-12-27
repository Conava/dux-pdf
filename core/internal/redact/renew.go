package redact

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
)

// Showing is a page of a document with the looks of its annotations, which take what they lack from the page.
type Showing struct {
	Contents, Resources any
	Looks               []any
	// Marks is what else says how annotations are drawn. Only See looks at it.
	Marks any
}

type Document struct {
	Size   int64
	Pages  []Showing
	Others []any // forms that are shown somewhere else
	Object func(Ref) (any, error)
}

// Renewed is a document that has nothing any more of what its pages only list. The values are like those of a Result.
type Renewed struct {
	Pages []NewPage
	// Objects take the place of those that the file has.
	Objects map[Ref]any
	New     []*Stream
	// Stuck are fonts that couldn't be changed.
	Stuck []StuckFont
	// Guessed are pages with a font that programs may read in different ways, so that they should be looked at.
	Guessed []int
}

type NewPage struct {
	Content   []byte // nil for one that stays
	Resources Dict
}

type StuckFont struct {
	Font   any
	Pages  []int
	Reason string // without anything from the file
}

// Renew has every page, form and font list only what is really shown, and gives the glyphs of all fonts new numbers.
func Renew(ctx context.Context, d Document) (renewed Renewed, err error) {
	r := &run{
		ctx: ctx, object: d.Object, work: maxWork + 50*int(min(d.Size, 1<<32)), content: maxContent,
		fonts: map[Ref]*font{}, streams: map[Ref][]byte{},
	}
	defer func() {
		if err = r.ended(recover(), err); err != nil {
			renewed = Renewed{}
		}
	}()
	n := &renewer{run: r, fonts: map[string]*reused{}}
	n.all(d)
	n.makeFonts()
	n.all(d)
	renewed = Renewed{Pages: n.pages, Objects: n.objects, New: r.added}
	guessed := map[int]bool{}
	for _, f := range n.order {
		if f.stuck != "" && len(f.codes) > 0 {
			renewed.Stuck = append(renewed.Stuck, StuckFont{f.value, slices.Sorted(maps.Keys(f.pages)), f.stuck})
		}
		if f.made != nil && f.made.guessed {
			maps.Copy(guessed, f.pages)
		}
		if ref, ok := f.value.(Ref); ok && f.made != nil {
			n.objects[ref] = f.made.dict
		}
	}
	renewed.Guessed = slices.Sorted(maps.Keys(guessed))
	return renewed, nil
}

func (r *run) ended(problem any, err error) error {
	switch problem := problem.(type) {
	case nil:
		return err
	case failure:
		return problem.error
	case fatal:
		return problem.error
	}
	return fmt.Errorf("%w: %s", ErrUnsure, unexpected)
}

// fatal ends everything, while a failure in one content stream only means that this one stays as it is.
type fatal struct{ error }

// renewer goes through all content twice: first to see what is used, and then to write it.
type renewer struct {
	*run
	writing bool
	page    int
	fonts   map[string]*reused
	order   []*reused
	done    map[string]map[*reused]bool // the fonts of forms, with what these take from around them
	within  []map[*reused]bool          // the fonts of the forms that are open
	pages   []NewPage
	objects map[Ref]any
	drawn   map[Ref]any // the objects that characters use
}

// reused is a font with the codes that are shown, and whether the space between words is added to them.
type reused struct {
	*font
	value any
	codes map[string]bool
	pages map[int]bool
	own   *listing // of a font made of drawings
	made  *renumbered
	stuck string
}

// listing is a list of resources with what of it is used.
type listing struct {
	key   string
	all   Dict
	used  map[Name]map[Name]bool
	fonts map[Name]*reused
}

type inText struct {
	font    *reused
	spacing float64
}

func (n *renewer) listing(key string, value any) *listing {
	return &listing{key: key, all: n.dict(value), used: map[Name]map[Name]bool{}, fonts: map[Name]*reused{}}
}

func (n *renewer) use(l *listing, kind, name Name) any {
	list, _ := get[Dict](n.run, l.all[kind])
	value, ok := list[name]
	if ok {
		if l.used[kind] == nil {
			l.used[kind] = map[Name]bool{}
		}
		l.used[kind][name] = true
	}
	return value
}

func (n *renewer) all(d Document) {
	n.done, n.objects = map[string]map[*reused]bool{}, map[Ref]any{}
	maps.Copy(n.objects, n.drawn)
	n.pages = make([]NewPage, len(d.Pages))
	for i, page := range d.Pages {
		n.page, n.content = i, maxContent
		own := n.listing("page "+strconv.Itoa(i), page.Resources)
		content, joints, readable := n.joined(page.Contents)
		if out, changed := n.through(content, joints, own, inText{}, 0, readable); changed && n.writing {
			n.pages[i].Content = out
		}
		for _, look := range page.Looks {
			n.form(look, own, inText{}, 0)
		}
		if n.writing {
			n.pages[i].Resources = n.rebuilt(own)
		}
	}
	n.page = -1
	for _, other := range d.Others {
		n.content = maxContent
		n.form(other, n.listing("nothing", nil), inText{}, 0)
	}
}

// joined doesn't keep the content, since that of all pages can be a lot.
func (n *renewer) joined(value any) (content []byte, joints []int, readable bool) {
	defer func() {
		if problem, ok := recover().(failure); ok {
			if n.ctx.Err() != nil {
				panic(problem)
			}
			content, joints, readable = nil, nil, false
		}
		n.forget(value)
		if list, ok := get[Array](n.run, value); ok {
			for _, part := range list {
				n.forget(part)
			}
		}
	}()
	content, joints = n.contents(value)
	return content, joints, true
}

func (n *renewer) forget(value any) {
	if ref, ok := value.(Ref); ok {
		delete(n.streams, ref)
	}
}

func (n *renewer) fontOf(value any, key string) *reused {
	if ref, ok := value.(Ref); ok {
		key = fmt.Sprintf("font %d %d", ref.Number, ref.Generation)
	}
	f, known := n.fonts[key]
	if !known {
		f = &reused{value: value, codes: map[string]bool{}, pages: map[int]bool{}}
		f.font = newScope(n.run, nil).load(value)
		if f.type3 != nil {
			f.own = n.listing(key, f.dict["Resources"])
			if n.get(f.dict["Resources"]) == nil {
				f.own = nil
			}
		}
		n.fonts[key] = f
		n.order = append(n.order, f)
	}
	return f
}

// through goes through a content stream. When it can't be read, everything that it could show counts as used.
func (n *renewer) through(content []byte, joints []int, l *listing, st inText, depth int, readable bool) (out []byte, changed bool) {
	if depth > 2*maxDepth {
		unsure("too many forms in each other")
	}
	c := &contentReader{renewer: n, text: &lexer{src: content, joints: joints}, listing: l, now: st, depth: depth}
	if !readable || !n.attempt(c.read) {
		n.everything(l, depth)
		if st.font != nil {
			n.leave(st.font, "a font of a form that can't be read")
		}
		return nil, false
	}
	return bytes.Join(c.out, []byte("\n")), c.changed
}

// attempt is false when do fails, unless everything has to end.
func (n *renewer) attempt(do func() bool) (ok bool) {
	open := len(n.within)
	defer func() {
		switch problem := recover().(type) {
		case nil:
		case failure:
			if n.ctx.Err() != nil || n.work < 0 {
				panic(fatal(problem))
			}
			n.within = n.within[:open]
			ok = false
		default:
			panic(problem)
		}
	}()
	return do()
}

// leave gives up on a font.
func (n *renewer) leave(f *reused, reason string) {
	if f.made != nil {
		panic(fatal{fmt.Errorf("%w: %s", ErrUnsure, reason)})
	}
	n.noted(f)
	f.codes[""] = true
	f.stuck = cmp.Or(f.stuck, reason)
}

func (n *renewer) noted(f *reused) {
	if n.page >= 0 {
		f.pages[n.page] = true
	}
	if last := len(n.within) - 1; last >= 0 {
		n.within[last][f] = true
	}
}

func (n *renewer) everything(l *listing, depth int) {
	for _, kind := range sortedKeys(l.all) {
		list, _ := get[Dict](n.run, l.all[kind])
		for _, name := range sortedKeys(list) {
			switch value := n.use(l, kind, name); kind {
			case "Font":
				f := n.fontOf(value, l.key+" "+string(name))
				l.fonts[name] = f
				n.leave(f, "a font of a page that can't be read")
			case "XObject", "Pattern":
				n.form(value, l, inText{}, depth+1)
			case "ExtGState":
				n.graphics(value, l, inText{}, depth+1)
			}
		}
	}
}

type contentReader struct {
	*renewer
	text    *lexer
	listing *listing
	now     inText
	stack   []inText
	depth   int
	out     [][]byte
	changed bool
}

// needed are the operators that use a list or show text.
var needed = []keyword{"Tf", "gs", "Do", "sh", "cs", "CS", "sc", "SC", "scn", "SCN", "BDC", "DP", "Tj", "TJ", "'", `"`, "Tw"}

func (c *contentReader) read() bool {
	l := c.text
	var args []any
	start, comments := 0, 0
	for {
		l.skipSpace()
		if len(args) == 0 {
			start, comments = l.at, l.comments
		}
		value, more, err := l.next(0)
		c.spend(1 + (l.at-start)>>8)
		if err != nil {
			return false
		}
		if !more {
			return true
		}
		op, isOperator := value.(keyword)
		if !isOperator {
			if args = append(args, value); len(args) > 10*maxOperands {
				return false
			}
			continue
		}
		if op == "BI" {
			from := l.at
			if _, _, ok := c.inlineData(l, newScope(c.run, c.listing.all), false); !ok {
				return false
			}
			for _, name := range spacesOf(l.src[from:l.at]) {
				c.use(c.listing, "ColorSpace", name)
			}
			c.emit(l.src[start:l.at])
			args = args[:0]
			continue
		}
		raw := l.src[start:l.at]
		if comments != l.comments {
			raw = nil
			for _, arg := range args {
				raw = append(appendValue(raw, arg), ' ')
			}
			raw = append(raw, op...)
			c.changed = true
		}
		if slices.Contains(needed, op) {
			kind := operators[op]
			if kind != "c" && len(args) > len(kind) {
				args = args[len(args)-len(kind):]
			}
			if !fits(kind, args) {
				return false
			}
			if raw = c.operator(op, args, raw); raw == nil {
				return false
			}
		}
		switch op {
		case "q":
			c.stack = append(c.stack, c.now)
		case "Q":
			if last := len(c.stack) - 1; last >= 0 {
				c.now, c.stack = c.stack[last], c.stack[:last]
			}
		}
		c.emit(raw)
		args = args[:0]
	}
}

func (c *contentReader) emit(raw []byte) {
	if c.writing {
		c.out = append(c.out, raw)
	}
}

// spacesOf returns the names in an image inside of the content, which can be those of color spaces.
func spacesOf(content []byte) (names []Name) {
	l := &lexer{src: content}
	for {
		value, more, err := l.next(0)
		if err != nil || !more || value == keyword("ID") {
			return names
		}
		list, ok := value.(Array)
		if !ok {
			list = Array{value}
		}
		for _, entry := range list {
			if name, ok := entry.(Name); ok {
				names = append(names, name)
			}
		}
	}
}

// operator returns what to write, or nil when it can't be understood.
func (c *contentReader) operator(op keyword, args []any, raw []byte) []byte {
	named := func() (Name, bool) {
		if len(args) == 0 {
			return "", false
		}
		name, ok := args[len(args)-1].(Name)
		return name, ok
	}
	switch op {
	case "Tf":
		name := args[0].(Name)
		value := c.use(c.listing, "Font", name)
		if value == nil {
			c.now.font = nil
			break
		}
		f, known := c.listing.fonts[name]
		if !known {
			f = c.fontOf(value, c.listing.key+" "+string(name))
			c.listing.fonts[name] = f
		}
		c.noted(f)
		c.now.font = f
	case "Tw":
		c.now.spacing = args[0].(float64)
	case "gs":
		c.now = c.graphics(c.use(c.listing, "ExtGState", args[0].(Name)), c.listing, c.now, c.depth)
	case "Do":
		value := c.use(c.listing, "XObject", args[0].(Name))
		if stream, ok := get[*Stream](c.run, value); ok && c.name(stream.Dict["Subtype"]) != "Image" {
			c.form(value, c.listing, c.now, c.depth+1)
		}
	case "scn", "SCN":
		if name, ok := named(); ok {
			c.form(c.use(c.listing, "Pattern", name), c.listing, inText{}, c.depth+1)
		}
	case "sh":
		c.use(c.listing, "Shading", args[0].(Name))
	case "cs", "CS":
		c.use(c.listing, "ColorSpace", args[0].(Name))
	case "BDC", "DP":
		if name, ok := named(); ok {
			c.use(c.listing, "Properties", name)
		}
	case `"`:
		c.now.spacing = args[0].(float64)
		return c.show(raw)
	case "Tj", "TJ", "'":
		return c.show(raw)
	}
	return raw
}

// show notes the codes, and writes them as the new font has them.
func (c *contentReader) show(raw []byte) []byte {
	f := c.now.font
	if f == nil {
		return raw // nobody knows how it looks
	}
	var out []byte
	l := &lexer{src: raw}
	for {
		l.skipSpace()
		if l.at == len(raw) {
			break
		}
		if raw[l.at] == '[' || raw[l.at] == ']' {
			out = append(out, raw[l.at])
			l.at++
			continue
		}
		start := l.at
		value, _, err := l.next(0)
		if err != nil {
			return nil
		}
		text, isText := value.(String)
		if !isText {
			out = append(append(out, raw[start:l.at]...), ' ')
			continue
		}
		again, ok := c.recoded(f, text)
		if !ok {
			return nil
		}
		out = append(appendValue(out, String(again)), ' ')
	}
	if f.stuck != "" || f.made == nil || f.made.codes == nil {
		return raw
	}
	c.changed = true
	return bytes.TrimSpace(out)
}

func (c *contentReader) recoded(f *reused, text String) (again []byte, ok bool) {
	for len(text) > 0 && f.stuck == "" {
		length := 1
		if f.opaque {
			c.leave(f, "a font whose codes aren't in the file")
			break
		}
		if f.encoding != nil {
			if length, _ = f.encoding.next(c.run, text); length == 0 {
				c.leave(f, "a code that is cut off")
				break
			}
		}
		c.spend(1)
		code := string(text[:length])
		text = text[length:]
		spaced := code == space && c.now.spacing != 0
		if before, known := f.codes[code]; !known || spaced && !before {
			if f.type3 != nil && !known {
				c.drawing(f, code)
			}
			f.codes[code] = before || spaced
		}
		if f.made != nil && f.made.codes != nil {
			again = append(again, f.made.codes[code]...)
		}
	}
	return again, true
}

// drawing goes through a character that is a content stream, and returns it as it will be written.
func (n *renewer) drawing(f *reused, code string) *Stream {
	proc, ok := f.type3.procs[Name(f.type3.names[code[0]])]
	if !ok {
		return nil
	}
	content, joints, readable := n.joined(proc)
	l := f.own
	if l == nil {
		l = n.listing("nothing", nil)
	}
	out, changed := n.through(content, joints, l, inText{}, 1, readable)
	if !readable {
		n.leave(f, "a font with a character that can't be read")
	}
	if changed && n.writing {
		content = out
	}
	return packed(Dict{}, content)
}

func (n *renewer) graphics(value any, l *listing, st inText, depth int) inText {
	d := n.dict(value)
	if font, _ := get[Array](n.run, d["Font"]); len(font) == 2 {
		st.font = n.fontOf(font[0], l.key+" "+fmt.Sprint(value))
		n.noted(st.font)
		if _, isRef := font[0].(Ref); !isRef {
			n.leave(st.font, "a font that is written in the graphics state")
		}
	}
	if mask, ok := get[Dict](n.run, d["SMask"]); ok {
		n.form(mask["G"], l, inText{}, depth+1)
	}
	return st
}

// form goes through a form or a pattern once for all places that give it the same.
func (n *renewer) form(value any, lender *listing, st inText, depth int) {
	stream, ok := get[*Stream](n.run, value)
	if !ok || stream == nil || n.name(stream.Dict["Subtype"]) == "Image" {
		return
	}
	ref, isRef := value.(Ref)
	if !isRef {
		unsure("a form inside of another object")
	}
	key := fmt.Sprintf("form %d %d", ref.Number, ref.Generation)
	own := lender
	resources, hasOwn := get[Dict](n.run, stream.Dict["Resources"])
	if hasOwn {
		own = n.listing(key, resources)
	}
	around := key + " in " + own.key
	if st.font != nil {
		around += fmt.Sprintf(" with %p", st.font)
	}
	if st.spacing != 0 {
		around += " spaced"
	}
	if fonts, known := n.done[around]; known {
		for f := range fonts {
			n.noted(f)
		}
		return
	}
	n.done[around] = map[*reused]bool{}
	n.within = append(n.within, map[*reused]bool{})
	content, joints, readable := n.joined(value)
	out, changed := n.through(content, joints, own, st, depth, readable)
	last := len(n.within) - 1
	n.done[around] = n.within[last]
	n.within = n.within[:last]
	for f := range n.done[around] {
		n.noted(f)
	}
	if !n.writing {
		return
	}
	made := &Stream{Dict: maps.Clone(stream.Dict), Data: stream.Data}
	if changed {
		made = packed(maps.Clone(stream.Dict), out)
		delete(made.Dict, "DecodeParms")
	}
	if hasOwn {
		made.Dict["Resources"] = n.rebuilt(own)
	}
	if before, twice := n.objects[ref].(*Stream); twice && !sameStream(before, made) {
		unsure("a form that shows different fonts at different places")
	}
	n.objects[ref] = made
}

func sameStream(a, b *Stream) bool {
	return bytes.Equal(a.Data, b.Data) && bytes.Equal(canonical(a.Dict["Resources"]), canonical(b.Dict["Resources"]))
}

func canonical(value any) []byte { return fmt.Append(nil, value) }

func (n *renewer) rebuilt(l *listing) Dict {
	d := Dict{}
	for _, kind := range sortedKeys(l.used) {
		all, _ := get[Dict](n.run, l.all[kind])
		list := Dict{}
		for name := range l.used[kind] {
			list[name] = all[name]
		}
		d[kind] = list
	}
	if fonts, ok := d["Font"].(Dict); ok {
		for name, f := range l.fonts {
			_, isRef := fonts[name].(Ref)
			switch {
			case len(f.codes) == 0:
				// The content still sets its size.
				fonts[name] = Dict{"Type": Name("Font"), "Subtype": Name("Type1"), "BaseFont": Name("Helvetica")}
			case !isRef && f.made != nil:
				fonts[name] = f.made.dict
			}
		}
	}
	spaces, _ := get[Dict](n.run, l.all["ColorSpace"])
	for _, name := range []Name{"DefaultGray", "DefaultRGB", "DefaultCMYK"} {
		if value, ok := spaces[name]; ok {
			if d["ColorSpace"] == nil {
				d["ColorSpace"] = Dict{}
			}
			d["ColorSpace"].(Dict)[name] = value
		}
	}
	return d
}

// makeFonts leaves those that are made of drawings for last, since they can use the others.
func (n *renewer) makeFonts() {
	n.writing, n.page = true, -1
	n.done, n.objects = map[string]map[*reused]bool{}, map[Ref]any{}
	order := slices.Clone(n.order)
	slices.SortStableFunc(order, func(a, b *reused) int { return cmp.Compare(one(a.type3 != nil), one(b.type3 != nil)) })
	for i, f := range order {
		if f.stuck != "" || len(f.codes) == 0 {
			continue
		}
		procs := map[string]*Stream{}
		if f.type3 != nil {
			for _, code := range slices.Sorted(maps.Keys(f.codes)) {
				if proc := n.drawing(f, code); proc != nil {
					procs[code] = proc
				}
			}
		}
		made, err := n.renumber(f.font, f.codes, i, procs)
		if err != nil {
			f.stuck = "a damaged font"
			if known := (stuck{}); errors.As(err, &known) {
				f.stuck = known.reason
			}
			continue
		}
		if f.type3 != nil && f.own != nil {
			made.dict["Resources"] = n.rebuilt(f.own)
		}
		f.made = made
	}
	n.drawn = n.objects
}
