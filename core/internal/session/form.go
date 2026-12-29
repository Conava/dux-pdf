package session

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/appearance"
	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdfwrite"
)

const (
	maxFieldText = 10_000  // characters of a value that goes to the UI
	maxFieldsOut = 4 << 20 // bytes of all values and labels of a page

	// What values that the file has no look for may take to draw, in bytes, on a page and in the whole form. Laying a
	// letter out counts too, since spaces leave nothing to draw.
	maxUnseen     = 16 << 20
	maxUnseenForm = 8 * maxUnseen
	letterCost    = 16
)

// formReading is the form of a source, which is there when done is closed.
type formReading struct {
	done chan struct{}
	told chan struct{} // also the values without a look are drawn
	form *doc.Form     // nil for none
	err  error
}

// formFacts is what the UI is told about the form of the document.
type formFacts struct {
	kind       doc.FormKind
	calculates bool // in a way that isn't known here
}

func (f formFacts) shown() doc.FormKind {
	if f.kind == doc.XFAToo {
		return doc.NormalForm
	}
	return f.kind
}

// FindForm reads the form of the document in the background. A "doc" event follows if there is one.
func (s *Session) FindForm() {
	for _, id := range s.sourceIDs() {
		s.findForm(id)
	}
}

func (s *Session) findForm(id string) {
	s.mu.Lock()
	src := s.sources[id]
	s.mu.Unlock()
	if src != nil {
		s.formReading(id, src)
	}
}

func (s *Session) formReading(id string, src *source) *formReading {
	s.mu.Lock()
	none := id == s.base && !s.info.HasForm
	s.mu.Unlock()
	src.mu.Lock()
	defer src.mu.Unlock()
	if src.form != nil {
		return src.form
	}
	src.form = &formReading{done: make(chan struct{}), told: make(chan struct{})}
	if none {
		close(src.form.done)
		close(src.form.told)
		return src.form
	}
	// Closing doesn't wait for it, since it changes nothing.
	go s.readForm(s.store.Engine, id, src.file, src.form)
	return src.form
}

// formOf is nil for a source without a form.
func (s *Session) formOf(ctx context.Context, id string) (*doc.Form, error) {
	s.mu.Lock()
	src := s.sources[id]
	s.mu.Unlock()
	if src == nil {
		return nil, noDocument(s.ID)
	}
	reading := s.formReading(id, src)
	select {
	case <-reading.done:
		return reading.form, reading.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.ctx.Done():
		return nil, noDocument(s.ID)
	}
}

// knownForm is nil while the form is still being read.
func (s *Session) knownForm(id string) *doc.Form {
	s.mu.Lock()
	src := s.sources[id]
	s.mu.Unlock()
	if src == nil {
		return nil
	}
	src.mu.Lock()
	reading := src.form
	src.mu.Unlock()
	if reading == nil {
		return nil
	}
	select {
	case <-reading.done:
		return reading.form
	default:
		return nil
	}
}

func (s *Session) readForm(e engine.Engine, id string, file *engine.Source, into *formReading) {
	defer close(into.told)
	form, err := s.parsedForm(e, file)
	if err != nil && s.ctx.Err() == nil {
		// The error can quote the file.
		log.Warnf("%s: the form of source %s can't be read: %s", s.ID, id, codeOf(err))
		err = newError(CodeInvalid, "the form of this file can't be read")
	}
	into.form, into.err = form, err
	if form == nil {
		close(into.done)
		return
	}
	told := form.Kind != doc.NormalForm || form.HasValues() || form.HasPresses()
	s.mu.Lock()
	if told && (id == s.base || form.Kind != doc.XFAOnly) {
		// What inserted pages bring is filled in like a normal form, whatever else their file has.
		if id == s.base {
			s.form.kind = form.Kind
		} else if s.form.kind == doc.NoForm {
			s.form.kind = doc.NormalForm
		}
		s.form.calculates = s.form.calculates || form.Kind != doc.XFAOnly && form.HasUnknownFormula()
	}
	s.mu.Unlock()
	close(into.done)
	if told {
		s.showForm(id, form)
	}
}

func (s *Session) parsedForm(e engine.Engine, file *engine.Source) (*doc.Form, error) {
	found := make(chan bool, 1)
	err := e.With(s.ctx, file, engine.Interactive, func(d engine.Doc) error {
		info, err := d.Info()
		found <- info.HasForm
		return err
	})
	if err != nil || !<-found {
		return nil, err
	}
	form, err := pdfwrite.ReadForm(s.ctx, io.NewSectionReader(file.ReaderAt(), 0, file.Size()), file.Password())
	if err != nil || form.Kind == doc.NoForm {
		return nil, err
	}
	return &form, nil
}

