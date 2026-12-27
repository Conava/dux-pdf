package pdfwrite

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/forms"
)

var (
	// The value of a field can stand in all of these, and in those of its parents.
	valuesOfField = []string{"V", "DV", "RV", "I", "TI", "SV", "Lock"}
	ofParents     = append([]string{"Opt", "AA"}, valuesOfField...)
)

// settle has the file forget what was redacted of its form.
func (w *writer) settle(fields []doc.Settled) error {
	if len(fields) == 0 {
		return nil
	}
	r, err := w.form()
	if err != nil {
		return err
	}
	settled, err := r.settled(fields)
	if err != nil {
		return err
	}
	for i := range r.all {
		if n := r.all[i]; n.field > 0 {
			if _, ok := settled[n.field-1]; ok {
				w.detach(r, n)
			}
		}
	}
	for _, n := range r.all {
		field := r.ownerOf(n)
		if s, ok := settled[field]; ok && w.forget(r, n, s) {
			w.rewriteNode(n)
		}
	}
	if order := r.list(r.common["CO"]); r.err == nil {
		left := slices.DeleteFunc(slices.Clone(order), func(o types.Object) bool {
			_, ok := settled[r.calculated(o)]
			return ok
		})
		if len(left) < len(order) {
			if r.common["CO"] = left; len(left) == 0 {
				delete(r.common, "CO")
			}
			w.rewriteForm()
		}
	}
	return r.err
}

// settledField is what of a field has to go.
type settledField struct {
	doc.Settled
	options []doc.Option
	unread  bool // its options are too many or too long
	kind    doc.FieldType
}

// settled finds the fields by one of their places.
func (r *formReader) settled(fields []doc.Settled) (map[int]settledField, error) {
	settled := map[int]settledField{}
	for _, s := range fields {
		i := r.fieldAt(s.Page, s.Index)
		if i < 0 {
			return nil, errors.New("a field isn't where it was")
		}
		f := &r.form.Fields[i]
		field := settledField{Settled: s, kind: f.Type, unread: len(f.Options) == 0}
		for _, at := range s.Options {
			if at < 0 || at >= len(f.Options) {
				return nil, errors.New("a field has other options than before")
			}
			field.options = append(field.options, f.Options[at])
		}
		settled[i] = field
	}
	return settled, nil
}

// fieldAt is -1 for an entry of the page's annotations that is no place of a field.
func (r *formReader) fieldAt(page, index int) int {
	if page < len(r.form.Pages) {
		for _, spot := range r.form.Pages[page] {
			if r.form.Fields[spot.Field].Places[spot.Place].Index == index {
				return spot.Field
			}
		}
	}
	return -1
}

// ownerOf finds the field that a node or a place below it belongs to, or -1.
func (r *formReader) ownerOf(n *formNode) int {
	for n.field == 0 && n.parent != nil && r.partName(n) == "" {
		n = n.parent
	}
	return max(n.field-1, -1)
}

func (r *formReader) calculated(o types.Object) int {
	ref, _ := o.(types.IndirectRef)
	for n := r.nodes[ref.ObjectNumber.Value()]; n != nil; n = n.parent {
		if n.field > 0 {
			return n.field - 1
		}
	}
	return -1
}

// detach gives all below the parents of a field what they had from there, so that it can change for one of them.
func (w *writer) detach(r *formReader, n *formNode) {
	var parents []*formNode
	for at := n.parent; at != nil; at = at.parent {
		parents = append(parents, at)
	}
	for _, parent := range slices.Backward(parents) {
		var keys []string
		for _, key := range ofParents {
			if parent.dict[key] != nil {
				keys = append(keys, key)
			}
		}
		if len(keys) == 0 {
			continue
		}
		r.charge(len(r.all))
		for _, below := range r.all {
			if below.parent != parent || r.err != nil {
				continue
			}
			for _, key := range keys {
				if below.dict[key] == nil {
					r.charge(elements(parent.dict[key], 0))
					below.dict[key] = parent.dict[key].Clone()
				}
			}
			w.rewriteNode(below)
		}
		without(parent.dict, keys)
		w.rewriteNode(parent)
	}
}

