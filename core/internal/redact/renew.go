package redact

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"regexp"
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
	n.checkMissing()
	n.makeFonts()
	n.checkBorrowed()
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
	drawn   map[Ref]any         // the objects that characters use
	opened  int                 // drawings that are being read
	lists   map[string]*listing // of forms with their own
	short   []*listing          // those that lack something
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
	open  map[string]bool // the codes whose drawings are being read
	// A font made of drawings can lack its own list. The drawings then use those of the places where it is shown.
	borrows bool
	taken   map[string]*listing // by place and code
	free    map[string]bool     // the codes whose drawings need no list
}

// listing is a list of resources with what of it is used.
type listing struct {
	key   string
	all   Dict
	used  map[Name]map[Name]bool
	fonts map[Name]*reused
	// lent is for one that a drawing goes by although it belongs to a page. unread says that it couldn't be read.
	lent, unread bool
	// place is the same for all pages whose lists say the same.
	place string
	value any
	// lenders are the lists of what shows a form or font with one of its own, and missing is what only these can have.
	lenders map[string]*listing
	missing map[[2]Name]bool
}

type inText struct {
	font    *reused
	list    *listing // where it was chosen
	spacing float64
}

func (n *renewer) listing(key string, value any) *listing {
	return &listing{
		key: key, place: key, value: value, all: n.dict(value), used: map[Name]map[Name]bool{}, fonts: map[Name]*reused{},
		lenders: map[string]*listing{}, missing: map[[2]Name]bool{},
	}
}

// inside is the start of the keys of fonts that are written in the list. A page's is the same for all drawings.
func (l *listing) inside() string {
	if l.lent {
		return l.place + " "
	}
	return l.key + " "
}

func (n *renewer) use(l *listing, kind, name Name) any {
	list, _ := get[Dict](n.run, l.all[kind])
	value, ok := list[name]
	if ok || l.lent && !always(kind, name) {
		if l.used[kind] == nil {
			l.used[kind] = map[Name]bool{}
		}
		l.used[kind][name] = true
	}
	// Programs then look at the list of the page, which could lose that name or give it to a font with other codes.
	if !ok && !l.lent && !always(kind, name) {
		if len(l.missing) == 0 {
			n.short = append(n.short, l)
		}
		l.missing[[2]Name{kind, name}] = true
	}
	return value
}

// lentBy notes from where something with its own list can take what that one lacks.
func (n *renewer) lentBy(l, lender *listing) {
	if lender.place == "" {
		lender.place = "page " + n.sign(lender.value)
	}
	if l.lenders[lender.place] == nil {
		n.spend(20)
		l.lenders[lender.place] = lender
	}
}

func (n *renewer) checkMissing() {
	for _, l := range n.short {
		seen, open := map[*listing]bool{l: true}, []*listing{l}
		for len(open) > 0 {
			around := open[len(open)-1]
			open = open[:len(open)-1]
			n.spend(10 + len(l.missing))
			for asked := range l.missing {
				if list, _ := get[Dict](n.run, around.all[asked[0]]); list[asked[1]] != nil {
					giveUp("something that has a list and still takes from its page")
				}
			}
			for _, lender := range around.lenders {
				if n.spend(1); !seen[lender] {
					seen[lender] = true
					open = append(open, lender)
				}
			}
		}
	}
}

