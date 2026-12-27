package doc

import (
	"encoding/json/v2"
	"math"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	maxFieldRunes = 10_000
	// A record holds two objects for a place, and recovering takes 50,000 for one operation.
	maxFilledPlaces = 20_000
	// listFont is the size of a list that asks for one that fits.
	listFont = 12.0
)

// FormFill has every place of the fields it changes, with all it takes to draw them.
type FormFill struct {
	Fields []FilledField `json:"fields"`
	same   bool          // nothing to do, so it never gets into a record
}

type FilledField struct {
	Name   string    `json:"name"`
	Type   FieldType `json:"type"`
	Values []string  `json:"values,omitempty"`
	Shown  string    `json:"shown,omitempty"` // a number in its format
	// Options has the chosen one of a drop-down.
	Options []Option      `json:"options,omitempty"`
	Places  []FilledPlace `json:"places"`
	// After is how often the field was redacted before it got this value.
	After int `json:"after,omitzero"`
}

type FilledPlace struct {
	Page  string `json:"page"`
	Index int    `json:"index"`
	// Drawn says that Look is drawn in place of what the file has. Without it the file's look for State is shown.
	Drawn  bool      `json:"drawn,omitzero"`
	Look   FieldLook `json:"look,omitzero"`
	State  string    `json:"state,omitempty"`
	On     string    `json:"on,omitempty"`
	Hidden bool      `json:"hidden,omitzero"`
	// Options are those of a list around what is in sight.
	Options []Option `json:"options,omitempty"`
}

func (*FormFill) Type() string { return "form.fill" }

func (op *FormFill) Apply(s *State, ids *IDs) (*State, Change, error) {
	if op.same {
		return s, Change{}, nil
	}
	next, pages, err := s.fill(op.Fields, ids.nextRev())
	if err == nil && len(pages) == 0 {
		err = newError(CodeInvalid, "the fields show nowhere")
	}
	if err != nil {
		return nil, Change{}, err
	}
	return next, Change{Pages: true, Fields: true, AnnotPages: pages}, nil
}

// fill returns the pages that show one of the fields too, which can be none.
func (s *State) fill(fields []FilledField, rev int) (next *State, pages []string, err error) {
	filled := map[string][]Override{}
	places := 0
	for i := range fields {
		f := &fields[i]
		for k := range f.Places {
			p := &f.Places[k]
			if places++; places > maxFilledPlaces {
				return nil, nil, newError(CodeTooMany, "a field shows at more than %d places", maxFilledPlaces)
			}
			if p.Index < 0 || p.Drawn && !p.Look.writable() {
				return nil, nil, newError(CodeInvalid, "a place of a field can't be drawn")
			}
			if filled[p.Page] == nil {
				pages = append(pages, p.Page)
			}
			filled[p.Page] = append(filled[p.Page], f.at(p))
		}
	}
	if len(pages) == 0 {
		return s, nil, nil
	}
	at, err := s.find(pages)
	if err != nil {
		return nil, nil, err
	}
	missing := false
	next = s.edit(at, func(p *Page) {
		missing = !p.fill(filled[p.ID]) || missing
		p.Rev = rev
	})
	if missing {
		return nil, nil, newError(CodeNotFound, "a place of a field is gone")
	}
	return next, pages, nil
}

func (l *FieldLook) writable() bool {
	numbers := append([]float64{l.Size, l.Border}, l.Rect[:]...)
	return !slices.ContainsFunc(append(numbers, l.Dash...), func(n float64) bool { return !(math.Abs(n) <= math.MaxFloat64) })
}

// at is the annotation that takes the place of the field's own at p.
func (f *FilledField) at(p *FilledPlace) Override {
	options := f.Options
	if p.Options != nil {
		options = p.Options
	}
	return Override{Index: p.Index, Look: p.Drawn, Annot: Annot{
		ID: fileAnnotID(p.Page, p.Index), Kind: FormPart, Rect: p.Look.Rect,
		Field: &Field{Name: f.Name, Type: f.Type, Look: p.Look, Values: f.Values, Shown: f.Shown, Options: options, State: p.State, On: p.On, Hidden: p.Hidden, After: f.After},
	}}
}

