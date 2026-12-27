package pdfwrite

import (
	"fmt"
	"slices"
	"sync"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/Conava/dux-pdf/core/internal/appearance"
	"github.com/Conava/dux-pdf/core/internal/doc"
)

func (p Page) filled() bool {
	return slices.ContainsFunc(p.Changed, func(o doc.Override) bool { return o.Annot.Field != nil })
}

// form reads the form as it is now. It has a budget of its own, so that a file whose form could be shown can be saved.
func (f *file) form() (*formReader, error) {
	own := *f
	own.weighed = map[int]bool{}
	own.allow()
	return readForm(&own)
}

// allow starts counting again.
func (f *file) allow() { f.left = fewElements + int(f.data.Size()/4) }

// fill gives the filled fields their values and looks. It has to come before anything moves the annotations of a page.
func (w *writer) fill(pages []Page) error {
	if !slices.ContainsFunc(pages, Page.filled) {
		return nil
	}
	form, err := w.form()
	if err != nil {
		return err
	}
	written := map[int]bool{}
	for at, page := range pages {
		if !page.filled() {
			continue
		}
		fields := map[int]int{} // by the index of a place
		if at < len(form.form.Pages) {
			for _, spot := range form.form.Pages[at] {
				fields[form.form.Fields[spot.Field].Places[spot.Place].Index] = spot.Field
			}
		}
		d, list, err := w.annots(at)
		if err != nil {
			return err
		}
		relist := false
		for i := range page.Changed {
			o := &page.Changed[i]
			value := o.Annot.Field
			if value == nil {
				continue
			}
			if o.Index >= len(list) {
				return fmt.Errorf("no field %d", o.Index)
			}
			widget, err := w.DereferenceDict(list[o.Index])
			if err != nil {
				return err
			}
			if widget == nil {
				return fmt.Errorf("field %d is empty", o.Index)
			}
			if err := w.show(widget, o); err != nil {
				return err
			}
			if ref, ok := list[o.Index].(types.IndirectRef); ok {
				w.rewrite(ref)
			} else {
				list[o.Index], relist = widget, true
			}
			if field, ok := fields[o.Index]; ok && !value.Same && !written[field] && value.Type.HoldsValue() {
				written[field] = true
				w.setValue(form, field, value)
			}
		}
		if relist {
			if err := w.relist(at, d, list); err != nil {
				return err
			}
		}
	}
	if len(written) == 0 {
		return nil
	}
	return w.withoutXFA()
}

// show changes how one place looks. Other programs may share the dictionary with its looks between places.
func (w *writer) show(widget types.Dict, o *doc.Override) error {
	field := o.Annot.Field
	button := field.Type == doc.Checkbox || field.Type == doc.Radio
	looks, err := w.DereferenceDict(widget["AP"])
	if err != nil {
		return err
	}
	states, _ := w.Dereference(looks["N"])
	known, _ := states.(types.Dict)
	if button {
		widget["AS"] = types.Name(stateOff)
		if field.State != "" {
			widget["AS"] = stateName(known, field.State)
		}
	}
	if !o.Look {
		return nil
	}
	draw := func(field doc.Field) (types.IndirectRef, error) {
		form, err := appearance.Build(doc.Annot{Kind: doc.FormPart, Field: &field})
		if err != nil {
			return types.IndirectRef{}, fmt.Errorf("%w: %w", ErrDraw, err)
		}
		return w.xobject(&form)
	}
	if !button {
		ref, err := draw(*field)
		widget["AP"] = types.Dict{"N": ref}
		return err
	}
	on, off := *field, *field
	on.State, off.State = field.On, ""
	chosen, err := draw(on)
	if err != nil {
		return err
	}
	empty, err := draw(off)
	widget["AP"] = types.Dict{"N": types.Dict{string(stateName(known, field.On)): chosen, stateOff: empty}}
	return err
}

