package redact

import (
	ps "github.com/go-text/typesetting/font/cff/interpreter"
)

// outliner runs the small program of one glyph to find how far it reaches. Each step counts as work, since a short
// program can call others many times.
type outliner struct {
	run     *run
	cs      ps.CharstringReader
	type1   bool
	start   ps.Point
	flex    bool
	pushed  []float64
	accents []float64 // a glyph made of two others: how the second is moved, and the codes of both
	to      func(...float64)
}

// passOn hands on what was drawn, of which nothing else needs more than the bounds.
func (o *outliner) passOn() {
	if o.to != nil {
		for _, s := range o.cs.Segments {
			o.to(float64(s.Op))
			for _, p := range s.ArgsSlice() {
				o.to(float64(p.X), float64(p.Y))
			}
		}
	}
	o.cs.Segments = o.cs.Segments[:0]
}

func scaled(to func(...float64), scale float64) func(...float64) {
	return func(numbers ...float64) {
		for _, n := range numbers {
			to(n * scale)
		}
	}
}

func (o *outliner) Context() ps.Context {
	if o.type1 {
		return ps.Type1Charstring
	}
	return ps.Type2Charstring
}

func (o *outliner) Apply(m *ps.Machine, op ps.Operator) error {
	o.run.spend(2 + int(m.ArgStack.Top)/4)
	o.passOn()
	if o.type1 {
		return o.applyType1(m, op)
	}
	return o.applyType2(m, op)
}

func (o *outliner) applyType2(m *ps.Machine, op ps.Operator) (err error) {
	cs := &o.cs
	if op.IsEscaped {
		switch op.Operator {
		case 0: // dotsection, which fonts still have and which does nothing
		case 34:
			err = cs.Hflex(m)
		case 35:
			err = cs.Flex(m)
		case 36:
			err = cs.Hflex1(m)
		case 37:
			err = cs.Flex1(m)
		default:
			return damagedFont{}
		}
		m.ArgStack.Clear()
		return err
	}
	switch op.Operator {
	case 11:
		return m.Return()
	case 14:
		if top := m.ArgStack.Top; top >= 4 {
			o.accents = append([]float64{}, m.ArgStack.Vals[top-4:top]...)
		}
		return ps.ErrInterrupt
	case 10:
		return ps.LocalSubr(m)
	case 29:
		return ps.GlobalSubr(m)
	case 19, 20:
		cs.Hintmask(m)
		return nil
	case 1, 18:
		cs.Hstem(m)
	case 3, 23:
		cs.Vstem(m)
	case 21:
		err = cs.Rmoveto(m)
	case 24:
		err = cs.Rcurveline(m)
	case 25:
		err = cs.Rlinecurve(m)
	case 26:
		cs.Vvcurveto(m)
	case 27:
		cs.Hhcurveto(m)
	default:
		err = o.common(m, op.Operator)
	}
	m.ArgStack.Clear()
	return err
}

// common has the operators that both kinds share.
func (o *outliner) common(m *ps.Machine, op byte) error {
	switch op {
	case 4:
		return o.cs.Vmoveto(m)
	case 5:
		o.cs.Rlineto(m)
	case 6:
		o.cs.Hlineto(m)
	case 7:
		o.cs.Vlineto(m)
	case 8:
		o.cs.Rrcurveto(m)
	case 22:
		return o.cs.Hmoveto(m)
	case 30:
		o.cs.Vhcurveto(m)
	case 31:
		o.cs.Hvcurveto(m)
	default:
		return damagedFont{}
	}
	return nil
}

