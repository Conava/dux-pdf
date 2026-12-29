package redact

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"maps"
	"math"
	"slices"
)

// ErrTells is returned for a file that says something about what isn't shown any more.
var ErrTells = errors.New("the file tells about something that isn't shown")

// Seen is what the pages of a document show. The marks are equal for pages that show the same, whatever numbers the
// objects and characters have. Content that can't be understood counts as it is written.
type Seen struct {
	Pages [][sha256.Size]byte
	// Odd are the fonts that can't be understood, as the lists of resources have them.
	Odd []any
}

// See goes through all pages. With strict set it returns ErrTells when something is listed that isn't shown, or when a
// font has more than its shown characters or has them in an order that says something.
func See(ctx context.Context, d Document, strict bool) (seen Seen, err error) {
	r := &run{
		ctx: ctx, object: d.Object, work: maxWork + 50*int(min(d.Size, 1<<32)),
		fonts: map[Ref]*font{}, streams: map[Ref][]byte{},
	}
	defer func() {
		if err = r.ended(recover(), err); err != nil {
			seen = Seen{}
		}
	}()
	s := &observer{
		run: r, strict: strict, faces: map[string]*observed{}, values: map[Ref][]byte{}, images: map[Ref][]byte{},
	}
	for _, page := range d.Pages {
		s.hash = sha256.New()
		s.budget()
		own := s.resources(page.Resources)
		s.content(page.Contents, own, observedText{}, 0)
		for _, look := range page.Looks {
			s.say("look")
			s.form(look, own, observedText{}, 0)
		}
		s.say(s.plain(page.Marks, 0))
		s.allUsed(own)
		seen.Pages = append(seen.Pages, [sha256.Size]byte(s.hash.Sum(nil)))
	}
	s.hash = sha256.New()
	for _, other := range d.Others {
		s.budget()
		s.form(other, s.resources(nil), observedText{}, 0)
	}
	for _, key := range slices.Sorted(maps.Keys(s.faces)) {
		f := s.faces[key]
		// Every new font has the codes of Identity-H. The table of another one can have some that nothing shows any more.
		if f.odd || f.encoding != nil && !f.encoding.identity {
			seen.Odd = append(seen.Odd, f.value)
		} else if strict {
			if s.checkFont(f, len(s.faces)) != nil {
				tells("a font that isn't as it was written")
			}
		}
	}
	return seen, nil
}

type observer struct {
	*run
	strict bool
	hash   hash.Hash
	faces  map[string]*observed
	values map[Ref][]byte // what objects come to that nothing is drawn with
	images map[Ref][]byte
	line   []byte // of say, to use it again
	opened int    // drawings that are being read
}

type observed struct {
	*font
	value any
	codes map[string]*shown
	odd   bool
	own   *scopeUse
	// borrows says that the font has no list itself. Its drawings go by the one of each page then, so that they can look
	// different there. The codes in free need none.
	borrows bool
	free    map[string]bool
	looks   map[string]*shown // by the sign of the list and the code
	open    map[string]bool   // the codes whose drawings are being read
}

type scopeUse struct {
	value any
	sign  string // empty until it is needed
	all   Dict
	used  map[Name]map[Name]bool
	odd   bool
	lent  bool // to a font without a list of its own
}

type observedText struct {
	font    *observed
	list    *scopeUse // where it was chosen
	spacing float64
}

func tells(what string) {
	panic(fatal{fmt.Errorf("%w: %s", ErrTells, what)})
}

func (s *observer) budget() { s.run.content = maxContent }

// say adds to the mark of the page. What refers to something else counts by what that is.
func (s *observer) say(parts ...any) {
	for _, part := range parts {
		s.line = s.added(s.line[:0], part)
		s.hash.Write(s.line)
	}
}

func (s *observer) added(line []byte, part any) []byte {
	text := func(kind byte, text string) []byte {
		line = binary.BigEndian.AppendUint32(append(line, kind), uint32(len(text)))
		return append(line, text...)
	}
	switch part := part.(type) {
	case float64:
		return binary.BigEndian.AppendUint64(append(line, 'n'), math.Float64bits(math.Round(part*1000)/1000+0))
	case Name:
		return text('/', string(part))
	case String:
		return text('(', string(part))
	case keyword:
		return text('k', string(part))
	case string:
		return text('s', part)
	case []byte:
		return text('b', string(part))
	case bool:
		return append(line, 'y', byte(one(part)))
	case Array:
		line = append(line, '[')
		for _, entry := range part {
			line = s.added(line, entry)
		}
		return append(line, ']')
	}
	return append(append(line, 'v'), s.plain(part, 0)...)
}

