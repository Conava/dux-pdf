package redact

import (
	"math"
)

// type3 is a font whose glyphs are small content streams.
type type3 struct {
	own    *scope
	procs  Dict
	names  [256]string
	matrix matrix
	// rawWidth is in the units of the drawings.
	rawWidth func(code int) float64
}

// renumbered completes the dictionary of a new font.
func (t *type3) renumbered(r *run, d, old Dict, order []*shown, names []string) error {
	procs := Dict{}
	// The height of a line, in the units of the drawings.
	const under, over = -0.25, 0.95
	box := rect{0, under / math.Abs(t.matrix[3]), 0, over / math.Abs(t.matrix[3])}
	for i, s := range order {
		if s.proc == nil {
			continue
		}
		procs[Name(names[i])] = r.add(s.proc)
		content, _ := r.unpacked(s.proc, maxOther)
		if drawn, ok := r.boxOfDrawing(content, t.own); !ok {
			box = rect{} // four zeros say that nothing is known
		} else if box != (rect{}) && !drawn.empty() {
			box = box.union(drawn)
		}
	}
	if math.IsInf(box.y1, 0) {
		box = rect{}
	}
	sides := boxOf(box)
	d["CharProcs"], d["FontBBox"] = procs, Array{float64(sides[0]), float64(sides[1]), float64(sides[2]), float64(sides[3])}
	d["FontMatrix"] = Array{t.matrix[0], t.matrix[1], t.matrix[2], t.matrix[3], t.matrix[4], t.matrix[5]}
	name := untagged(r.name(r.dict(old["FontDescriptor"])["FontName"]))
	if descriptor := r.descriptor(old["FontDescriptor"], name, &[4]int{}); descriptor != nil {
		delete(descriptor, "FontBBox")
		d["FontDescriptor"] = descriptor
	}
	return nil
}

func (t *type3) only(codes map[string]bool) Dict {
	d := Dict{}
	for code := range codes {
		name := Name(t.names[code[0]])
		if proc, ok := t.procs[name]; ok {
			d[name] = proc
		}
	}
	return d
}

func (f *font) fromContent(s *scope) {
	t := &type3{matrix: matrix{0.001, 0, 0, 0.001, 0, 0}}
	t.procs, _ = get[Dict](s.run, f.dict["CharProcs"])
	if m, ok := s.numbers(f.dict["FontMatrix"], 6); ok {
		t.matrix = matrix(m)
	}
	t.names, _ = f.names(s.run)
	if resources, ok := get[Dict](s.run, f.dict["Resources"]); ok {
		t.own = newScope(s.run, resources)
	}
	f.type3 = t
	f.glyphNames = t.names
	widths := f.simpleWidths(s.run, t.names)
	t.rawWidth = func(code int) float64 {
		width, _ := widths(code)
		return width * 1000
	}
	f.width = func(code int) (float64, bool) {
		width, ok := widths(code)
		return width * 1000 * t.matrix[0], ok && t.matrix[1] == 0
	}
	f.draw = func(r *run, code int) (ink, []rect) {
		proc, ok := t.procs[Name(t.names[code])]
		if !ok {
			return inkNone, nil
		}
		content, ok := r.unpacked(proc, maxOther)
		if !ok {
			return inkUnknown, nil
		}
		box, ok := r.drawnBox(content, t.own, 0)
		if !ok {
			return inkUnknown, nil
		}
		if box.empty() {
			return inkNone, nil
		}
		return inkKnown, []rect{t.matrix.box(box)}
	}
}

// boxOfDrawing is for a character that is known to be readable.
func (r *run) boxOfDrawing(content []byte, s *scope) (box rect, ok bool) {
	defer func() {
		if problem, failed := recover().(failure); failed {
			if r.ctx.Err() != nil || r.work < 0 {
				panic(problem)
			}
			ok = false
		}
	}()
	return r.drawnBox(content, s, 0)
}

// drawnBox returns how far a content stream without text reaches. ok is false when it has something else inside.
func (r *run) drawnBox(content []byte, s *scope, depth int) (box rect, ok bool) {
	if depth > maxDepth {
		return nowhere, false
	}
	type level struct {
		at    matrix
		width float64
	}
	box = nowhere
	now := level{identity, 1}
	var stack []level
	reach := func(p point, by float64) {
		by *= now.at.scale()
		q := now.at.apply(p)
		box = box.with(point{q.x - by, q.y - by}).with(point{q.x + by, q.y + by})
	}
	square := func() {
		for _, p := range (rect{0, 0, 1, 1}).corners() {
			reach(p, 0)
		}
	}
	l := &lexer{src: content}
	var args []any
	for {
		value, more, err := l.next(0)
		if err != nil {
			return nowhere, false
		}
		if r.spend(1); !more {
			break
		}
		op, isOperator := value.(keyword)
		if !isOperator {
			if args = append(args, value); len(args) > maxOperands {
				return nowhere, false
			}
			continue
		}
		if op == "BI" {
			if _, _, ok := r.inlineData(l, s, true); !ok {
				return nowhere, false
			}
			square()
			args = args[:0]
			continue
		}
		if !fits(operators[op], args) {
			return nowhere, false
		}
		n := make([]float64, 0, 6)
		for _, arg := range args {
			if number, ok := arg.(float64); ok {
				n = append(n, number)
			}
		}
		if len(args) > 0 && s == nil {
			if _, named := args[len(args)-1].(Name); named && op != "ri" && op != "BMC" && op != "MP" {
				unsure("a font that uses what the page has")
			}
		}
		switch op {
		case "q":
			stack = append(stack, now)
		case "Q":
			if len(stack) > 0 {
				now, stack = stack[len(stack)-1], stack[:len(stack)-1]
			}
		case "cm":
			now.at = matrix(n).then(now.at)
		case "w":
			now.width = math.Abs(n[0])
		case "m", "l", "c", "v", "y":
			for i := 0; i < len(n); i += 2 {
				reach(point{n[i], n[i+1]}, now.width/2)
			}
		case "re":
			reach(point{n[0], n[1]}, now.width/2)
			reach(point{n[0] + n[2], n[1] + n[3]}, now.width/2)
			reach(point{n[0], n[1] + n[3]}, now.width/2)
			reach(point{n[0] + n[2], n[1]}, now.width/2)
		case "Do":
			value := s.find("XObject", args[0].(Name))
			stream, ok := get[*Stream](r, value)
			if !ok {
				break
			}
			if r.name(stream.Dict["Subtype"]) == "Image" {
				square()
				break
			}
			inner, ok := r.unpacked(value, maxOther)
			if !ok {
				return nowhere, false
			}
			r.spend(len(inner) / 16)
			at := identity
			if m, ok := r.numbers(stream.Dict["Matrix"], 6); ok {
				at = matrix(m)
			}
			own := s
			if resources, ok := get[Dict](r, stream.Dict["Resources"]); ok {
				own = newScope(r, resources)
			}
			part, ok := r.drawnBox(inner, own, depth+1)
			if !ok {
				return nowhere, false
			}
			if !part.empty() {
				box = box.union(at.then(now.at).box(part))
			}
		case "gs":
			d := r.dict(s.find("ExtGState", args[0].(Name)))
			now.width = r.number(d["LW"], now.width)
		case "Tj", "TJ", "'", `"`, "sh":
			return nowhere, false
		}
		args = args[:0]
	}
	return box, true
}