// showForm draws the values that the file has no look for, and tells the UI about the form.
func (s *Session) showForm(id string, form *doc.Form) {
	unseen := unseenPlaces(s.ctx, form, func(a doc.Annot) (int, error) {
		drawn, err := appearance.Build(a)
		return len(drawn.Content), err
	})
	if s.ctx.Err() != nil {
		return
	}
	// A save remembers which state it wrote.
	s.saving.Lock()
	defer s.saving.Unlock()
	s.changing.Lock()
	defer s.changing.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	event := s.event(doc.Change{Pages: s.history.ShowFields(id, unseen)})
	s.mu.Unlock()
	s.store.Publish("doc", event)
}

// unseenPlaces has those of each page that can be drawn, as far as the limits allow. It ends early with ctx.
func unseenPlaces(ctx context.Context, form *doc.Form, draw func(doc.Annot) (size int, err error)) [][]doc.Override {
	unseen := make([][]doc.Override, len(form.Pages))
	taken, all := make([]int, len(form.Pages)), 0
	for page, place := range form.Unseen() {
		if ctx.Err() != nil || all > maxUnseenForm {
			break
		}
		letters := letterCost * place.Annot.Field.Letters()
		if taken[page]+letters > maxUnseen {
			continue
		}
		size, err := draw(place.Annot)
		taken[page] += letters + size
		all += letters + size
		if err == nil && taken[page] <= maxUnseen {
			unseen[page] = append(unseen[page], place)
		}
	}
	return unseen
}

func buttonStates(page *doc.Page) []engine.ButtonState {
	var states []engine.ButtonState
	for _, state := range page.States() {
		states = append(states, engine.ButtonState(state))
	}
	return states
}

// Field is a place of a field on a page as shown.
type Field struct {
	ID    string        `json:"id"`
	Name  string        `json:"name"` // the same for all places of the field, like the buttons of a group
	Label string        `json:"label"`
	Type  doc.FieldType `json:"type"`
	Rect  [4]float64    `json:"rect"`  // x, y, width, height
	Turns int           `json:"turns"` // quarter turns clockwise of the text on the page as shown
	// Values are the export values of a choice, and the chosen state of a button. There are none for an empty field.
	Values []string `json:"values"`
	// On is the state that chooses this button.
	On string `json:"on"`
	// ReadOnly is for what the user can't change. Cut says that the value is too long to be shown.
	ReadOnly   bool      `json:"readOnly"`
	Cut        bool      `json:"cut"`
	Required   bool      `json:"required"`
	Calculated bool      `json:"calculated"`
	Multiline  bool      `json:"multiline"`
	Comb       int       `json:"comb"`
	MaxLength  int       `json:"maxLength"`
	Align      doc.Align `json:"align"` // 0 left, 1 in the middle, 2 right
	Size       float64   `json:"size"`  // of the text in points, 0 for one that fits
	Color      string    `json:"color"`
	Fill       string    `json:"fill"`
	Border     float64   `json:"border"` // how far the border reaches into the field, 0 for none
	Editable   bool      `json:"editable"`
	Multi      bool      `json:"multi"`
	KeepsOne   bool      `json:"keepsOne"`
	Options    int       `json:"options"`
	// Press is what a click on a push button does: "saveAs", "print", "reset" or nothing.
	Press doc.PressKind `json:"press"`
}

// fields are those of the page in the order of the Tab key. There are none while the form is still being read.
func (s *Session) fields(state *doc.State, page *doc.Page, geometry doc.Geometry) []Field {
	fields := []Field{}
	form := state.Form(page.Source, s.knownForm(page.Source))
	if form == nil || form.Kind == doc.XFAOnly || page.Index >= len(form.Pages) {
		return fields
	}
	s.mu.Lock()
	open := s.info.Fillable()
	s.mu.Unlock()
	left := maxFieldsOut
	values := state.FieldValues(page.Source, form)
	shown := map[int]fieldText{}
	for _, spot := range form.Pages[page.Index] {
		f := &form.Fields[spot.Field]
		place := &f.Places[spot.Place]
		if place.Hidden || !page.Shows(place.Index) {
			continue
		}
		out := Field{
			ID: page.AnnotID(place.Index), Name: cleanLine(f.Name), Label: cleanLine(f.Label), Type: f.Type,
			Rect: geometry.RectToPage(place.Look.Rect), Turns: ((geometry.Rotation-place.Look.Turns)%4 + 4) % 4,
			On: place.On, ReadOnly: !open || !f.Fillable(), Required: f.Required,
			Calculated: f.Calculated, Multiline: place.Look.Multiline, Comb: place.Look.Comb, MaxLength: f.MaxLen,
			Align: place.Look.Align, Size: place.Look.Size, Color: place.Look.Color, Fill: place.Look.Fill,
			Border:   appearance.Edge(&place.Look),
			Editable: f.Editable, Multi: f.Multi, KeepsOne: f.KeepsOne, Options: len(f.Options), Values: []string{},
		}
		if place.Press != nil && (open || place.Press.Kind != doc.PressReset) {
			out.Press = place.Press.Kind
		}
		text, known := shown[spot.Field]
		if !known {
			text = fieldTextOf(f, values(spot.Field))
			shown[spot.Field] = text
		}
		left -= len(out.Name) + len(out.Label)
		switch {
		case len(text.values) == 0 && !text.long:
		case text.long || text.size > left:
			out.Cut, out.ReadOnly = true, true
		default:
			out.Values = text.values
			left -= text.size
		}
		fields = append(fields, out)
	}
	return fields
}