func (s *observer) resources(value any) *scopeUse {
	return &scopeUse{value: value, all: s.dict(value), used: map[Name]map[Name]bool{}}
}

func (s *observer) lead(u *scopeUse, kind, name Name) any {
	list, _ := get[Dict](s.run, u.all[kind])
	if u.lent && always(kind, name) {
		return list[name]
	}
	if u.used[kind] == nil {
		u.used[kind] = map[Name]bool{}
	}
	u.used[kind][name] = true
	return list[name]
}

func (s *observer) allUsed(u *scopeUse) {
	if !s.strict || u.odd {
		return
	}
	for kind, value := range u.all {
		list, ok := get[Dict](s.run, value)
		if !ok {
			continue
		}
		for name := range list {
			if !u.used[kind][name] && (kind != "ColorSpace" || !slices.Contains(defaultSpaces, name)) {
				tells("a resource that nothing shows")
			}
		}
	}
}

// content goes through one stream or a list of them. What can't be read counts as it is.
func (s *observer) content(value any, u *scopeUse, st observedText, depth int) {
	if depth > 2*maxDepth {
		panic(fatal{fmt.Errorf("%w: too many forms in each other", ErrUnsure)})
	}
	before := s.hash
	s.hash = sha256.New()
	readable := s.attempt(func() {
		data, joints := s.contents(value)
		s.operators(&lexer{src: data, joints: joints}, u, st, depth)
	})
	sum := s.hash.Sum(nil)
	s.hash = before
	if !readable {
		u.odd = true
		if st.font != nil {
			st.font.odd = true
		}
		fonts, _ := get[Dict](s.run, u.all["Font"])
		if u.lent {
			fonts = nil // Renew has looked for what it takes from there
		}
		for name := range fonts {
			if f := s.face(fonts[name], u, name); f != nil {
				f.odd = true
			}
		}
		sum = s.plain(value, 0)
	}
	s.hash.Write(sum)
	if ref, ok := value.(Ref); ok {
		delete(s.streams, ref)
	}
}

func (s *observer) attempt(do func()) (ok bool) {
	defer func() {
		switch problem := recover().(type) {
		case nil:
		case failure:
			if s.ctx.Err() != nil || s.work < 0 {
				panic(fatal(problem))
			}
			ok = false
		default:
			panic(problem)
		}
	}()
	do()
	return true
}

func (s *observer) face(value any, u *scopeUse, name Name) *observed {
	ref, isRef := value.(Ref)
	key := fmt.Sprintf("%d %d", ref.Number, ref.Generation)
	if !isRef {
		key = fmt.Sprintf("in %p %s", u, name)
		if u.lent {
			key = u.sign + " " + string(name)
		}
	}
	f, known := s.faces[key]
	if !known {
		s.spend(100)
		f = &observed{value: value, codes: map[string]*shown{}}
		f.font = newScope(s.run, nil).load(value)
		if f.type3 != nil {
			f.own, f.borrows = s.resources(f.dict["Resources"]), s.get(f.dict["Resources"]) == nil
			f.free, f.looks, f.open = map[string]bool{}, map[string]*shown{}, map[string]bool{}
		}
		s.faces[key] = f
	}
	return f
}