// fill is for a page that isn't part of a state yet. A page can have thousands of places, so they go in at once.
func (p *Page) fill(places []Override) bool {
	slices.SortStableFunc(places, func(a, b Override) int { return a.Index - b.Index })
	merged := make([]Override, 0, len(p.Changed)+len(places))
	rest := p.Changed
	for i, place := range places {
		if p.isDeleted(place.Index) || i > 0 && places[i-1].Index == place.Index {
			return false
		}
		for len(rest) > 0 && rest[0].Index < place.Index {
			merged, rest = append(merged, rest[0]), rest[1:]
		}
		if len(rest) > 0 && rest[0].Index == place.Index {
			rest = rest[1:]
		}
		merged = append(merged, place)
	}
	p.Changed = append(merged, rest...)
	return true
}

// ButtonState is the look of its own that an annotation of the source shows.
type ButtonState struct {
	Index int
	State string // empty for off
}

// States are those of the filled checkboxes and radio buttons that are drawn as the file has them.
func (p *Page) States() []ButtonState {
	var states []ButtonState
	for i := range p.Changed {
		if o := &p.Changed[i]; o.Annot.Field != nil && !o.Look {
			states = append(states, ButtonState{o.Index, o.Annot.Field.State})
		}
	}
	return states
}

// fieldKey names a field of the source.
type fieldKey struct {
	source, name string
	kind         FieldType
}

// formValues has what the fields of a form hold in a state.
type formValues struct {
	form   *Form
	filled map[fieldKey][]string
	source string
}

func (s *State) values(source string, form *Form) formValues {
	v := formValues{form, map[fieldKey][]string{}, source}
	for _, page := range s.Pages {
		if page.Source == source {
			v.add(page)
		}
	}
	return v
}

// add leaves the values that are known.
func (v *formValues) add(page *Page) {
	for i := range page.Changed {
		f := page.Changed[i].Annot.Field
		if f == nil || f.Name == "" {
			continue
		}
		key := fieldKey{v.source, f.Name, f.Type}
		if _, known := v.filled[key]; !known {
			v.filled[key] = f.Values
		}
	}
}

func (v *formValues) of(field int) []string {
	f := &v.form.Fields[field]
	if values, ok := v.filled[fieldKey{v.source, f.Name, f.Type}]; ok {
		return values
	}
	return f.Values
}

// FieldValues gives the values of a field by its index in the form of the source, which is the one that Form returns.
func (s *State) FieldValues(source string, form *Form) func(field int) []string {
	values := s.values(source, form)
	return values.of
}

// AnnotID is the id of the source's annotation at this index.
func (p *Page) AnnotID(index int) string { return fileAnnotID(p.ID, index) }

func (env Env) form(page *Page) (*Form, error) {
	if env.Form == nil {
		return nil, nil
	}
	form, err := env.Form(page)
	if form == nil || err != nil {
		return nil, err
	}
	return env.State.Form(page.Source, form), nil
}

// spot finds a field by the id of one of its places.
func (env Env) spot(id string) (page *Page, form *Form, spot Spot, err error) {
	none := newError(CodeNotFound, "no field %q", id)
	pageID, index, fromFile := splitFileAnnotID(id)
	if page = env.State.Page(pageID); !fromFile || page == nil {
		return nil, nil, spot, none
	}
	if form, err = env.form(page); err != nil {
		return nil, nil, spot, err
	}
	if form == nil || page.Index >= len(form.Pages) || page.isDeleted(index) {
		return nil, nil, spot, none
	}
	for _, spot := range form.Pages[page.Index] {
		if form.Fields[spot.Field].Places[spot.Place].Index == index {
			return page, form, spot, nil
		}
	}
	return nil, nil, spot, none
}