// fieldText is what the window gets of the values of a field, the same for all its places.
type fieldText struct {
	values []string
	size   int
	long   bool // too long to be shown
}

func fieldTextOf(f *doc.FormField, values []string) (text fieldText) {
	for _, value := range values {
		if f.Type == doc.TextField {
			value = doc.CleanText(f.Typed(value))
		}
		if text.size += len(value); utf8.RuneCountInString(value) > maxFieldText {
			text.long = true
			return text
		}
		text.values = append(text.values, value)
	}
	return text
}

// FieldOptions are those of a choice, by the id of one of its places.
func (s *Session) FieldOptions(ctx context.Context, id string) ([]doc.Option, error) {
	s.mu.Lock()
	state := s.history.State()
	s.mu.Unlock()
	field, err := s.env(ctx, state).Field(id)
	if err != nil {
		return nil, err
	}
	options := slices.Clone(field.Options)
	for i := range options {
		options[i].Label = strings.TrimSpace(cleanLine(options[i].Label))
	}
	return options, nil
}

// withoutLooks leaves out what was only drawn for the screen. A signature may forbid to add it.
func withoutLooks(page *doc.Page) *doc.Page {
	drawn := func(o doc.Override) bool { return o.Annot.Field != nil && o.Annot.Field.Same }
	if !slices.ContainsFunc(page.Changed, drawn) {
		return page
	}
	own := *page
	own.Changed = slices.DeleteFunc(slices.Clone(page.Changed), drawn)
	return &own
}

func isFilled(state *doc.State) bool {
	return slices.ContainsFunc(state.Pages, func(page *doc.Page) bool {
		return slices.ContainsFunc(page.Changed, func(o doc.Override) bool { return o.Annot.Field != nil && !o.Annot.Field.Same })
	})
}

// verifyForm reads the values of the finished file and compares the filled ones.
func (s *Session) verifyForm(ctx context.Context, state *doc.State, data []byte, password string) error {
	if !isFilled(state) {
		return nil
	}
	written, err := pdfwrite.ReadForm(ctx, io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data))), password)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return newError(CodeUnbuilt, "the form of the new file can't be read")
	}
	for i, page := range state.Pages {
		filled := map[int]*doc.Field{}
		for _, o := range page.Changed {
			if o.Annot.Field != nil && !o.Annot.Field.Same {
				filled[o.Index] = o.Annot.Field
			}
		}
		if len(filled) == 0 {
			continue
		}
		original, err := s.wholeForm(ctx, page.Source)
		if err != nil {
			return err
		}
		// Other annotations may have moved, but the fields keep their order.
		before := slices.DeleteFunc(placesOf(original, page.Index), func(spot doc.Spot) bool {
			return !page.Shows(original.Fields[spot.Field].Places[spot.Place].Index)
		})
		after := placesOf(&written, i)
		if len(before) != len(after) {
			return newError(CodeUnbuilt, "page %d of the new file lacks fields", i+1)
		}
		for at, spot := range before {
			index := original.Fields[spot.Field].Places[spot.Place].Index
			if f := filled[index]; f != nil && !slices.Equal(f.Values, written.Fields[after[at].Field].Values) {
				return newError(CodeUnbuilt, "page %d of the new file has another value in a field", i+1)
			}
		}
	}
	return nil
}

func placesOf(form *doc.Form, page int) []doc.Spot {
	if page >= len(form.Pages) {
		return nil
	}
	index := func(spot doc.Spot) int { return form.Fields[spot.Field].Places[spot.Place].Index }
	// The others can be there without their field when their page was copied.
	spots := slices.DeleteFunc(slices.Clone(form.Pages[page]), func(spot doc.Spot) bool { return !form.Fields[spot.Field].Type.HoldsValue() })
	slices.SortFunc(spots, func(a, b doc.Spot) int { return index(a) - index(b) })
	return spots
}
