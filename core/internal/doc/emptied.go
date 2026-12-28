package doc

import (
	"errors"
	"maps"
	"slices"
)

// Emptied is a field that lost its value for good, since one of its places was in an area to redact. Nothing that a
// file or a page says about the value counts any more, only what was filled in later.
type Emptied struct {
	Source string `json:"source"`
	// Page and Index are one of its places in the source.
	Page  int `json:"page"`
	Index int `json:"index"`
	// Options are the choices that showed a value, by their place in the list. They are gone too.
	Options []int `json:"lost,omitempty"`
	times   int   // counts the redactions, so that a value from before the last one can be told
}

// RedactedField is a field that is emptied, with the places it still has.
type RedactedField struct {
	Emptied
	FilledField
	held []string // what it had until now
}

func (e *Emptied) check() error {
	if e.Page < 0 || e.Index < 0 || len(e.Options) > maxListed || !slices.IsSorted(e.Options) {
		return newError(CodeInvalid, "a field to redact has no usable place")
	}
	return nil
}

// empty adds the fields to those of the state. It is for a state that nobody has yet.
func (s *State) empty(fields []RedactedField) error {
	if len(fields) == 0 {
		return nil
	}
	type place struct {
		source      string
		page, index int
	}
	s.Emptied = slices.Clone(s.Emptied)
	known := make(map[place]int, len(s.Emptied))
	for i, e := range s.Emptied {
		known[place{e.Source, e.Page, e.Index}] = i
	}
	for i := range fields {
		e := fields[i].Emptied
		if err := e.check(); err != nil {
			return err
		}
		at, again := known[place{e.Source, e.Page, e.Index}]
		if !again {
			at = len(s.Emptied)
			known[place{e.Source, e.Page, e.Index}] = at
			s.Emptied = append(s.Emptied, Emptied{Source: e.Source, Page: e.Page, Index: e.Index})
		}
		now := &s.Emptied[at]
		now.Options = slices.Compact(slices.Sorted(slices.Values(slices.Concat(now.Options, e.Options))))
		now.times = max(now.times+1, fields[i].After)
	}
	return nil
}

// field finds the one that has a place there, or -1.
func (f *Form) field(page, index int) int {
	if page < len(f.Pages) {
		for _, spot := range f.Pages[page] {
			if f.Fields[spot.Field].Places[spot.Place].Index == index {
				return spot.Field
			}
		}
	}
	return -1
}

// Form is what counts of the form of a source in this state. Emptied fields have no value and no calculation, and a
// calculation is gone when nothing is left that it takes.
func (s *State) Form(source string, form *Form) *Form {
	emptied := map[int]Emptied{}
	for _, e := range s.Emptied {
		if e.Source != source || form == nil {
			continue
		}
		if i := form.field(e.Page, e.Index); i >= 0 {
			emptied[i] = e
		}
	}
	if len(emptied) == 0 {
		return form
	}
	own := *form
	own.Fields = slices.Clone(form.Fields)
	for i, e := range emptied {
		f := &own.Fields[i]
		f.Values, f.Default, f.Formula, f.Calculated, f.emptied, f.gone = nil, nil, nil, false, e.times, true
		f.Options = nil
		for at, option := range form.Fields[i].Options {
			if !slices.Contains(e.Options, at) {
				f.Options = append(f.Options, option)
			}
		}
		f.Places = slices.Clone(f.Places)
		for at := range f.Places {
			f.Places[at].Export = f.Places[at].On
		}
	}
	for _, page := range s.Pages {
		if page.Source == source && page.Index < len(form.Pages) {
			own.showsOn(page)
		}
	}
	there := s.there(source)
	for i := range own.Fields {
		f := &own.Fields[i]
		if f.Formula == nil {
			continue
		}
		left, lost := false, false
		for _, input := range f.Formula.Inputs {
			lost = lost || own.Fields[input].gone
			left = left || there(&own.Fields[input])
		}
		if lost && !left {
			f.Formula, f.Calculated = nil, false
		}
	}
	return &own
}

// showsOn notes that emptied fields have a place on the page.
func (f *Form) showsOn(page *Page) {
	for _, spot := range f.Pages[page.Index] {
		if field := &f.Fields[spot.Field]; field.gone && page.Shows(field.Places[spot.Place].Index) {
			field.gone = false
		}
	}
}

// Shows says whether the annotation of the source at this index is still on the page.
func (p *Page) Shows(index int) bool { return !p.isDeleted(index) }

// there says which fields of a source the document still has. A field goes with the page it was on.
func (s *State) there(source string) func(f *FormField) bool {
	pages := map[int]bool{}
	for _, page := range s.Pages {
		if page.Source == source {
			pages[page.Index] = true
		}
	}
	known := map[*FormField]bool{} // a field can have thousands of places, and be asked for as often
	return func(f *FormField) bool {
		if f.gone {
			return false
		}
		there, asked := known[f]
		if !asked {
			there = len(f.Places) == 0 || slices.ContainsFunc(f.Places, func(p Place) bool { return pages[p.Page] })
			known[f] = there
		}
		return there
	}
}

// Settled is what a file has to forget about a field. KeepsValue is for a result that nothing calculates any more.
type Settled struct {
	Page, Index int // of one of its places
	KeepsValue  bool
	Options     []int
}

