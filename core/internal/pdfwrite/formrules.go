package pdfwrite

import (
	"cmp"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/forms"
)

func (r *formReader) action(o types.Object) (script string, known bool) {
	action := as[types.Dict](r, o)
	if as[types.Name](r, action["S"]) != "JavaScript" {
		return "", true
	}
	if stream, ok := r.at(action["JS"]).(types.StreamDict); ok {
		script, known = r.streamText(stream, forms.MaxScript)
	} else {
		script, known = r.text(action["JS"], forms.MaxScript)
	}
	return strings.TrimSpace(script), known && r.at(action["Next"]) == nil
}

func (r *formReader) actions(index int, d types.Dict) {
	events := as[types.Dict](r, d["AA"])
	f := &r.form.Fields[index]
	if script, known := r.action(events["C"]); !f.Calculated && (script != "" || !known) {
		f.Calculated = true
		function, names, ok := forms.Calculation(script)
		if ok && known && len(r.calculations) < maxFormulas {
			r.calculations = append(r.calculations, calculation{index, function, names})
		}
	}
	if script, known := r.action(events["F"]); known && f.Format == nil {
		if format, ok := forms.Number(script); ok {
			f.Format = &format
		}
	}
}

// press is what a click on a button with this dictionary does. The action of the annotation goes before those of its
// events, and everything but saving, printing and resetting is left alone.
func (r *formReader) press(widget types.Dict) *doc.Press {
	events := as[types.Dict](r, widget["AA"])
	for _, entry := range []types.Object{widget["A"], events["U"], events["D"]} {
		action := as[types.Dict](r, entry)
		switch as[types.Name](r, action["S"]) {
		case "Named":
			switch as[types.Name](r, action["N"]) {
			case "SaveAs":
				return &doc.Press{Kind: doc.PressSaveAs}
			case "Print":
				return &doc.Press{Kind: doc.PressPrint}
			}
		case "ResetForm":
			press := &doc.Press{Kind: doc.PressReset, Exclude: true}
			if action["Fields"] != nil {
				flags, _ := r.at(action["Flags"]).(types.Integer)
				press.Exclude = flags.Value()&1 != 0
				r.resets = append(r.resets, reset{press, r.list(action["Fields"])})
			}
			return press
		}
	}
	return nil
}

// listResets finds the fields that resets list, by name or as the object of a field. A group stands for all below it.
func (r *formReader) listResets() {
	for _, found := range r.resets {
		listed := map[int]bool{}
		r.charge(len(found.list))
		for _, entry := range found.list {
			var name string
			if ref, ok := entry.(types.IndirectRef); ok && r.nodes[ref.ObjectNumber.Value()] != nil {
				n := r.nodes[ref.ObjectNumber.Value()]
				if name = r.name(n); name == "" && n.field > 0 {
					listed[n.field-1] = true
				}
			} else {
				name, _ = r.text(entry, maxFieldName)
			}
			if r.err != nil {
				return
			}
			if name == "" {
				continue
			}
			for _, field := range r.named(name) {
				listed[field] = true
			}
		}
		found.press.Fields = slices.Sorted(maps.Keys(listed))
	}
}

func (r *formReader) signature(n *formNode) {
	value, _ := r.inherited(n, "V").(types.Dict)
	switch r.at(value["Contents"]) {
	case nil, types.HexLiteral(""), types.StringLiteral(""):
		return // prepared, but nobody has signed yet
	}
	if lock := as[types.Dict](r, n.dict["Lock"]); lock != nil {
		r.locks = append(r.locks, lock)
	}
	for _, entry := range r.list(value["Reference"]) {
		reference := as[types.Dict](r, entry)
		if as[types.Name](r, reference["TransformMethod"]) == "FieldMDP" {
			r.locks = append(r.locks, as[types.Dict](r, reference["TransformParams"]))
		}
	}
}

func (r *formReader) inTabOrder(page int, d types.Dict) {
	order := as[types.Name](r, d["Tabs"])
	if page >= len(r.form.Pages) || order != "R" && order != "C" {
		return
	}
	turned, err := r.file.inherited(d, "Rotate")
	if err != nil {
		return
	}
	shown := doc.Geometry{Rotation: as[types.Integer](r, turned).Value() / 90}
	spots := r.form.Pages[page]
	// The start and the size of each place, first across the lines and then along them.
	boxes := map[doc.Spot][4]float64{}
	for _, spot := range spots {
		b := shown.RectToPage(r.form.Fields[spot.Field].Places[spot.Place].Look.Rect)
		if order == "R" {
			b = [4]float64{b[1], b[0], b[3], b[2]}
		}
		boxes[spot] = b
	}
	by := func(side int) func(a, b doc.Spot) int {
		return func(a, b doc.Spot) int { return cmp.Compare(boxes[a][side], boxes[b][side]) }
	}
	slices.SortStableFunc(spots, by(0))
	for rest := spots; len(rest) > 0; {
		// What starts in the first half of a place is in the same line.
		first := boxes[rest[0]]
		end := sort.Search(len(rest), func(i int) bool { return boxes[rest[i]][0] > first[0]+first[2]/2 })
		slices.SortStableFunc(rest[:end], by(1))
		rest = rest[end:]
	}
}

func (r *formReader) named(name string) []int {
	from := func(name string) int {
		return sort.Search(len(r.sorted), func(i int) bool { return r.form.Fields[r.sorted[i]].Name >= name })
	}
	first := from(name)
	end := first
	for end < len(r.sorted) && r.form.Fields[r.sorted[end]].Name == name {
		end++
	}
	if end == first {
		first = from(name + ".")
		end = first
		for end < len(r.sorted) && strings.HasPrefix(r.form.Fields[r.sorted[end]].Name, name+".") {
			end++
		}
	}
	r.charge(1 + end - first)
	return r.sorted[first:end]
}

func (r *formReader) lock() {
	for _, lock := range r.locks {
		all := make([]bool, len(r.form.Fields))
		r.charge(len(all))
		action := as[types.Name](r, lock["Action"])
		// What isn't understood locks everything.
		include := action == "Include"
		if include || action == "Exclude" {
			for _, entry := range r.list(lock["Fields"]) {
				name, _ := r.text(entry, maxFieldName)
				for _, field := range r.named(name) {
					all[field] = true
				}
				if r.err != nil {
					return
				}
			}
		}
		for i, listed := range all {
			f := &r.form.Fields[i]
			f.Locked = f.Locked || listed == include
		}
	}
}

func (r *formReader) formulas() {
	left := maxInputs
	for _, c := range r.calculations {
		var inputs []int
		for _, name := range c.names {
			found := r.named(name)
			if len(found) > 0 && r.form.Fields[found[0]].Name == name {
				found = found[:1]
			}
			if left -= len(found); left < 0 || r.err != nil {
				return
			}
			inputs = append(inputs, found...)
		}
		r.form.Fields[c.field].Formula = &doc.Formula{Function: c.function, Inputs: inputs}
	}
	if len(r.calculations) == 0 {
		return
	}
	listed := map[int]bool{}
	add := func(field int) {
		if !listed[field] && r.form.Fields[field].Formula != nil {
			listed[field] = true
			r.form.Order = append(r.form.Order, field)
		}
	}
	for _, entry := range r.list(r.common["CO"]) {
		ref, _ := entry.(types.IndirectRef)
		for n := r.nodes[ref.ObjectNumber.Value()]; n != nil; n = n.parent {
			if n.field > 0 {
				add(n.field - 1)
				break
			}
		}
	}
	// Those that the list forgets come last.
	for _, c := range r.calculations {
		add(c.field)
	}
}