func (o *outliner) applyType1(m *ps.Machine, op ps.Operator) (err error) {
	args := m.ArgStack.Vals[:m.ArgStack.Top]
	if op.IsEscaped {
		switch op.Operator {
		case 0, 1, 2:
		case 6:
			o.accents = append([]float64{}, args[len(args)-4:]...)
			o.accents[0] += o.start.X - args[len(args)-5]
			return ps.ErrInterrupt
		case 7:
			o.start = ps.Point{X: args[0], Y: args[1]}
			o.cs.CurrentPoint = o.start
		case 12:
			divisor := m.ArgStack.Pop()
			m.ArgStack.Vals[m.ArgStack.Top-1] /= divisor
			return nil
		case 16:
			return o.other(m)
		case 17:
			if len(o.pushed) == 0 {
				return damagedFont{}
			}
			last := len(o.pushed) - 1
			m.ArgStack.Vals[m.ArgStack.Top] = o.pushed[last]
			m.ArgStack.Top++
			o.pushed = o.pushed[:last]
			return nil
		case 33:
			o.cs.CurrentPoint = ps.Point{X: args[0], Y: args[1]}
		default:
			return damagedFont{}
		}
		m.ArgStack.Clear()
		return nil
	}
	switch op.Operator {
	case 1, 3, 9:
	case 10:
		return ps.LocalSubr(m)
	case 11:
		return m.Return()
	case 13:
		o.start = ps.Point{X: args[0]}
		o.cs.CurrentPoint = o.start
	case 14:
		return ps.ErrInterrupt
	case 15:
		// The first fonts moved to a place with it. The specification leaves it out, and programs of today ignore it.
		if len(args) != 2 || args[0] != 0 || args[1] != 0 {
			return damagedFont{}
		}
	case 21:
		if !o.flex {
			err = o.cs.Rmoveto(m)
			break
		}
		// The points of a flat curve come as moves.
		o.cs.RelativeCurveTo(ps.Point{X: args[0], Y: args[1]}, ps.Point{}, ps.Point{})
	case 4, 22:
		if !o.flex {
			err = o.common(m, op.Operator)
			break
		}
		move := ps.Point{X: args[0]}
		if op.Operator == 4 {
			move = ps.Point{Y: args[0]}
		}
		o.cs.RelativeCurveTo(move, ps.Point{}, ps.Point{})
	default:
		err = o.common(m, op.Operator)
	}
	m.ArgStack.Clear()
	return err
}

// other is a call to one of the PostScript procedures that every interpreter knows.
func (o *outliner) other(m *ps.Machine) error {
	kind, count := int(m.ArgStack.Pop()), int32(m.ArgStack.Pop())
	if count < 0 || count > m.ArgStack.Top {
		return damagedFont{}
	}
	args := m.ArgStack.Vals[m.ArgStack.Top-count : m.ArgStack.Top]
	m.ArgStack.Top -= count
	o.pushed = o.pushed[:0]
	switch kind {
	case 0:
		o.flex = false
		if count == 3 {
			o.pushed = append(o.pushed, args[2], args[1])
		}
	case 1:
		o.flex = true
	case 2:
	case 3:
		o.pushed = append(o.pushed, 3)
	default:
		for i := count - 1; i >= 0; i-- {
			o.pushed = append(o.pushed, args[i])
		}
	}
	return nil
}

func (o *outliner) box() rect {
	b := o.cs.Bounds
	if b.Min == b.Max {
		return nowhere
	}
	return rect{b.Min.X, b.Min.Y, b.Max.X, b.Max.Y}
}

func (o *outliner) draw(data []byte, local, global [][]byte) error {
	err := new(ps.Machine).Run(data, local, global, o)
	o.passOn()
	return err
}

// outlined runs a program. byCode is for glyphs that are made of two others.
func outlined(r *run, data []byte, local, global [][]byte, type1 bool, byCode func(code int) ([]byte, bool), to func(...float64)) (rect, error) {
	draw := func(data []byte) (*outliner, error) {
		o := &outliner{run: r, type1: type1, to: to}
		return o, o.draw(data, local, global)
	}
	o, err := draw(data)
	if err != nil {
		return nowhere, err
	}
	box := o.box()
	if o.accents == nil {
		return box, nil
	}
	for i, move := range []point{{}, {o.accents[0], o.accents[1]}} {
		part, ok := byCode(int(o.accents[2+i]))
		if !ok {
			return nowhere, damagedFont{}
		}
		if to != nil {
			to(move.x, move.y)
		}
		inner, err := draw(part)
		if err != nil || inner.accents != nil {
			return nowhere, damagedFont{}
		}
		if one := inner.box(); !one.empty() {
			box = box.union(rect{one.x0 + move.x, one.y0 + move.y, one.x1 + move.x, one.y1 + move.y})
		}
	}
	return box, nil
}

func (r rect) times(scale float64) rect {
	if r.empty() {
		return r
	}
	return rect{r.x0 * scale, r.y0 * scale, r.x1 * scale, r.y1 * scale}
}

func (f *cffFont) box(r *run, index int) (rect, error) {
	if index < 0 || index >= len(f.glyphs) {
		return nowhere, nil
	}
	part := f.choice(index)
	box, err := outlined(r, f.glyphs[index], f.local[part], f.global, false, f.accent, nil)
	return box.times(f.scale[part]), err
}

func (f *cffFont) shape(r *run, index int, to func(...float64)) error {
	if index < 0 || index >= len(f.glyphs) {
		return nil
	}
	part := f.choice(index)
	_, err := outlined(r, f.glyphs[index], f.local[part], f.global, false, f.accent, scaled(to, f.scale[part]))
	return err
}

func (f *cffFont) accent(code int) ([]byte, bool) {
	index, ok := accentOf(f.names, code)
	return f.glyphs[index], ok
}
