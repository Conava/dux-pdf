package pdfwrite

import (
	"cmp"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

const (
	maxFields       = 10_000 // of a file, and places of each
	maxFormNodes    = 100_000
	maxFieldName    = 4 << 10 // bytes, with the names of its parents
	maxFieldText    = 4 << 10 // of anything else that is short in real files
	maxFieldValue   = 64 << 10
	maxOptions      = 5000 // of a field
	maxOptionBytes  = 4 << 20
	maxComb         = 1000
	maxFormulas     = 1000
	maxInputs       = 10_000 // of all formulas
	defaultBorder   = 1.0
	defaultDash     = 3.0
	farthest        = 1e7 // from the origin
	largestFontSize = 1e4
)

// Flags of a field, by its type.
const (
	flagReadOnly = 1 << 0
	flagRequired = 1 << 1

	flagMultiline = 1 << 12
	flagPassword  = 1 << 13
	flagFile      = 1 << 20
	flagComb      = 1 << 24

	flagKeepsOne = 1 << 14
	flagRadio    = 1 << 15
	flagPushes   = 1 << 16

	flagDropdown = 1 << 17
	flagEditable = 1 << 18
	flagMulti    = 1 << 21
)

// Flags of an annotation: hidden, or not on screen.
const flagsUnseen = 1<<1 | 1<<5

const stateOff = "Off"

// ReadForm lists the fields of a file. A form with more than the limits allow is an error, and the file can still be
// used without filling it in.
func ReadForm(ctx context.Context, data source, password string) (doc.Form, error) {
	return alone(ctx, func(ctx context.Context) (doc.Form, error) {
		f, err := read(ctx, data, password, model.LISTINFO)
		if err != nil {
			return doc.Form{}, err
		}
		r, err := readForm(f)
		return r.form, err
	})
}

func readForm(f *file) (*formReader, error) {
	r := &formReader{file: f, nodes: map[int]*formNode{}, byName: map[fieldKey]int{}, chosen: map[doc.Spot]string{}, painting: map[int]bool{}}
	r.read()
	return r, r.err
}

type formReader struct {
	*file
	err    error // what ends the reading, unlike damage
	form   doc.Form
	common types.Dict // the form's own entry in the catalog, with defaults for all fields

	nodes   map[int]*formNode // by object number
	all     []*formNode
	byField [][]*formNode // once asked for
	byName  map[fieldKey]int
	sorted  []int // the fields by their names, once all are known
	options int   // bytes

	calculations []calculation
	resets       []reset
	locks        []types.Dict
	chosen       map[doc.Spot]string // the state a button has now, where the file says it
	needed       bool                // the file asks the viewer to draw the values
	painting     map[int]bool        // whether a look draws anything, by object number
}

type fieldKey struct {
	name string
	kind doc.FieldType
	node *formNode // for one without a name, which is a field of its own
}

type calculation struct {
	field    int
	function doc.Function
	names    []string
}

// reset is a button that resets, whose list of fields is read once all of them are known.
type reset struct {
	press *doc.Press
	list  types.Array
}

// formNode is a field, a group of fields or a place of a field. Entries come from the parents as well.
type formNode struct {
	dict   types.Dict
	parent *formNode
	number int  // 0 for one that is written inside of another object
	field  int  // index + 1, or -1 when it is none
	open   bool // its parents are being looked up
}

func (r *formReader) read() {
	catalog, err := r.Catalog()
	if err != nil {
		r.err = err
		return
	}
	if r.common = as[types.Dict](r, catalog["AcroForm"]); r.common == nil {
		return
	}
	needed, _ := r.at(r.common["NeedAppearances"]).(types.Boolean)
	r.needed = needed.Value()
	r.walk(r.list(r.common["Fields"]), nil, 0)
	for page := range r.pages {
		r.page(page)
	}
	r.finish()
	r.form.Kind = r.kind()
	if r.err != nil {
		r.form = doc.Form{}
	}
}

func (r *formReader) kind() doc.FormKind {
	shown := slices.ContainsFunc(r.form.Fields, func(f doc.FormField) bool {
		return f.Type != doc.SignatureField && f.Type != doc.PushButton && len(f.Places) > 0
	})
	other := false
	switch xfa := r.at(r.common["XFA"]).(type) {
	case types.Array:
		other = len(xfa) > 0
	case types.StreamDict:
		other = true
	}
	switch {
	case other && shown:
		return doc.XFAToo
	case other:
		return doc.XFAOnly
	case len(r.form.Fields) > 0:
		return doc.NormalForm
	}
	return doc.NoForm
}

func (r *formReader) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

func (r *formReader) tooMany(what string) {
	r.fail(fmt.Errorf("%w: its form has too %s", ErrTooLarge, what))
}

func (r *formReader) charge(count int) {
	if err := r.spend(count); err != nil {
		r.fail(err)
	}
}

func (r *formReader) at(o types.Object) types.Object {
	if r.err != nil {
		return nil
	}
	found, err := r.Dereference(o)
	if err != nil {
		r.fail(err)
		return nil
	}
	return found
}

// as gives the zero value for an object of another type, as if there was none.
func as[T types.Object](r *formReader, o types.Object) T {
	found, _ := r.at(o).(T)
	return found
}

// list counts what it returns each time, since objects may share a list.
func (r *formReader) list(o types.Object) types.Array {
	list := as[types.Array](r, o)
	r.charge(len(list))
	if r.err != nil {
		return nil
	}
	return list
}

func (r *formReader) number(o types.Object) (float64, bool) {
	n := math.NaN()
	switch o := r.at(o).(type) {
	case types.Integer:
		n = float64(o)
	case types.Float:
		n = float64(o)
	}
	return n, math.Abs(n) <= farthest
}

func (r *formReader) numbers(o types.Object, most int) (list []float64) {
	entries := r.list(o)
	for _, entry := range entries[:min(len(entries), most)] {
		n, ok := r.number(entry)
		if !ok {
			return nil
		}
		list = append(list, n)
	}
	return list
}

// text also reads names. Anything else is empty, and fits is false for more than most bytes.
func (r *formReader) text(o types.Object, most int) (s string, fits bool) {
	o = r.at(o)
	size := 0
	switch o := o.(type) {
	case types.StringLiteral:
		size = len(o)
	case types.HexLiteral:
		size = len(o) / 2
	case types.Name:
		size = len(o)
	default:
		return "", true
	}
	r.charge(size / elementSize)
	// Each byte may be written as an escape of 4, and UTF-16 takes 2 for a letter.
	if r.err != nil || size > 8*most {
		return "", false
	}
	s = strings.ToValidUTF8(decoded(o), "\ufffd")
	return s, len(s) <= most
}

func decoded(o types.Object) string {
	// A name has no encoding of its own. This one gives every byte a character, and the letter in front keeps it from
	// being taken for UTF-16.
	if name, ok := o.(types.Name); ok {
		return decoded(types.NewHexLiteral([]byte("x" + name)))[1:]
	}
	if s, err := types.StringOrHexLiteral(o); err == nil {
		return *s
	}
	// pdfcpu refuses a text with a single wrong character.
	raw, _ := unescaped(o)
	if strings.HasPrefix(raw, "\xfe\xff") {
		units := make([]uint16, 0, len(raw)/2)
		for at := 2; at+1 < len(raw); at += 2 {
			units = append(units, binary.BigEndian.Uint16([]byte(raw[at:at+2])))
		}
		return string(utf16.Decode(units))
	}
	return strings.ToValidUTF8(raw, "\ufffd")
}

func (r *formReader) add(d types.Dict, parent *formNode) *formNode {
	n := &formNode{dict: d, parent: parent}
	if r.all = append(r.all, n); len(r.all) > maxFormNodes {
		r.tooMany("many fields")
	}
	return n
}

func (r *formReader) keep(n *formNode, ref types.IndirectRef) {
	n.number = ref.ObjectNumber.Value()
	r.nodes[n.number] = n
}

// walk goes down the tree of fields. It says whether one of the list has a name, which makes its parent a group.
func (r *formReader) walk(list types.Array, parent *formNode, depth int) (named bool) {
	if depth > maxDepth {
		r.tooMany("deep a tree of fields")
	}
	for _, entry := range list {
		ref, numbered := entry.(types.IndirectRef)
		if numbered && r.nodes[ref.ObjectNumber.Value()] != nil {
			continue // a loop, or in two lists
		}
		d := as[types.Dict](r, entry)
		if r.err != nil {
			return false
		}
		if d == nil {
			continue
		}
		var n *formNode
		if parent == nil && d["Parent"] != nil {
			// Some programs list the parts of a field in place of the field.
			n = r.above(entry, 0)
		} else if n = r.add(d, parent); numbered {
			r.keep(n, ref)
		}
		if r.err != nil {
			return false
		}
		own := r.partName(n) != ""
		below := r.walk(r.list(d["Kids"]), n, depth+1)
		if own && !below {
			r.field(n)
		}
		named = named || own || below
	}
	return named
}

// above finds the node of a place, also when no list of fields leads to it.
func (r *formReader) above(o types.Object, depth int) *formNode {
	ref, numbered := o.(types.IndirectRef)
	if n := r.nodes[ref.ObjectNumber.Value()]; numbered && n != nil {
		if n.open {
			return nil // a loop
		}
		return n
	}
	d := as[types.Dict](r, o)
	if d == nil {
		return nil
	}
	if depth > maxDepth {
		r.tooMany("deep a tree of fields")
		return nil
	}
	n := r.add(d, nil)
	if numbered {
		r.keep(n, ref)
	}
	n.open = true
	n.parent = r.above(d["Parent"], depth+1)
	n.open = false
	return n
}

func (r *formReader) inherited(n *formNode, key string) types.Object {
	for ; n != nil; n = n.parent {
		if found := r.at(n.dict[key]); found != nil {
			return found
		}
	}
	return nil
}

func (r *formReader) partName(n *formNode) string {
	name, fits := r.text(n.dict["T"], maxFieldName)
	if !fits {
		r.tooMany("long a name")
	}
	return name
}

func (r *formReader) name(n *formNode) string {
	var parts []string
	size := 0
	for ; n != nil; n = n.parent {
		if part := r.partName(n); part != "" {
			parts = append(parts, part)
			size += len(part) + 1
		}
		if size > maxFieldName {
			r.tooMany("long a name")
			return ""
		}
	}
	slices.Reverse(parts)
	return strings.Join(parts, ".")
}

func (r *formReader) flags(n *formNode) int {
	flags, _ := r.inherited(n, "Ff").(types.Integer)
	return flags.Value()
}

func (r *formReader) fieldType(n *formNode) doc.FieldType {
	flags := r.flags(n)
	kind, _ := r.inherited(n, "FT").(types.Name)
	switch kind {
	case "Tx":
		// Only a barcode has PMD.
		if flags&(flagPassword|flagFile) != 0 || r.inherited(n, "PMD") != nil {
			return doc.OtherField
		}
		return doc.TextField
	case "Btn":
		switch {
		case flags&flagPushes != 0:
			return doc.PushButton
		case flags&flagRadio != 0:
			return doc.Radio
		}
		return doc.Checkbox
	case "Ch":
		if flags&flagDropdown != 0 {
			return doc.Dropdown
		}
		return doc.ListField
	case "Sig":
		return doc.SignatureField
	case "":
		return ""
	}
	return doc.OtherField
}

// field returns the index of the field that a node stands for, or -1. Nodes with the same name and type are one field.
func (r *formReader) field(n *formNode) int {
	if n.field != 0 {
		return max(n.field-1, -1)
	}
	n.field = -1
	key := fieldKey{kind: r.fieldType(n)}
	if key.kind == "" || r.err != nil {
		return -1
	}
	if key.name = r.name(n); key.name == "" {
		key.node = n
	}
	index, known := r.byName[key]
	if !known {
		index = len(r.form.Fields)
		if index == maxFields {
			r.tooMany("many fields")
			return -1
		}
		r.byName[key] = index
		r.form.Fields = append(r.form.Fields, doc.FormField{Name: key.name, Type: key.kind})
	}
	n.field = index + 1
	r.describe(index, n, known)
	return index
}

// describe reads what is the same at all places. known is true for another part of a field that was read before.
func (r *formReader) describe(index int, n *formNode, known bool) {
	f := &r.form.Fields[index]
	flags := r.flags(n)
	f.ReadOnly = f.ReadOnly || flags&flagReadOnly != 0
	f.Required = f.Required || flags&flagRequired != 0
	if f.Label == "" {
		f.Label, _ = r.text(n.dict["TU"], maxFieldText)
	}
	switch f.Type {
	case doc.TextField:
		if length, ok := r.number(r.inherited(n, "MaxLen")); ok && length >= 1 && f.MaxLen == 0 {
			f.MaxLen = int(length)
		}
	case doc.Radio:
		f.KeepsOne = f.KeepsOne || flags&flagKeepsOne != 0
	case doc.Dropdown:
		f.Editable = f.Editable || flags&flagEditable != 0
	case doc.ListField:
		f.Multi = f.Multi || flags&flagMulti != 0
	case doc.SignatureField:
		r.signature(n)
	}
	if !known {
		r.readOptions(f, n)
	}
	if len(f.Values) == 0 {
		if values, ok := r.readValue(f, n, "V"); ok {
			f.Values = values
		} else {
			f.Locked, f.Values = true, nil
		}
	}
	if len(f.Default) == 0 && !f.Unsettable {
		if values, ok := r.readValue(f, n, "DV"); ok {
			f.Default = values
		} else {
			f.Unsettable = true
		}
	}
	for at := n; at != nil; at = at.parent {
		r.actions(index, at.dict)
	}
}

func (r *formReader) readOptions(f *doc.FormField, n *formNode) {
	if f.Type != doc.Dropdown && f.Type != doc.ListField {
		return
	}
	list := r.list(r.inherited(n, "Opt"))
	if len(list) > maxOptions {
		f.Locked = true
		return
	}
	for _, entry := range list {
		export, label := entry, entry
		if pair, ok := r.at(entry).(types.Array); ok {
			if len(pair) == 0 {
				continue
			}
			export, label = pair[0], pair[min(len(pair)-1, 1)]
		}
		o := doc.Option{}
		var short, fits bool
		o.Export, short = r.text(export, maxFieldText)
		o.Label, fits = r.text(label, maxFieldText)
		r.options += len(o.Export) + len(o.Label)
		if !short || !fits || r.options > maxOptionBytes {
			f.Locked, f.Options = true, nil
			return
		}
		f.Options = append(f.Options, o)
	}
}

// readValue reads the values under key. ok is false for more than can be handled.
func (r *formReader) readValue(f *doc.FormField, n *formNode, key string) (values []string, ok bool) {
	most := maxFieldValue
	switch f.Type {
	case doc.TextField, doc.Dropdown, doc.ListField:
	case doc.Checkbox, doc.Radio:
		most = maxFieldText
	default:
		return nil, true
	}
	given := r.inherited(n, key)
	list, several := given.(types.Array)
	if several {
		r.charge(len(list))
		if f.Type == doc.TextField || len(list) > maxOptions {
			list = nil
		}
		if !f.Multi {
			list = list[:min(len(list), 1)]
		}
	} else {
		list = types.Array{given}
	}
	left := most
	var export func(value string) string
	for _, entry := range list {
		value, fits := r.text(entry, left)
		if stream, ok := r.at(entry).(types.StreamDict); ok {
			value, fits = r.streamText(stream, left)
		}
		if !fits {
			return nil, false
		}
		left -= len(value)
		if value == "" {
			continue
		}
		if f.Type == doc.TextField {
			value = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(value)
		}
		if export == nil {
			export = exports(f.Options)
		}
		values = append(values, export(value))
	}
	return values, true
}

// exports finds the export value for a label, which some programs write as the value.
func exports(options []doc.Option) func(value string) string {
	known, labeled := make(map[string]bool, len(options)), make(map[string]string, len(options))
	for _, o := range options {
		known[o.Export] = true
		if _, again := labeled[o.Label]; !again {
			labeled[o.Label] = o.Export
		}
	}
	return func(value string) string {
		if export, ok := labeled[value]; ok && !known[value] {
			return export
		}
		return value
	}
}

func (r *formReader) streamText(stream types.StreamDict, most int) (s string, fits bool) {
	limit := int64(8 * most)
	r.charge(len(stream.Raw) / elementSize)
	if r.err != nil || int64(len(stream.Raw)) > limit || stream.DecodeWithLimit(limit) != nil {
		return "", false
	}
	return r.text(types.NewHexLiteral(stream.Content), most)
}

// action returns the script an event starts. known is false for one that can't be read. Without an event both are empty.
// signature notes which fields must stay as they are because somebody has signed.
func (r *formReader) page(page int) {
	d := as[types.Dict](r, r.pages[page])
	for index, entry := range r.list(d["Annots"]) {
		widget := as[types.Dict](r, entry)
		if as[types.Name](r, widget["Subtype"]) != "Widget" {
			continue
		}
		n := r.above(entry, 0)
		if n == nil || r.err != nil {
			continue
		}
		// The places of a field have no name.
		owner := n
		for r.partName(owner) == "" && owner.parent != nil {
			owner = owner.parent
		}
		if field := r.field(owner); field >= 0 {
			r.place(field, n, owner, page, index)
		}
	}
	if r.err == nil {
		r.inTabOrder(page, d)
	}
}

func (r *formReader) place(field int, n, owner *formNode, page, index int) {
	f := &r.form.Fields[field]
	if len(f.Places) == maxFields {
		r.tooMany("many places of a field")
		return
	}
	if n != owner {
		if f.Label == "" {
			f.Label, _ = r.text(n.dict["TU"], maxFieldText)
		}
		r.actions(field, n.dict)
	}
	flags, _ := r.at(n.dict["F"]).(types.Integer)
	p := doc.Place{Page: page, Index: index, Hidden: flags.Value()&flagsUnseen != 0, Look: r.look(n, f.Type)}
	if rect := p.Look.Rect; rect[0] == rect[2] || rect[1] == rect[3] {
		p.Hidden = true
	}
	if f.Type == doc.PushButton && !f.ReadOnly {
		p.Press = r.press(n.dict)
	}
	if f.Type == doc.Checkbox || f.Type == doc.Radio {
		r.button(&p, n, field)
	} else {
		ref := as[types.Dict](r, n.dict["AP"])["N"]
		look, ok := r.at(ref).(types.StreamDict)
		p.Drawn = ok && (!r.needed || r.shows(ref, look))
		// A list shows its options also when none is chosen.
		p.Stale = r.needed && !p.Drawn && f.Type == doc.ListField && len(f.Options) > 0
	}
	f.Places = append(f.Places, p)
	for len(r.form.Pages) <= page {
		r.form.Pages = append(r.form.Pages, nil)
	}
	r.form.Pages[page] = append(r.form.Pages[page], doc.Spot{Field: field, Place: len(f.Places) - 1})
}

// hexColor takes gray, RGB or CMYK. Anything else means no color.
// textLook reads a line like "0 0 1 rg /Helv 12 Tf". The last of each kind counts, and size is 0 for text that fits.
// inTabOrder sorts the places of a page where it asks for rows or columns.
// finish does what needs all fields.
func (r *formReader) finish() {
	if r.err != nil {
		return
	}
	fields := r.form.Fields
	for i := range fields {
		f := &fields[i]
		if f.Label == "" {
			f.Label = f.Name
		}
		if f.Type == doc.Checkbox || f.Type == doc.Radio {
			written := slices.Clone(f.Values)
			f.Values = r.state(i)
			if r.needed {
				r.compare(i, written)
			}
		}
		r.sorted = append(r.sorted, i)
	}
	slices.SortStableFunc(r.sorted, func(a, b int) int { return strings.Compare(fields[a].Name, fields[b].Name) })
	r.lock()
	r.formulas()
	r.listResets()
}

// state is what the buttons show. The value of the field only counts where they don't say it.
func (r *formReader) state(field int) []string {
	f := &r.form.Fields[field]
	if r.needed && len(f.Values) > 0 {
		// The viewer draws the buttons, so the value counts and not the state that the file shows.
		if f.Values[0] == stateOff {
			return nil
		}
		// A state that goes by another name than the value only counts where the file doesn't show the box as off.
		if on := stateOf(f, f.Values[0]); on != "" && (on == f.Values[0] || !r.saysOff(field)) {
			return []string{on}
		}
	}
	said := false
	for i, p := range f.Places {
		now, ok := r.chosen[doc.Spot{Field: field, Place: i}]
		if said = said || ok; ok && now == p.On {
			return []string{p.On}
		}
	}
	known := func(p doc.Place) bool { return len(f.Values) > 0 && p.On == f.Values[0] }
	if said || len(f.Places) > 0 && !slices.ContainsFunc(f.Places, known) {
		return nil
	}
	if len(f.Values) > 0 && f.Values[0] == stateOff {
		return nil
	}
	return f.Values
}

func (r *formReader) saysOff(field int) bool {
	for i := range r.form.Fields[field].Places {
		if r.chosen[doc.Spot{Field: field, Place: i}] == stateOff {
			return true
		}
	}
	return false
}

// stateOf is the state of a button that stands for value, empty for none. Some programs call the only state of a box
// something else than its value.
func stateOf(f *doc.FormField, value string) string {
	only := ""
	for _, p := range f.Places {
		if p.On == value {
			return value
		}
		if only == "" {
			only = p.On
		} else if only != p.On {
			only = "-"
		}
	}
	if f.Type != doc.Checkbox || only == "-" || value == stateOff {
		return ""
	}
	return only
}

// compare marks the places of a button that the file shows in another state than the one it holds. A default that is
// written like the value was stands for the same state.
func (r *formReader) compare(field int, written []string) {
	f := &r.form.Fields[field]
	if len(f.Default) > 0 && slices.Equal(f.Default, written) && len(f.Values) == 1 && !slices.Equal(f.Values, written) {
		f.Default = slices.Clone(f.Values)
	}
	for i := range f.Places {
		p := &f.Places[i]
		want := stateOff
		if len(f.Values) > 0 && p.On == f.Values[0] {
			want = p.On
		}
		p.Stale = cmp.Or(r.chosen[doc.Spot{Field: field, Place: i}], stateOff) != want
	}
}

// named returns the fields with this name, or else those below it.