// operators says what each operator does. A name counts as what it leads to.
func (s *observer) operators(l *lexer, u *scopeUse, st observedText, depth int) {
	var args []any
	var stack []observedText
	need := func(kind string) []any {
		if len(args) > len(kind) {
			args = args[len(args)-len(kind):]
		}
		if !fits(kind, args) {
			unsure("an operator with the wrong operands")
		}
		return args
	}
	for {
		value, more, err := l.next(0)
		if err != nil {
			unsure("damaged content")
		}
		if s.spend(1); !more {
			return
		}
		op, isOperator := value.(keyword)
		if !isOperator {
			if args = append(args, value); len(args) > 10*maxOperands {
				unsure("too many operands")
			}
			continue
		}
		switch op {
		case "BI":
			from := l.at
			d, data, ok := s.inlineData(l, newScope(s.run, u.all), false)
			if !ok {
				unsure("a damaged image in the content")
			}
			for _, name := range spacesOf(l.src[from:l.at]) {
				s.lead(u, "ColorSpace", name)
			}
			s.say(op, s.plain(d, 0), data)
		case "Tf":
			a := need("Nn")
			name := a[0].(Name)
			if value := s.lead(u, "Font", name); value != nil {
				st.font, st.list = s.face(value, u, name), u
			} else {
				st.font = nil
			}
			s.say(op, a[1], st.font != nil)
		case "Tw":
			st.spacing = need("n")[0].(float64)
			s.say(op, st.spacing)
		case "Tj", "'":
			s.show(st, op, need("s")[0])
		case "TJ":
			s.show(st, op, need("a")[0])
		case `"`:
			a := need("nns")
			st.spacing = a[0].(float64)
			s.say(a[0], a[1])
			s.show(st, op, a[2])
		case "gs":
			st = s.state(s.lead(u, "ExtGState", need("N")[0].(Name)), u, st, depth)
		case "Do":
			value := s.lead(u, "XObject", need("N")[0].(Name))
			s.say(op)
			if stream, ok := get[*Stream](s.run, value); ok && s.name(stream.Dict["Subtype"]) == "Image" {
				s.say(s.image(value))
			} else {
				s.form(value, u, st, depth+1)
			}
		case "sh":
			s.say(op, s.plain(s.lead(u, "Shading", need("N")[0].(Name)), 0))
		case "cs", "CS":
			name := need("N")[0].(Name)
			s.say(op, name, s.plain(s.lead(u, "ColorSpace", name), 0))
		case "sc", "SC", "scn", "SCN":
			a := Array(args)
			if last := len(a) - 1; last >= 0 {
				if name, ok := a[last].(Name); ok {
					a = a[:last]
					s.pattern(s.lead(u, "Pattern", name), u, depth)
				}
			}
			s.say(op, a)
		case "BDC", "DP":
			a := need("Np")
			s.say(op, a[0])
			if name, ok := a[1].(Name); ok {
				list := s.dict(s.lead(u, "Properties", name))
				s.say(s.name(list["Type"]), s.plain(list["Name"], 0), s.plain(list["MCID"], 0))
			} else {
				s.say(a[1])
			}
		case "q":
			stack = append(stack, st)
			s.say(op)
		case "Q":
			if last := len(stack) - 1; last >= 0 {
				st, stack = stack[last], stack[:last]
			}
			s.say(op)
		default:
			s.say(op, Array(args))
		}
		args = args[:0]
	}
}

func (s *observer) show(st observedText, op keyword, value any) {
	s.say(op)
	parts, ok := value.(Array)
	if !ok {
		parts = Array{value}
	}
	for _, part := range parts {
		text, ok := part.(String)
		if !ok {
			s.say(part)
			continue
		}
		s.say("text")
		f := st.font
		if f == nil {
			s.say(text)
			continue
		}
		for len(text) > 0 {
			length := 1
			if f.opaque {
				f.odd = true
			} else if f.encoding != nil {
				if length, _ = f.encoding.next(s.run, text); length == 0 {
					f.odd = true
				}
			}
			if f.odd {
				s.say(text)
				break
			}
			code := string(text[:length])
			text = text[length:]
			c, known := f.codes[code]
			look := ""
			if f.borrows && !f.free[code] {
				if st.list.sign == "" {
					st.list.sign = s.sign(st.list.value)
				}
				look = st.list.sign + code
				c, known = f.looks[look]
			}
			if !known {
				c = s.character(f, code, st.list)
				f.codes[code] = c
				if f.borrows {
					s.spend(400)
					f.looks[look] = c
				}
			}
			if f.odd {
				s.say([]byte(code), text)
				break
			}
			spaced := code == space && st.spacing != 0
			c.spaced = c.spaced || spaced
			s.hash.Write(c.look[:])
			s.say(c.width, c.down[0], c.down[1], c.down[2], spaced, c.meaning)
		}
	}
}