// Field is the one that has a place with this id.
func (env Env) Field(id string) (*FormField, error) {
	_, form, spot, err := env.spot(id)
	if err != nil {
		return nil, err
	}
	return &form.Fields[spot.Field], nil
}

func decodeFormFill(raw []byte, env Env) (Operation, error) {
	var wire struct {
		Type   string   `json:"type"`
		ID     string   `json:"id"`
		Values []string `json:"values"`
	}
	if err := strict(raw, &wire); err != nil {
		return nil, err
	}
	if wire.Values == nil {
		return nil, newError(CodeInvalid, "values are missing")
	}
	page, form, spot, err := env.spot(wire.ID)
	if err != nil {
		return nil, err
	}
	field := &form.Fields[spot.Field]
	if form.Kind == XFAOnly || !field.Fillable() {
		return nil, newError(CodeInvalid, "this field can't be filled in")
	}
	now := env.State.values(page.Source, form)
	values, err := field.taken(wire.Values, now.of(spot.Field))
	if err != nil {
		return nil, err
	}
	if slices.EqualFunc(values, now.of(spot.Field), field.sameValue) {
		return &FormFill{same: true}, nil
	}
	op := &FormFill{Fields: []FilledField{env.filled(page.Source, field, values)}}
	op.Fields = append(op.Fields, env.results(page.Source, form, func(i int) []string {
		if i == spot.Field {
			return values
		}
		return now.of(i)
	})...)
	return op, nil
}

// results has the calculated fields that change with the values.
func (env Env) results(source string, form *Form, value func(field int) []string) []FilledField {
	if len(form.Order) == 0 {
		return nil
	}
	there := env.State.there(source)
	results := form.calculate(func(i int) ([]string, bool) { return value(i), there(&form.Fields[i]) })
	var filled []FilledField
	for _, i := range form.Order {
		f := &form.Fields[i]
		result, ok := results[i]
		if !ok || f.Locked || slices.EqualFunc([]string{result}, value(i), f.sameValue) {
			continue
		}
		if field := env.filled(source, f, []string{result}); len(field.Places) > 0 {
			filled = append(filled, field)
		}
	}
	return filled
}

// IsFill says whether an operation from the interface fills in a field.
func IsFill(raw []byte) bool {
	var head struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(raw, &head) == nil && head.Type == (*FormFill)(nil).Type()
}

// taken checks what the user entered and returns it as the field keeps it.
func (f *FormField) taken(values, now []string) ([]string, error) {
	if len(values) > 1 && !f.Multi || len(values) > maxListed {
		return nil, newError(CodeInvalid, "this field takes one value")
	}
	if f.Type != ListField && len(values) == 1 && values[0] == "" {
		values = nil
	}
	switch f.Type {
	case Checkbox, Radio:
		if len(values) == 0 {
			if f.KeepsOne && f.Type == Radio && len(now) > 0 {
				return nil, newError(CodeInvalid, "one of these buttons stays chosen")
			}
			return nil, nil
		}
		if !slices.ContainsFunc(f.Places, func(p Place) bool { return p.On == values[0] }) {
			return nil, newError(CodeInvalid, "this field has no such state")
		}
		return slices.Clone(values), nil
	case ListField:
		return f.chosen(values)
	}
	if len(values) == 0 {
		return nil, nil
	}
	// The value of a drop-down can be one of its own options with anything in it.
	if f.Type == Dropdown && slices.ContainsFunc(f.Options, func(o Option) bool { return o.Export == values[0] }) {
		return slices.Clone(values), nil
	}
	text := CleanText(values[0])
	if !slices.ContainsFunc(f.Places, func(p Place) bool { return p.Look.Multiline }) {
		text = strings.ReplaceAll(text, "\n", " ")
	}
	if f.Type == Dropdown {
		for _, o := range f.Options {
			if o.Label == text {
				return []string{o.Export}, nil
			}
		}
		if !f.Editable {
			return nil, newError(CodeInvalid, "this field has no such option")
		}
	}
	limit := maxFieldRunes
	if f.Type == TextField && f.MaxLen > 0 {
		limit = min(limit, f.MaxLen)
	}
	if utf8.RuneCountInString(text) > limit {
		return nil, newError(CodeInvalid, "this field takes %d characters", limit)
	}
	if text == "" {
		return nil, nil
	}
	if f.Format != nil {
		if plain, ok := f.Format.number(text); ok {
			text = plain
		}
	}
	return []string{text}, nil
}