// Settled lists the fields of a source that lost their value or their calculation.
func (s *State) Settled(source string, form *Form) (settled []Settled) {
	own := s.Form(source, form)
	if own == form {
		return nil
	}
	options := map[int][]int{}
	for _, e := range s.Emptied {
		if e.Source == source {
			at := form.field(e.Page, e.Index)
			options[at] = append(options[at], e.Options...)
		}
	}
	for i := range own.Fields {
		f := &own.Fields[i]
		if len(f.Places) > 0 && (f.emptied > 0 || form.Fields[i].Formula != nil && f.Formula == nil) {
			settled = append(settled, Settled{f.Places[0].Page, f.Places[0].Index, f.emptied == 0, options[i]})
		}
	}
	return settled
}

// emptied adds the fields that have a place among what goes from the pages, with the places they have left.
func (env Env) emptied(op *RedactApply) error {
	goes := map[string]map[int]bool{}
	bySource := map[string][]*Page{}
	for i := range op.Pages {
		page := env.State.Page(op.Pages[i].Page)
		indexes := map[int]bool{}
		for _, id := range op.Pages[i].Annots {
			if _, index, fromFile := splitFileAnnotID(id); fromFile {
				indexes[index] = true
			}
		}
		if goes[page.ID] = indexes; len(indexes) > 0 {
			bySource[page.Source] = append(bySource[page.Source], page)
		}
	}
	type touched struct {
		form   *Form // as the file has it
		fields []int
	}
	forms := map[string]touched{}
	sources := slices.Sorted(maps.Keys(bySource))
	for _, source := range sources {
		form, now, err := env.formOrNone(bySource[source], goes)
		if form == nil || err != nil {
			if err != nil {
				return err
			}
			continue
		}
		fields := map[int]bool{}
		for _, page := range bySource[source] {
			if page.Index >= len(form.Pages) {
				continue
			}
			for _, spot := range form.Pages[page.Index] {
				if goes[page.ID][form.Fields[spot.Field].Places[spot.Place].Index] {
					fields[spot.Field] = true
				}
			}
		}
		t := touched{form: form}
		values := env.State.values(source, now)
		for _, i := range slices.Sorted(maps.Keys(fields)) {
			f := &form.Fields[i]
			if f.Type == PushButton {
				continue // it has no value
			}
			gone := RedactedField{held: slices.Clone(values.of(i))}
			gone.Emptied = Emptied{Source: source, Page: f.Places[0].Page, Index: f.Places[0].Index}
			gone.After = now.Fields[i].emptied + 1
			if gone.After == 1 {
				gone.held = append(gone.held, f.Values...)
			}
			if f.Type == Dropdown || f.Type == ListField {
				for at, o := range f.Options {
					if slices.Contains(gone.held, o.Export) || slices.Contains(gone.held, o.Label) {
						gone.Emptied.Options = append(gone.Emptied.Options, at)
						gone.held = append(gone.held, o.Label)
					}
				}
			}
			t.fields = append(t.fields, i)
			op.Fields = append(op.Fields, gone)
		}
		op.results += env.State.tellingResults(source, now, fields)
		forms[source] = t
	}
	if len(op.Fields) == 0 {
		return nil
	}
	next, _, err := op.Apply(env.State, &IDs{})
	if err != nil {
		return err
	}
	env.State = next
	at := 0
	for _, source := range sources {
		t := forms[source]
		if len(t.fields) == 0 {
			continue
		}
		now := next.Form(source, t.form)
		for _, i := range t.fields {
			op.Fields[at].FilledField = env.filled(source, &now.Fields[i], nil)
			at++
		}
	}
	return nil
}

// formOrNone gives the form as the file and as the state have it. One that can't be read is none, unless an entry goes
// that can be a field, since nobody knows then where else that one shows its value.
func (env Env) formOrNone(pages []*Page, goes map[string]map[int]bool) (form, now *Form, err error) {
	if env.WholeForm == nil {
		return nil, nil, nil
	}
	form, err = env.WholeForm(pages[0])
	if err == nil {
		return form, env.State.Form(pages[0].Source, form), nil
	}
	var coded interface{ Code() string }
	if !errors.As(err, &coded) || coded.Code() != CodeInvalid {
		return nil, nil, err // ended before it was read
	}
	for _, page := range pages {
		originals, failed := env.Annots(page)
		if failed != nil {
			return nil, nil, failed
		}
		for index := range goes[page.ID] {
			if index < len(originals) && originals[index].Shape == ShapeOfField {
				return nil, nil, newError(CodeRedact, "a field is in an area, and the form of this file can't be read")
			}
		}
	}
	return nil, nil, nil
}

// tellingResults counts the calculated fields that take one of the given fields and keep a result.
func (s *State) tellingResults(source string, form *Form, taken map[int]bool) (count int) {
	taken = maps.Clone(taken)
	values, there := s.values(source, form), s.there(source)
	for _, i := range form.Order {
		f := &form.Fields[i]
		if taken[i] || f.Formula == nil || !slices.ContainsFunc(f.Formula.Inputs, func(input int) bool { return taken[input] }) {
			continue
		}
		taken[i] = true
		if there(f) && len(values.of(i)) > 0 {
			count++
		}
	}
	return count
}

// Lost says how many fields lose a value, what these were, and how many results that were worked out from them stay.
func (op *RedactApply) Lost() (fields int, values []string, results int) {
	for i := range op.Fields {
		if held := op.Fields[i].held; len(held) > 0 {
			fields++
			values = append(values, held...)
		}
	}
	return fields, values, op.results
}