func (s *observer) character(f *observed, code string, around *scopeUse) *shown {
	f.readMeaning(s.run)
	procs := map[string]*Stream{}
	if f.type3 != nil {
		if proc, ok := f.type3.procs[Name(f.type3.names[code[0]])]; ok {
			if s.opened++; f.open[code] || s.opened > maxDepth {
				giveUp("drawings that show each other")
			}
			f.open[code] = true
			own := f.own
			if f.borrows {
				own = &scopeUse{value: around.value, sign: around.sign, all: around.all, used: map[Name]map[Name]bool{}, lent: true}
			}
			before := s.hash
			s.hash = sha256.New()
			// Other entries mean nothing, and a new font doesn't have them.
			if stream, ok := get[*Stream](s.run, proc); ok && stream != nil {
				proc = &Stream{Dict: Dict{"Filter": stream.Dict["Filter"], "DecodeParms": stream.Dict["DecodeParms"]}, Data: stream.Data}
			}
			s.content(proc, own, observedText{}, 1)
			if f.borrows {
				f.free[code] = len(own.used) == 0
				if s.strict && len(own.used) > 0 {
					tells("a font that takes something from a page")
				}
			}
			s.opened--
			delete(f.open, code)
			procs[code] = &Stream{Data: s.hash.Sum(nil)}
			s.hash = before
		}
	}
	c, err := s.lookUp(f.font, code, procs, &renumbered{})
	if err != nil || f.broken || f.program != nil && f.program.broken {
		f.odd = true
		return &shown{code: code}
	}
	return c
}

func (s *observer) state(value any, u *scopeUse, st observedText, depth int) observedText {
	d := s.dict(value)
	s.say("gs")
	for _, key := range sortedKeys(d) {
		switch key {
		case "Font":
			if list, _ := get[Array](s.run, d[key]); len(list) == 2 {
				st.font, st.list = s.face(list[0], u, "in a state"), u
				s.say(key, s.plain(list[1], 0))
			}
		case "SMask":
			mask, isMask := get[Dict](s.run, d[key])
			if !isMask {
				s.say(key, s.plain(d[key], 0))
				continue
			}
			s.say(key, s.plain(Array{mask["S"], mask["BC"], mask["TR"]}, 0))
			s.form(mask["G"], u, observedText{}, depth+1)
		case "Type", "Name", smoothed:
		default:
			s.say(key, s.plain(d[key], 0))
		}
	}
	return st
}

func (s *observer) pattern(value any, u *scopeUse, depth int) {
	if _, ok := get[*Stream](s.run, value); ok {
		s.form(value, u, observedText{}, depth+1)
		return
	}
	s.say(s.plain(value, 0))
}

func (s *observer) form(value any, lender *scopeUse, st observedText, depth int) {
	stream, ok := get[*Stream](s.run, value)
	if !ok || stream == nil {
		return
	}
	if s.name(stream.Dict["Subtype"]) == "Image" {
		s.say(s.image(value))
		return
	}
	for _, key := range []Name{"BBox", "Matrix", "Group", "PaintType", "TilingType", "XStep", "YStep"} {
		s.say(key, s.plain(stream.Dict[key], 0))
	}
	own := lender
	if resources, ok := get[Dict](s.run, stream.Dict["Resources"]); ok {
		own = s.resources(resources)
	}
	s.content(value, own, st, depth)
	if own != lender {
		s.allUsed(own)
	}
}

func (s *observer) image(value any) []byte {
	ref, isRef := value.(Ref)
	if known, ok := s.images[ref]; ok && isRef {
		return known
	}
	stream, _ := get[*Stream](s.run, value)
	h := sha256.New()
	for _, key := range []Name{
		"Width", "Height", "BitsPerComponent", "ImageMask", "Decode", "Interpolate", "ColorSpace", "Filter", "DecodeParms", "SMask", "Mask", "Matte",
	} {
		h.Write(s.plain(stream.Dict[key], 0))
	}
	s.hashed(h, stream.Data)
	sum := h.Sum(nil)
	if isRef {
		s.images[ref] = sum
	}
	return sum
}

// smoothed is true or false in graphics states that macOS writes, for its own programs. It says whether edges are smooth.
// All others ignore it, and it doesn't get into a redacted file.
const smoothed Name = "AAPL:AA"

// unseen are entries that nothing is drawn with.
var unseen = []Name{"Length", "Filter", "ProcSet", "DecodeParms", "Metadata", "PieceInfo", "LastModified", "Name", "AF", "StructParent", "OC"}

// plain returns a mark of a value with all that it leads to.
func (s *observer) plain(value any, depth int) []byte {
	if depth > 60 {
		panic(fatal{fmt.Errorf("%w: objects too deep in each other", ErrUnsure)})
	}
	s.spend(1)
	ref, isRef := value.(Ref)
	if isRef {
		if known, ok := s.values[ref]; ok {
			return known
		}
		s.values[ref] = []byte("again")
	}
	h := sha256.New()
	switch v := s.get(value).(type) {
	case Array:
		h.Write([]byte("["))
		for _, entry := range v {
			h.Write(s.plain(entry, depth+1))
		}
	case Dict:
		s.entries(h, v, depth)
	case *Stream:
		s.entries(h, v.Dict, depth)
		data := v.Data
		s.attempt(func() {
			if content, image := s.decode(v.Dict, v.Data, maxOther); image == nil {
				data = content
			}
		})
		s.hashed(h, data)
	case float64:
		h.Write(binary.BigEndian.AppendUint64([]byte("n"), math.Float64bits(math.Round(v*1000)/1000+0)))
	default:
		_, _ = fmt.Fprintf(h, "%T %v", v, v)
	}
	sum := h.Sum(nil)
	if isRef {
		s.values[ref] = sum
	}
	return sum
}