// chosen puts them in the order of the list.
func (f *FormField) chosen(values []string) ([]string, error) {
	wanted := make(map[string]bool, len(values))
	for _, value := range values {
		wanted[value] = true
	}
	var chosen []string
	for _, o := range f.Options {
		if wanted[o.Export] {
			chosen = append(chosen, o.Export)
			delete(wanted, o.Export)
		}
	}
	if len(wanted) > 0 {
		return nil, newError(CodeInvalid, "this field has no such option")
	}
	return chosen, nil
}

func filledField(f *FormField, values []string) FilledField {
	filled := FilledField{Name: f.Name, Type: f.Type, Values: values, After: f.emptied}
	filled.Shown, _ = f.shown(values)
	if f.Type == Dropdown && len(values) > 0 {
		if i := slices.IndexFunc(f.Options, func(o Option) bool { return o.Export == values[0] }); i >= 0 {
			filled.Options = []Option{f.Options[i]}
		}
	}
	return filled
}

// filled has the field at all its places in the document.
func (env Env) filled(source string, f *FormField, values []string) FilledField {
	filled := filledField(f, values)
	places := map[int][]*Place{}
	for i := range f.Places {
		places[f.Places[i].Page] = append(places[f.Places[i].Page], &f.Places[i])
	}
	for _, page := range env.State.Pages {
		if page.Source != source {
			continue
		}
		for _, p := range places[page.Index] {
			if !page.isDeleted(p.Index) {
				filled.Places = append(filled.Places, f.place(page.ID, p, values))
			}
		}
	}
	return filled
}

func (f *FormField) place(page string, p *Place, values []string) FilledPlace {
	filled := FilledPlace{Page: page, Index: p.Index, Hidden: p.Hidden}
	switch f.Type {
	case Checkbox, Radio:
		if len(values) > 0 && p.On == values[0] {
			filled.State = p.On
		}
		if filled.Drawn = !p.hasLooks(); filled.Drawn {
			filled.On = p.On
		}
	case ListField:
		filled.Drawn, filled.Options = true, inSight(f.Options, values, &p.Look)
	default:
		filled.Drawn = true
	}
	if filled.Drawn {
		filled.Look = p.Look
		if _, red := f.shown(values); red {
			filled.Look.Color = "#ff0000"
		}
	}
	return filled
}

// hasLooks says whether the file can show both states of a button. LaTeX leaves out the one for off, and then the
// whole button would go with its mark. A name with a zero can't be handed to PDFium.
func (p *Place) hasLooks() bool {
	if slices.ContainsFunc(p.States, func(state string) bool { return strings.ContainsRune(state, 0) }) {
		return false
	}
	return slices.Contains(p.States, p.On) && (!p.framed() || slices.Contains(p.States, "Off"))
}

func (p *Place) framed() bool { return p.Look.Fill != "" || p.Look.BorderColor != "" }

// inSight leaves out options that don't fit into the list anyway, since each place would have thousands of them.
func inSight(options []Option, values []string, look *FieldLook) []Option {
	size := look.Size
	if size <= 0 {
		size = listFont
	}
	height := max(look.Rect[3]-look.Rect[1], look.Rect[2]-look.Rect[0])
	rows := int(min(height/size, float64(len(options)))) + 1
	first := slices.IndexFunc(options, func(o Option) bool { return slices.Contains(values, o.Export) })
	if first < rows {
		first = 0
	}
	first = max(min(first, len(options)-rows), 0)
	return options[first:min(first+2*rows, len(options))]
}