func (w *writer) forget(r *formReader, n *formNode, s settledField) (changed bool) {
	if changed = r.withoutScripts(n.dict, s.KeepsValue); s.KeepsValue {
		return changed
	}
	changed = without(n.dict, valuesOfField) || changed
	switch s.kind {
	case doc.Checkbox, doc.Radio:
		changed = without(n.dict, []string{"Opt"}) || changed
		if n.dict["AS"] != nil {
			n.dict["AS"], changed = types.Name(stateOff), true
		}
	case doc.Dropdown, doc.ListField:
		changed = r.withoutOptions(n.dict, s) || changed
		fallthrough
	default:
		changed = without(n.dict, []string{"AP"}) || changed
	}
	return changed
}

// withoutScripts removes the calculation of a field, and with its value all but the usual scripts for numbers.
func (r *formReader) withoutScripts(d types.Dict, keepsValue bool) (changed bool) {
	if !keepsValue && as[types.Name](r, as[types.Dict](r, d["A"])["S"]) == "JavaScript" {
		delete(d, "A")
		changed = true
	}
	events := as[types.Dict](r, d["AA"])
	left := types.Dict{}
	for key, action := range events {
		stays := keepsValue && key != "C"
		if !keepsValue && (key == "F" || key == "K") {
			script, known := r.action(action)
			_, number := forms.Number(strings.Replace(script, "AFNumber_Keystroke", "AFNumber_Format", 1))
			stays = known && number
		}
		if stays {
			left[key] = action
		}
	}
	if len(left) == len(events) {
		return changed
	}
	// Other fields may share the list.
	if d["AA"] = left; len(left) == 0 {
		delete(d, "AA")
	}
	return true
}

// withoutOptions leaves out those that showed the value. Of a list that was never read all go.
func (r *formReader) withoutOptions(d types.Dict, s settledField) (changed bool) {
	list := r.list(d["Opt"])
	if len(list) == 0 {
		return false
	}
	if s.unread {
		delete(d, "Opt")
		return true
	}
	left := slices.DeleteFunc(slices.Clone(list), func(entry types.Object) bool {
		export, label := r.option(entry)
		return slices.ContainsFunc(s.options, func(o doc.Option) bool { return o.Export == export || o.Label == label })
	})
	if len(left) < len(list) {
		d["Opt"], changed = left, true
	}
	return changed
}

func (r *formReader) option(entry types.Object) (export, label string) {
	first, second := entry, entry
	if pair, ok := r.at(entry).(types.Array); ok {
		if len(pair) == 0 {
			return "", ""
		}
		first, second = pair[0], pair[min(len(pair)-1, 1)]
	}
	export, _ = r.text(first, maxFieldText)
	label, _ = r.text(second, maxFieldText)
	return export, label
}

// ofValues adds what the original says about values that are gone: the objects with a value to fields, and the streams
// with one or with a look of one to streams. A place that stays and says none can look like one that goes, so it is
// allowed. gone has the numbers of what is never looked at from other places, and gets those of the fields.
func (p *printer) ofValues(r *formReader, settled map[int]settledField, fields, streams, allowed prints, gone map[int]bool) error {
	before := maps.Clone(gone)
	for _, n := range r.all {
		s, ok := settled[r.ownerOf(n)]
		if !ok || s.KeepsValue {
			continue
		}
		goes := before[n.number]
		if n.number > 0 {
			gone[n.number] = true
		}
		looks := p.tracer(before, false)
		if s.kind != doc.Checkbox && s.kind != doc.Radio { // these have a look for each state
			if err := looks.from(n.dict["AP"]); err != nil {
				return err
			}
		}
		for _, key := range []string{"V", "DV", "RV"} {
			if ref, ok := n.dict[key].(types.IndirectRef); ok {
				looks.seen[ref.ObjectNumber.Value()] = true
			}
		}
		for number := range looks.seen {
			if err := p.stream(number, streams); err != nil {
				return err
			}
		}
		if !slices.ContainsFunc([]string{"V", "DV", "RV"}, func(key string) bool { return r.says(n.dict[key]) }) {
			if !goes {
				if err := p.dict(n.dict, allowed); err != nil {
					return err
				}
			}
			continue
		}
		if err := p.dict(n.dict, fields); err != nil {
			return err
		}
	}
	return r.err
}