func (s *observer) entries(h hash.Hash, d Dict, depth int) {
	for _, key := range sortedKeys(d) {
		if !slices.Contains(unseen, key) && s.get(d[key]) != nil {
			_, _ = fmt.Fprintf(h, "/%s", key)
			h.Write(s.plain(d[key], depth+1))
		}
	}
}

// checkFont fails when a font has something of a character that isn't shown, or an order that comes from somewhere else
// than from what the characters are.
func (s *observer) checkFont(f *observed, count int) (err error) {
	defer s.endsIn(&err)
	codes := slices.SortedFunc(maps.Values(f.codes), func(a, b *shown) int { return cmp.Compare(a.code, b.code) })
	if len(codes) == 0 {
		if f.program != nil || f.type3 != nil || s.get(f.dict["ToUnicode"]) != nil || s.get(f.dict["Widths"]) != nil {
			tells("a font that nothing is shown with")
		}
		return nil
	}
	used := map[int]bool{}
	for _, c := range codes {
		used[codeNumber(c.code)] = true
	}
	for code := range f.meaning {
		if !used[code] {
			tells("a font with the meaning of a character that isn't shown")
		}
	}
	inner := s.dict(f.descendant)
	if f.encoding == nil {
		first := int(s.number(f.dict["FirstChar"], 0))
		widths, _ := get[Array](s.run, f.dict["Widths"])
		for i, width := range widths {
			if !used[first+i] && s.number(width, 0) != 0 {
				tells("a font with the width of a character that isn't shown")
			}
		}
		encoding, _ := get[Dict](s.run, f.dict["Encoding"])
		at := 0
		for _, entry := range first2(get[Array](s.run, encoding["Differences"])) {
			if number, ok := entry.(float64); ok {
				at = int(number)
				continue
			}
			if !used[at] {
				tells("a font with the name of a character that isn't shown")
			}
			at++
		}
	} else {
		widths, _ := s.cidWidths(inner["W"])
		for code := range widths {
			if !used[code] {
				tells("a font with the width of a character that isn't shown")
			}
		}
	}
	system := s.dict(inner["CIDSystemInfo"])
	own, _ := get[String](s.run, system["Ordering"])
	ordered := f.program != nil && (f.encoding == nil || string(own) == "Identity") || f.type3 != nil
	if ordered {
		var before *shown
		for _, c := range codes {
			if c.spaced {
				continue
			}
			c := *c
			c.sum = nil // which only counts for glyphs that look the same
			if f.type3 != nil {
				drawing, _ := get[*Stream](s.run, f.type3.procs[Name(f.type3.names[c.code[0]])])
				if drawing == nil {
					drawing = &Stream{}
				}
				c.look = sha256.Sum256(drawing.Data)
			}
			if before != nil && compareShown(before, &c) > 0 {
				tells("a font whose characters have an order")
			}
			before = &c
		}
	}
	if f.type3 != nil {
		s.allUsed(f.own)
		names := map[Name]bool{}
		for _, c := range codes {
			names[Name(f.type3.names[c.code[0]])] = true
		}
		for name := range f.type3.procs {
			if !names[name] {
				tells("a font with a drawing that isn't shown")
			}
		}
	}
	s.checkText(f, codes)
	name := s.name(f.dict["BaseFont"])
	if tag.MatchString(string(name)) != (f.program != nil || f.type3 != nil && name != "") || !counted(name, 10*count+100) {
		tells("a font with a mark of its own")
	}
	if f.program == nil {
		return nil
	}
	w := written{name: string(name), glyphs: make([]int, len(codes)), box: s.around(f.program, codes)}
	if f.encoding == nil {
		w.codes, w.names = make([]byte, len(codes)), make([]string, len(codes))
	} else {
		w.numbers = make([]int, len(codes))
	}
	last := 0
	for _, c := range codes {
		if c.glyph <= last && !c.spaced && ordered {
			tells("a font whose glyphs have an order")
		}
		if !c.spaced {
			last = c.glyph
		}
		if c.glyph < 1 || c.glyph > len(codes) || w.glyphs[c.glyph-1] != 0 {
			tells("a font with other glyphs than characters")
		}
		at := c.glyph - 1
		w.glyphs[at] = c.glyph
		if f.encoding == nil {
			w.codes[at], w.names[at] = c.code[0], f.glyphNames[c.code[0]]
		} else {
			w.numbers[at] = codeNumber(c.code)
		}
	}
	s.checkProgram(f, w)
	return nil
}