// unseen is the place as we draw it when the file has a value but no look for it.
func (f *FormField) unseen(page string, p *Place) (Override, bool) {
	drawn := false
	switch f.Type {
	case Checkbox, Radio:
		on := len(f.Values) > 0 && p.On == f.Values[0]
		drawn = !p.hasLooks() && (on || p.framed())
	case TextField, Dropdown, ListField:
		drawn = !p.Drawn && len(f.Values) > 0
	}
	if !drawn || f.Locked {
		return Override{}, false
	}
	filled := filledField(f, f.Values)
	place := f.place(page, p, f.Values)
	shown := filled.at(&place)
	shown.Annot.Field.Same = true
	return shown, true
}

// Unseen has the places of each page whose value the file has no look for. draws says whether one can be drawn at all.
func (f *Form) Unseen(draws func(page int, field *Field) bool) [][]Spot {
	unseen := make([][]Spot, len(f.Pages))
	for page, spots := range f.Pages {
		for _, spot := range spots {
			field := &f.Fields[spot.Field]
			if place, ok := field.unseen("", &field.Places[spot.Place]); ok && draws(page, place.Annot.Field) {
				unseen[page] = append(unseen[page], spot)
			}
		}
	}
	return unseen
}

// ShowFields draws these places in every state, unless they are filled in, and says whether there were any.
func (h *History) ShowFields(source string, form *Form, unseen [][]Spot) bool {
	return h.redraw(func(p *Page) *Page {
		if p.Source != source || p.Index >= len(unseen) {
			return nil
		}
		var shown []Override
		for _, spot := range unseen[p.Index] {
			f := &form.Fields[spot.Field]
			place, _ := f.unseen(p.ID, &f.Places[spot.Place])
			if _, filled := p.override(place.Index); !filled && !p.isDeleted(place.Index) {
				shown = append(shown, place)
			}
		}
		page := *p
		if len(shown) == 0 || !page.fill(shown) {
			return nil
		}
		return &page
	})
}

// agree gives pages that come back the values that the document has now, since a field has one value at all its places.
func (env Env) agree(op *PagesInsert) {
	type known struct {
		formValues
		pages map[int]bool // of the source, those in the document
	}
	sources := map[string]*known{}
	for i := range op.Pages {
		inserted := &op.Pages[i]
		page := &Page{ID: inserted.ID, Source: inserted.Source, Index: inserted.Index, Changed: inserted.Changed, Deleted: inserted.Deleted}
		k, asked := sources[page.Source]
		if !asked {
			// Without a form that can be read nothing was filled in.
			if form, err := env.form(page); err == nil && form != nil {
				k = &known{env.State.values(page.Source, form), map[int]bool{}}
				for _, p := range env.State.Pages {
					if p.Source == page.Source {
						k.pages[p.Index] = true
					}
				}
			}
			sources[page.Source] = k
		}
		if k == nil {
			continue
		}
		if page.Index < len(k.form.Pages) {
			page.agree(&k.formValues, func(f *FormField) bool {
				return !f.gone && slices.ContainsFunc(f.Places, func(p Place) bool { return k.pages[p.Page] })
			})
			inserted.Changed = page.Changed
			k.form.showsOn(page)
		}
		k.add(page)
		k.pages[page.Index] = true
	}
}

// agree is for a page that isn't part of a state yet. shown says whether the document has another place of the field.
func (p *Page) agree(now *formValues, shown func(*FormField) bool) {
	var places []Override
	for _, spot := range now.form.Pages[p.Index] {
		f := &now.form.Fields[spot.Field]
		place := &f.Places[spot.Place]
		own := f.Values
		at, filled := p.override(place.Index)
		stale := f.emptied > 0
		if filled {
			own = p.Changed[at].Annot.Field.Values
			stale = p.Changed[at].Annot.Field.After < f.emptied
		}
		values := now.of(spot.Field)
		if p.isDeleted(place.Index) || !stale && (slices.Equal(values, own) || !shown(f)) {
			continue
		}
		field := filledField(f, values)
		where := f.place(p.ID, place, values)
		places = append(places, field.at(&where))
	}
	p.fill(places)
}