func (n *renewer) all(d Document) {
	n.done, n.objects, n.lists = map[string]map[*reused]bool{}, map[Ref]any{}, map[string]*listing{}
	maps.Copy(n.objects, n.drawn)
	n.pages = make([]NewPage, len(d.Pages))
	for i, page := range d.Pages {
		n.page, n.content = i, maxContent
		own := n.listing("page "+strconv.Itoa(i), page.Resources)
		own.place = ""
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

func (n *renewer) fontOf(value any, key string, around *listing) *reused {
	if ref, ok := value.(Ref); ok {
		key = fmt.Sprintf("font %d %d", ref.Number, ref.Generation)
	}
	f, known := n.fonts[key]
	if !known {
		n.spend(100)
		f = &reused{value: value, codes: map[string]bool{}, pages: map[int]bool{}}
		f.font = newScope(n.run, nil).load(value)
		if f.type3 != nil {
			f.own, f.open = n.listing(key, f.dict["Resources"]), map[string]bool{}
			if n.get(f.dict["Resources"]) == nil {
				f.own.lent = true
				f.own.all, f.borrows, f.taken, f.free = Dict{}, true, map[string]*listing{}, map[string]bool{}
			}
		}
		n.fonts[key] = f
		n.order = append(n.order, f)
	}
	if f.type3 != nil && !n.writing {
		n.lentBy(f.own, around)
	}
	return f
}

// borrow goes through a drawing of a font without a list for each list that it is shown with, and puts what it takes into
// the one that the new font gets.
func (n *renewer) borrow(f *reused, code string, around *listing) {
	if around == nil || f.free[code] {
		return
	}
	n.lentBy(f.own, around)
	n.opens(f, code)
	defer n.closes(f, code)
	if l := f.taken[around.place+" "+code]; l != nil {
		for _, inner := range l.fonts {
			n.noted(inner)
		}
		return
	}
	n.spend(400)
	l := n.listing(f.own.key+" in "+around.place, nil)
	l.all, l.lent, l.place, l.value = around.all, true, around.place, around.value
	n.lentBy(l, around)
	f.taken[around.place+" "+code] = l
	proc, ok := f.type3.procs[Name(f.type3.names[code[0]])]
	if !ok {
		return
	}
	content, joints, readable := n.joined(proc)
	n.through(content, joints, l, inText{}, 1, readable)
	switch {
	case !readable:
		n.leave(f, "a font with a character that can't be read")
		return
	case l.unread:
		// It is written as it is, which is right as long as it needs no list.
		if len(l.used) > 0 || n.mentions(content, l.lists(n.run)) {
			giveUp("a character that can't be read and takes something from its page")
		}
		return
	}
	if f.free[code] = len(l.used) == 0 && withoutColors.Match(content); f.free[code] {
		return
	}
	for _, name := range defaultSpaces {
		n.take(f, l, "ColorSpace", name)
	}
	for kind, names := range l.used {
		for name := range names {
			n.take(f, l, kind, name)
		}
	}
	for name, inner := range l.fonts {
		f.own.fonts[name] = inner
	}
}

// withoutColors is for a drawing that says at its start that it has only a shape.
var withoutColors = regexp.MustCompile(`^\s*(?:[-+.\d]+\s+){6}d1\s`)

// take ends everything when a drawing finds something else than with another list, because the new font has only one.
func (n *renewer) take(f *reused, l *listing, kind, name Name) {
	list, _ := get[Dict](n.run, l.all[kind])
	value, listed := list[name]
	all, known := f.own.all[kind].(Dict)
	if !known {
		all = Dict{}
		f.own.all[kind] = all
	}
	before, taken := all[name]
	if taken && !n.same(before, value) || !listed && !slices.Contains(defaultSpaces, name) {
		giveUp("a font that finds something else at each place")
	}
	all[name] = value
}

// checkBorrowed ends everything when a font could take something from the pages afterwards, which only keep what they show
// themselves.
func (n *renewer) checkBorrowed() {
	for _, f := range n.order {
		if !f.borrows || f.stuck == "" {
			continue
		}
		listed := map[Name]bool{}
		for _, l := range f.own.lenders {
			for kind := range l.all {
				list, _ := get[Dict](n.run, l.all[kind])
				n.spend(1 + len(list))
				for name := range list {
					listed[name] = true
				}
			}
		}
		n.content = maxContent
		for _, name := range sortedKeys(f.type3.procs) {
			content, _, readable := n.joined(f.type3.procs[name])
			if !readable || n.mentions(content, func(name Name) bool { return listed[name] }) {
				giveUp("a font that stays as it is and has no list of its own")
			}
		}
	}
}

// lists says which names a list has, of any kind.
func (l *listing) lists(r *run) func(name Name) bool {
	return func(name Name) bool {
		for kind := range l.all {
			if list, _ := get[Dict](r, l.all[kind]); list[name] != nil {
				return true
			}
		}
		return false
	}
}

// mentions finds listed names also in content that can't be read.
func (n *renewer) mentions(content []byte, listed func(name Name) bool) bool {
	n.spend(len(content) / 4)
	for {
		start := bytes.IndexByte(content, '/')
		if start < 0 {
			return false
		}
		content = content[start+1:]
		end := 0
		for end < len(content) && !isSpace(content[end]) && !isDelimiter(content[end]) {
			end++
		}
		n.spend(1)
		if name := content[:end]; bytes.IndexByte(name, '#') >= 0 || listed(Name(name)) {
			return true
		}
		content = content[end:]
	}
}

// defaultSpaces take the place of the usual colors when a list has them.
var defaultSpaces = []Name{"DefaultGray", "DefaultRGB", "DefaultCMYK"}

func giveUp(why string) { panic(fatal{fmt.Errorf("%w: %s", ErrUnsure, why)}) }

// through goes through a content stream. When it can't be read, everything that it could show counts as used.
func (n *renewer) through(content []byte, joints []int, l *listing, st inText, depth int, readable bool) (out []byte, changed bool) {
	if depth > 2*maxDepth {
		unsure("too many forms in each other")
	}
	c := &contentReader{renewer: n, text: &lexer{src: content, joints: joints}, listing: l, now: st, depth: depth}
	if !readable || !n.attempt(c.read) {
		if l.lent {
			l.unread = true
			return nil, false
		}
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
				f := n.fontOf(value, l.inside()+string(name), l)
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

// spacesOf returns the names of color spaces in an image inside of the content.
func spacesOf(content []byte) (names []Name) {
	l := &lexer{src: content}
	for {
		key, more, err := l.next(0)
		if err != nil || !more || key == keyword("ID") {
			return names
		}
		value, _, err := l.next(0)
		if err != nil {
			return names
		}
		if key != Name("CS") && key != Name("ColorSpace") {
			continue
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

// always says whether a name stands for a color space without any list.
func always(kind, name Name) bool {
	_, short := longSpaces[name]
	return kind == "ColorSpace" && (short || slices.Contains([]Name{"DeviceGray", "DeviceRGB", "DeviceCMYK", "Indexed", "Pattern"}, name))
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
			f = c.fontOf(value, c.listing.inside()+string(name), c.listing)
			c.listing.fonts[name] = f
		}
		c.noted(f)
		c.now.font, c.now.list = f, c.listing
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
		if f.borrows && !c.writing {
			// Programs go by the list where the font was chosen or by the one where it is shown.
			c.borrow(f, code, c.now.list)
			c.borrow(f, code, c.listing)
		}
		spaced := code == space && c.now.spacing != 0
		if before, known := f.codes[code]; !known || spaced && !before {
			if f.type3 != nil && !f.borrows && !known {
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

// opens and closes are around the reading of a drawing, since fonts can show each other in a circle.
func (n *renewer) opens(f *reused, code string) {
	if n.opened++; f.open[code] || n.opened > maxDepth {
		giveUp("drawings that show each other")
	}
	f.open[code] = true
}

func (n *renewer) closes(f *reused, code string) {
	n.opened--
	delete(f.open, code)
}

// drawing goes through a character that is a content stream, and returns it as it will be written.
func (n *renewer) drawing(f *reused, code string) *Stream {
	proc, ok := f.type3.procs[Name(f.type3.names[code[0]])]
	if !ok {
		return nil
	}
	n.opens(f, code)
	defer n.closes(f, code)
	content, joints, readable := n.joined(proc)
	l := f.own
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
		st.font = n.fontOf(font[0], l.inside()+fmt.Sprint(value), l)
		st.list = l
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
		if own = n.lists[key]; own == nil {
			own = n.listing(key, resources)
			n.lists[key] = own
		}
		if !n.writing {
			n.lentBy(own, lender)
		}
	}
	around := key + " in " + own.key
	if st.font != nil {
		around += fmt.Sprintf(" with %p", st.font)
		if st.font.borrows {
			n.lentBy(st.font.own, st.list)
			around += " from " + st.list.place
		}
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

func canonical(value any) []byte { return fmt.Appendf(nil, "%#v", value) }

func (r *run) same(a, b any) bool {
	left, right := canonical(a), canonical(b)
	r.spend(len(left) + len(right))
	return bytes.Equal(left, right)
}

// sign is the same for lists of resources that say the same. Another object is something else, whatever it has.
func (r *run) sign(list any) string {
	ref, isRef := list.(Ref)
	if known := r.signs[ref]; isRef && known != "" {
		return known
	}
	text := canonical(r.dict(list))
	r.spend(len(text))
	sum := sha256.Sum256(text)
	if isRef {
		if r.signs == nil {
			r.signs = map[Ref]string{}
		}
		r.signs[ref] = string(sum[:])
	}
	return string(sum[:])
}

func (n *renewer) rebuilt(l *listing) Dict {
	d := Dict{}
	for _, kind := range sortedKeys(l.used) {
		all, _ := get[Dict](n.run, l.all[kind])
		list := Dict{}
		for name := range l.used[kind] {
			if value := all[name]; value != nil {
				list[name] = value
			}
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
	for _, name := range defaultSpaces {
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
	n.done, n.objects, n.lists = map[string]map[*reused]bool{}, map[Ref]any{}, map[string]*listing{}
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