// checkProgram makes the program once more from the characters that are shown, so that it can't have anything else. The
// same mistake in making it could be there both times, so the glyphs are also counted without that.
func (s *observer) checkProgram(f *observed, w written) {
	shown := map[int]bool{}
	for _, glyph := range w.glyphs {
		shown[glyph] = true
	}
	if err := f.program.onlyHas(s.run, shown, w.codes); err != nil {
		tells(err.Error())
	}
	owner := f.dict
	if f.encoding != nil {
		owner = s.dict(f.descendant)
	}
	descriptor := s.dict(owner["FontDescriptor"])
	if box, ok := s.numbers(descriptor["FontBBox"], 4); !ok || [4]int{int(box[0]), int(box[1]), int(box[2]), int(box[3])} != w.box {
		tells("a font with the measures of a character that isn't shown")
	}
	// Programs work these out from all letters that a font once had.
	for _, key := range sortedKeys(descriptor) {
		want, fixed := map[Name]float64{"Ascent": lineAbove, "Descent": lineBelow, "CapHeight": 700, "StemV": 80}[key]
		if flags := s.number(descriptor["Flags"], 0); fixed && s.number(descriptor[key], 0) != want || flags != 4 && flags != 4|64 ||
			slices.Contains([]Name{"XHeight", "StemH", "Leading", "AvgWidth", "MaxWidth", "MissingWidth", "CharSet", "CIDSet"}, key) {
			tells("a font with measures of its own")
		}
	}
	if f.encoding != nil && s.number(owner["DW"], usualWidth) != usualWidth {
		tells("a font with a usual width of its own")
	}
	var made []byte
	key := Name("FontFile3")
	switch p := f.program; {
	case p.trueType != nil:
		key, made = "FontFile2", p.trueType.with(s.run, w.glyphs, w.codes)
	case p.cff != nil:
		made = p.cff.with(s.run, w)
	default:
		key = "FontFile"
		made, _ = p.type1.with(s.run, w)
	}
	stream, ok := get[*Stream](s.run, descriptor[key])
	if !ok {
		unsure("a font that can't be read")
	}
	if there, image := s.decode(stream.Dict, stream.Data, maxOther); image != nil || !bytes.Equal(there, made) {
		tells("a font with more than its characters")
	}
}

// checkText looks at the names of characters and at the table of what they mean.
func (s *observer) checkText(f *observed, codes []*shown) {
	meanings := map[string]String{}
	place := 0
	for _, c := range codes {
		if meaning := f.meaning[codeNumber(c.code)]; meaning != nil {
			meanings[c.code] = meaning
		}
		if !c.spaced {
			place++
		}
		if f.encoding != nil || f.program == nil && f.type3 == nil {
			continue // lookUp knows the names of fonts that aren't in the file
		}
		name := f.glyphNames[c.code[0]]
		// The space stands anywhere among the others.
		if c.spaced && countedName(name, len(codes)) {
			continue
		}
		if name != "" && !neutral(name) && name != neutralName(place) && name != neutralName(place+1) {
			tells("a font with a name of its own for a character")
		}
	}
	if stream, ok := get[*Stream](s.run, f.dict["ToUnicode"]); ok {
		if there, image := s.decode(stream.Dict, stream.Data, maxOther); image != nil || !bytes.Equal(there, meaningTable(meanings)) {
			tells("a font with more meanings than characters")
		}
	}
}

func first2[T any](value T, _ bool) T { return value }

// counted says whether the mark in a name is one of the first numbers.
func counted(name Name, most int) bool {
	number := 0
	if tag.MatchString(string(name)) {
		for _, letter := range name[:6] {
			number = number*26 + int(letter-'A')
		}
	}
	return number < most
}

func countedName(name string, most int) bool {
	for i := range most {
		if name == neutralName(i+1) {
			return true
		}
	}
	return false
}