// says is false for what a field without a value can have as well.
func (r *formReader) says(o types.Object) bool {
	switch o := r.at(o).(type) {
	case nil:
		return false
	case types.StringLiteral, types.HexLiteral:
		text, fits := r.text(o, maxFieldText)
		return !fits || text != ""
	case types.Name:
		return o != stateOff && o != ""
	case types.Array:
		return len(o) > 0
	}
	return true
}

// placed is an original with its form, to find what became of its fields.
type placed struct {
	*formReader
	settled map[int]settledField
}

// forgotten fails when a field of the result still has something of what the original said. Which one it is follows from
// the order of the annotations. The value itself is compared by whoever knows the new one.
func (f *file) forgotten(originals []placed, pages []Traced) error {
	if !slices.ContainsFunc(originals, func(o placed) bool { return len(o.settled) > 0 }) {
		return nil
	}
	result, err := f.form()
	if err != nil {
		return fmt.Errorf("read the form of the result: %w", err)
	}
	nodes := map[int][]*formNode{}
	for _, n := range result.all {
		if field := result.ownerOf(n); field >= 0 {
			nodes[field] = append(nodes[field], n)
		}
	}
	for page, from := range pages {
		o := originals[from.File]
		if len(o.settled) == 0 {
			continue
		}
		var leaves []int
		if from.Redaction != nil {
			leaves = from.Redaction.Annots
		}
		before, err := o.entries(from.Index, leaves)
		if err != nil {
			return err
		}
		after, err := result.entries(page, nil)
		if err != nil {
			return err
		}
		for i, index := range before {
			s, ok := o.settled[o.fieldAt(from.Index, index)]
			if !ok {
				continue
			}
			if i >= len(after) {
				return errors.New("a page of the result lacks fields")
			}
			field := result.fieldAt(page, after[i])
			if field < 0 {
				_, list, err := f.annots(page)
				if err != nil {
					return err
				}
				widget, err := f.annotation(list[after[i]])
				if err != nil {
					return err
				}
				if result.remembers(widget, s) || !s.KeepsValue && widget["V"] != nil {
					return errRemembers
				}
				continue
			}
			for _, n := range nodes[field] {
				if result.remembers(n.dict, s) || !s.KeepsValue && n.field == 0 && n.dict["V"] != nil {
					return errRemembers
				}
			}
			delete(nodes, field) // all its places are the same field
		}
	}
	return cmp.Or(result.err, f.ctx.Err())
}

var errRemembers = fmt.Errorf("%w: the value of a field", ErrLeftover)

// entries are the places in the page's list of annotations that lead to one, without some with all that goes with them.
func (r *formReader) entries(page int, without []int) (places []int, err error) {
	_, list, err := r.annots(page)
	if err != nil {
		return nil, err
	}
	leaves, err := r.together(list, without, map[int]bool{})
	if err != nil {
		return nil, err
	}
	for i, o := range list {
		found, err := r.Dereference(o)
		if err != nil {
			return nil, err
		}
		if !leaves[i] && !leadsNowhere(o, found) {
			places = append(places, i)
		}
	}
	return places, nil
}

func (r *formReader) remembers(d types.Dict, s settledField) bool {
	own := d.Clone().(types.Dict)
	if r.withoutScripts(own, s.KeepsValue) {
		return true
	}
	if s.KeepsValue {
		return false
	}
	return slices.ContainsFunc(valuesOfField, func(key string) bool { return !slices.Contains([]string{"V", "I"}, key) && d[key] != nil }) ||
		r.withoutOptions(own, s)
}