// stateName is the name in the file that is read as this state.
func stateName(known types.Dict, state string) types.Name {
	for name := range known {
		if decoded(types.Name(name)) == state {
			return types.Name(name)
		}
	}
	var name []byte
	for _, r := range state {
		if b, ok := nameBytes()[r]; ok {
			name = append(name, b)
		} else {
			name = append(name, string(r)...)
		}
	}
	return types.Name(name)
}

var nameBytes = sync.OnceValue(func() map[rune]byte {
	bytes := map[rune]byte{}
	for b := 255; b > 0; b-- {
		if r := []rune(decoded(types.Name([]byte{byte(b)}))); len(r) == 1 {
			bytes[r[0]] = byte(b)
		}
	}
	return bytes
})

// setValue writes the value to every object that stands for the field.
func (w *writer) setValue(form *formReader, field int, f *doc.Field) {
	var value, chosen types.Object
	first := ""
	button := f.Type == doc.Checkbox || f.Type == doc.Radio
	if len(f.Values) > 0 {
		first = f.Values[0]
	}
	switch f.Type {
	case doc.Checkbox, doc.Radio:
	case doc.ListField:
		taken := make(map[string]bool, len(f.Values))
		for _, value := range f.Values {
			taken[value] = true
		}
		var values, indexes types.Array
		for i, o := range form.form.Fields[field].Options {
			if taken[o.Export] {
				values, indexes = append(values, text(o.Export)), append(indexes, types.Integer(i))
			}
		}
		if value = values; len(values) == 1 {
			value = values[0]
		}
		chosen = indexes
	default:
		value = text(first)
	}
	for i, n := range form.nodesOf(field) {
		if button && i == 0 {
			value = types.Name(stateOff)
			if first != "" {
				value = form.stateName(field, first)
			}
		}
		n.dict["V"] = value
		delete(n.dict, "RV") // the same text with formatting, which would be shown instead
		delete(n.dict, "I")
		if list, _ := chosen.(types.Array); len(list) > 0 {
			n.dict["I"] = list
		}
		w.rewriteNode(n)
	}
}

// nodesOf has the objects that stand for a field.
func (r *formReader) nodesOf(field int) []*formNode {
	if r.byField == nil {
		r.byField = make([][]*formNode, len(r.form.Fields))
		for _, n := range r.all {
			if n.field > 0 {
				r.byField[n.field-1] = append(r.byField[n.field-1], n)
			}
		}
	}
	return r.byField[field]
}

// stateName looks at the places of the field, which have the name in their looks.
func (r *formReader) stateName(field int, state string) types.Name {
	for _, p := range r.form.Fields[field].Places {
		if p.On != state {
			continue
		}
		_, list, err := r.annots(p.Page)
		if err != nil || p.Index >= len(list) {
			continue
		}
		widget := as[types.Dict](r, list[p.Index])
		return stateName(as[types.Dict](r, as[types.Dict](r, widget["AP"])["N"]), state)
	}
	return stateName(nil, state)
}

func (w *writer) rewriteNode(n *formNode) {
	for ; n != nil; n = n.parent {
		if n.number > 0 {
			w.Write.IncrementWithObjNr(n.number)
			return
		}
	}
	w.rewriteForm()
}

// rewriteForm is for the entries of the form itself, which is often a part of the catalog.
func (w *writer) rewriteForm() {
	if catalog, err := w.Catalog(); err == nil {
		if ref, ok := catalog["AcroForm"].(types.IndirectRef); ok {
			w.rewrite(ref)
			return
		}
	}
	w.rewrite(*w.Root)
}

// withoutXFA removes the same form in Adobe's format, which has the old values and is shown first by Adobe's reader.
func (w *writer) withoutXFA() error {
	catalog, err := w.Catalog()
	if err != nil {
		return err
	}
	form, err := w.DereferenceDict(catalog["AcroForm"])
	if err != nil || form["XFA"] == nil {
		return err
	}
	delete(form, "XFA")
	w.rewriteForm()
	return nil
}
