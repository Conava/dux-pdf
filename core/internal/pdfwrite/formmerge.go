package pdfwrite

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/forms"
)

// Entries that belong to a field and not to one of its places. The first ones hold only text, names and numbers.
var (
	fieldEntries = []string{"FT", "Ff", "V", "DV", "MaxLen", "Opt", "TI", "I", "DS"}
	fieldNames   = []string{"T", "TU", "TM", "RV", "Lock", "SV"}
	fieldEvents  = []string{"K", "F", "V", "C"}
)

// mostParents leaves room for the levels that a page and its form add before maxDepth.
const mostParents = maxDepth / 2

// merger makes the fields on copied pages part of the document's form. PDFium copies only what is seen of them.
type merger struct {
	*writer
	own    *formReader // the form as it was
	form   types.Dict
	taken  map[string]bool // names without a parent
	fields map[int]*mergedField
	fonts  types.Dict
	copies map[int]bool // the annotations on copied pages, by number
	lists  map[fieldList]map[int][]int
	changed,
	broken bool // the form can't be read, and is left alone
}

// fieldList is a list of a field or, without a node, of the form. In merger.lists is where each number stands in it.
type fieldList struct {
	node *formNode
	key  string
}

type mergedField struct {
	dict types.Dict
	ref  types.IndirectRef
}

func (f *mergedField) add(kid types.IndirectRef) {
	kids, _ := f.dict["Kids"].(types.Array)
	f.dict["Kids"] = append(kids, kid)
}

func (m *merger) open(changes Changes) error {
	if m.own != nil || m.broken {
		return nil
	}
	m.copies = map[int]bool{}
	for at, page := range changes.Pages {
		if page.Origin == nil {
			continue
		}
		_, list, err := m.annots(at)
		if err != nil {
			return err
		}
		for _, o := range list {
			if ref, ok := o.(types.IndirectRef); ok {
				m.copies[ref.ObjectNumber.Value()] = true
			}
		}
	}
	own, err := m.writer.form()
	if err != nil {
		if m.stopped(err) && m.ctx.Err() != nil {
			return err
		}
		log.Warnf("the fields of inserted pages are left out: the form can't be read")
		m.broken = true
		return nil
	}
	m.own, m.taken, m.fields, m.lists = own, map[string]bool{}, map[int]*mergedField{}, map[fieldList]map[int][]int{}
	for _, n := range own.all {
		if n.field > 0 && !m.copies[n.number] {
			m.taken[topOf(own.form.Fields[n.field-1].Name)] = true
		}
	}
	catalog, err := m.Catalog()
	if err != nil {
		return err
	}
	if m.form, err = m.DereferenceDict(catalog["AcroForm"]); err != nil {
		return err
	}
	if m.form == nil {
		m.form = types.Dict{"Fields": types.Array{}}
		catalog["AcroForm"] = m.form
	}
	return nil
}

func topOf(name string) string {
	top, _, _ := strings.Cut(name, ".")
	return top
}

// group is what one inserted file brings.
type group struct {
	from   *formReader
	fields map[int]*mergedField // by their index in from
	names  map[int]string
	nodes  map[string]*mergedField // fields and their parents, by name
	ends   map[string]bool         // the names of nodes that are a field
	number int                     // behind names that are taken
	next   map[string]int          // the same for names that two fields have
	fonts  map[string]string
	copied map[int]types.Object // by the number in from
}

// merge has to come after references, which cuts the places off from the fields of the other file. own says that the
// pages are those of the document once more.
func (m *merger) merge(from *file, pages []int, changes Changes, own bool) error {
	theirs, err := from.form()
	if err != nil {
		if m.ctx.Err() != nil {
			return err
		}
		return nil // and so nothing on these pages could be filled in
	}
	if theirs.form.Kind == doc.NoForm || theirs.form.Kind == doc.XFAOnly {
		return nil
	}
	if err := m.open(changes); err != nil || m.broken {
		return err
	}
	g := &group{
		from: theirs, fields: map[int]*mergedField{}, names: map[int]string{}, nodes: map[string]*mergedField{},
		ends: map[string]bool{}, next: map[string]int{}, fonts: map[string]string{}, copied: map[int]types.Object{},
	}
	theirs.allow() // reading may have needed nearly all
	if !own {
		if len(m.own.form.Fields)+len(theirs.form.Fields) > maxFields {
			log.Warnf("the fields of inserted pages are left out: there are too many")
			return nil
		}
		g.choose(m.taken, changes, pages)
	}
	for _, at := range pages {
		if err := m.page(g, at, changes.Pages[at].Index, own); err != nil {
			return err
		}
	}
	if !own {
		if err := m.formulas(g); err != nil {
			return err
		}
	}
	for name := range g.nodes {
		m.taken[topOf(name)] = true
	}
	return m.ctx.Err()
}

func mergeable(f *doc.FormField) bool {
	return f.Name != "" && f.Type != doc.SignatureField && f.Type != doc.OtherField
}

// choose finds the number for names that are taken.
func (g *group) choose(taken map[string]bool, changes Changes, pages []int) {
	tops := map[string]bool{}
	for _, at := range pages {
		if index := changes.Pages[at].Index; index < len(g.from.form.Pages) {
			for _, spot := range g.from.form.Pages[index] {
				if f := &g.from.form.Fields[spot.Field]; mergeable(f) {
					tops[topOf(f.Name)] = true
				}
			}
		}
	}
	used := map[int]bool{}
	for _, names := range []map[string]bool{taken, tops} {
		for name := range names {
			if top, number := cutNumber(name); taken[top] && tops[top] {
				used[number] = true
			}
		}
	}
	for g.number = 2; used[g.number]; g.number++ {
	}
	for i := range g.from.form.Fields {
		name := g.from.form.Fields[i].Name
		if top := topOf(name); taken[top] {
			name = numbered(top, g.number) + strings.TrimPrefix(name, top)
		}
		g.names[i] = name
	}
}

func numbered(name string, number int) string { return fmt.Sprintf("%s (%d)", name, number) }

// cutNumber undoes numbered. Other names are empty.
func cutNumber(name string) (top string, number int) {
	at := strings.LastIndex(name, " (")
	if at < 0 {
		return "", 0
	}
	number, err := strconv.Atoi(strings.TrimSuffix(name[at+2:], ")"))
	if err != nil || numbered(name[:at], number) != name {
		return "", 0
	}
	return name[:at], number
}

func (m *merger) page(g *group, at, index int, own bool) error {
	if index >= len(g.from.form.Pages) {
		return nil
	}
	page, list, err := m.annots(at)
	if err != nil {
		return err
	}
	if _, originals, err := g.from.annots(index); err != nil || len(originals) != len(list) {
		return m.ctx.Err() // nobody knows which is which
	}
	relist := false
	for _, spot := range g.from.form.Pages[index] {
		f := &g.from.form.Fields[spot.Field]
		if !mergeable(f) {
			continue
		}
		place := f.Places[spot.Place]
		widget, err := m.annotation(list[place.Index])
		if err != nil {
			return err
		}
		if widget == nil {
			continue
		}
		var field *mergedField
		if own {
			field, err = m.owned(f)
		} else {
			field, err = m.brought(g, spot.Field)
		}
		if err != nil {
			return err
		}
		if field == nil {
			continue
		}
		ref, isRef := list[place.Index].(types.IndirectRef)
		if !isRef {
			if ref, err = m.add(widget); err != nil {
				return err
			}
			list[place.Index], relist = ref, true
		}
		for _, key := range slices.Concat(fieldEntries, fieldNames) {
			delete(widget, key)
		}
		if own {
			err = m.split(widget, nil)
		} else {
			delete(widget, "AA")
			err = m.dress(g, widget, index, place.Index)
		}
		if err != nil {
			return err
		}
		widget["Parent"], widget["P"] = field.ref, m.pages[at]
		field.add(ref)
		m.rewrite(ref)
		m.changed = true
	}
	if !relist {
		return nil
	}
	return m.relist(at, page, list)
}

// owned finds a field of the document, and takes it apart from its place if both are one object.
func (m *merger) owned(f *doc.FormField) (*mergedField, error) {
	index, known := m.own.byName[fieldKey{name: f.Name, kind: f.Type}]
	if !known {
		return nil, nil
	}
	if field := m.fields[index]; field != nil {
		return field, nil
	}
	nodes := m.own.nodesOf(index)
	at := slices.IndexFunc(nodes, func(n *formNode) bool { return n.number > 0 && !m.copies[n.number] })
	if at < 0 {
		return nil, nil
	}
	n := nodes[at]
	field := &mergedField{n.dict, *types.NewIndirectRef(n.number, 0)}
	if entry, ok := m.FindTableEntryLight(n.number); ok && entry.Generation != nil {
		field.ref = *types.NewIndirectRef(n.number, *entry.Generation)
	}
	m.fields[index] = field
	kids, err := m.DereferenceArray(n.dict["Kids"])
	if err != nil {
		return nil, err
	}
	if kind := n.dict.Subtype(); kind == nil || *kind != "Widget" || len(kids) > 0 {
		n.dict["Kids"] = slices.Clone(kids)
		m.rewrite(field.ref)
		return field, nil
	}
	return field, m.takeApart(field, n)
}

// takeApart leaves the number with the place, since the page and the tags of the file refer to it.
func (m *merger) takeApart(field *mergedField, n *formNode) error {
	widget, place := n.dict, field.ref
	field.dict = types.Dict{"Kids": types.Array{place}}
	for _, key := range slices.Concat(fieldEntries, fieldNames, []string{"Parent"}) {
		if widget[key] != nil {
			field.dict[key] = widget[key]
			delete(widget, key)
		}
	}
	for _, key := range []string{"DA", "Q"} {
		if widget[key] != nil {
			field.dict[key] = widget[key]
		}
	}
	if err := m.split(widget, field.dict); err != nil {
		return err
	}
	var err error
	if field.ref, err = m.add(field.dict); err != nil {
		return err
	}
	widget["Parent"] = field.ref
	m.rewrite(place)
	if n.parent != nil {
		if _, err := m.replace(n.parent.dict, fieldList{n.parent, "Kids"}, place, field.ref); err != nil {
			return err
		}
		m.rewriteNode(n.parent)
	}
	listed, err := m.replace(m.form, fieldList{key: "Fields"}, place, field.ref)
	if err != nil {
		return err
	}
	if !listed && n.parent == nil {
		if err := m.append("Fields", field.ref); err != nil {
			return err
		}
	}
	_, err = m.replace(m.form, fieldList{key: "CO"}, place, field.ref)
	m.rewriteForm()
	return err
}

// split moves the scripts that belong to a field from one of its places to field, which may be nil.
func (m *merger) split(widget, field types.Dict) error {
	events, err := m.DereferenceDict(widget["AA"])
	if events == nil || err != nil {
		return err
	}
	if err := m.spend(elements(events, 0)); err != nil {
		return err
	}
	rest, moved := events.Clone().(types.Dict), types.Dict{}
	for _, key := range fieldEvents {
		if rest[key] != nil {
			moved[key] = rest[key]
			delete(rest, key)
		}
	}
	if delete(widget, "AA"); len(rest) > 0 {
		widget["AA"] = rest
	}
	if field != nil && len(moved) > 0 {
		field["AA"] = moved
	}
	return nil
}

// list copies a list of d the first time, since objects may share one, and remembers what stands where. Afterwards d
// has the copy itself. There can be thousands of changes to a list with thousands of entries.
func (m *merger) list(d types.Dict, l fieldList) (list types.Array, at map[int][]int, err error) {
	if at = m.lists[l]; at != nil {
		list, _ = d[l.key].(types.Array)
		return list, at, nil
	}
	if list, err = m.DereferenceArray(d[l.key]); err != nil {
		return nil, nil, err
	}
	if err := m.spend(len(list)); err != nil {
		return nil, nil, err
	}
	list, at = slices.Clone(list), map[int][]int{}
	for i, o := range list {
		if ref, ok := o.(types.IndirectRef); ok {
			at[ref.ObjectNumber.Value()] = append(at[ref.ObjectNumber.Value()], i)
		}
	}
	if m.lists[l] = at; list != nil {
		d[l.key] = list
	}
	return list, at, nil
}

func (m *merger) replace(d types.Dict, l fieldList, old, new types.IndirectRef) (found bool, err error) {
	list, at, err := m.list(d, l)
	if err != nil {
		return false, err
	}
	places := at[old.ObjectNumber.Value()]
	for _, i := range places {
		list[i] = new
	}
	delete(at, old.ObjectNumber.Value())
	return len(places) > 0, nil
}

// append adds to a list of the form.
func (m *merger) append(key string, ref types.IndirectRef) error {
	list, _, err := m.list(m.form, fieldList{key: key})
	if err == nil {
		m.form[key] = append(list, ref)
	}
	return err
}

// brought makes a field of the other file one of the document.
func (m *merger) brought(g *group, index int) (*mergedField, error) {
	if field := g.fields[index]; field != nil {
		return field, nil
	}
	f := &g.from.form.Fields[index]
	nodes := g.from.nodesOf(index)
	if len(nodes) == 0 {
		return nil, nil
	}
	n := nodes[0]
	d := types.Dict{}
	for _, key := range fieldEntries {
		if value := g.from.plain(g.from.inherited(n, key), 0); value != nil {
			d[key] = value
		}
	}
	if d["V"] == nil && f.Type == doc.TextField && len(f.Values) > 0 {
		d["V"] = text(f.Values[0]) // a long one is an object of its own
	}
	if f.Label != f.Name {
		d["TU"] = text(f.Label)
	}
	// What the form works out by itself has to be typed in when the way it does that stays behind.
	flags := g.from.flags(n)
	switch {
	case f.Locked:
		flags |= flagReadOnly
	case f.Calculated && f.Formula == nil:
		flags &^= flagReadOnly
	}
	if d["Ff"] = types.Integer(flags); flags == 0 {
		delete(d, "Ff")
	}
	field, err := m.place(g, g.names[index], d)
	if err != nil {
		return nil, err
	}
	g.fields[index] = field
	return field, nil
}

// place adds a field below the parents that its name asks for.
func (m *merger) place(g *group, name string, d types.Dict) (*mergedField, error) {
	parts := strings.Split(name, ".")
	clash := g.nodes[name] != nil || len(parts) > mostParents
	for i, end := 0, 0; i < len(parts)-1 && !clash; i++ {
		end += len(parts[i])
		clash = g.ends[name[:end]]
		end++
	}
	if clash {
		// Two fields have this name, or it is that of a group too, or no reader would go that deep.
		top := strings.Join(parts, "_")
		number := max(g.next[top], 2)
		for name = numbered(top, number); g.nodes[name] != nil || m.taken[name]; name = numbered(top, number) {
			number++
		}
		g.next[top] = number + 1
		parts = []string{name}
	}
	var parent *mergedField
	end := -1
	for i, part := range parts {
		end += 1 + len(part)
		path := name[:end]
		node := g.nodes[path]
		if node == nil {
			entries := types.Dict{}
			if i == len(parts)-1 {
				entries = d
			}
			entries["T"] = text(part)
			if parent != nil {
				entries["Parent"] = parent.ref
			}
			ref, err := m.add(entries)
			if err != nil {
				return nil, err
			}
			node = &mergedField{entries, ref}
			g.nodes[path] = node
			if parent != nil {
				parent.add(ref)
			} else if err := m.append("Fields", ref); err != nil {
				return nil, err
			}
		}
		parent = node
	}
	g.ends[name] = true
	return parent, nil
}

// dress gives a place what it had from its field or from the form it comes from.
func (m *merger) dress(g *group, widget types.Dict, page, index int) error {
	_, list, err := g.from.annots(page)
	if err != nil {
		return err
	}
	n := g.from.above(list[index], 0)
	align, _ := g.from.at(cmp.Or(g.from.inherited(n, "Q"), g.from.common["Q"])).(types.Integer)
	if delete(widget, "Q"); align != 0 {
		widget["Q"] = align
	}
	style, ok := unescaped(g.from.at(cmp.Or(g.from.inherited(n, "DA"), g.from.common["DA"])))
	if !ok {
		return g.from.err
	}
	words := strings.Fields(strings.ReplaceAll(style, "/", " /"))
	for i, word := range words {
		if i+2 < len(words) && strings.HasPrefix(word, "/") && words[i+2] == "Tf" {
			name, err := m.font(g, word[1:])
			if err != nil {
				return err
			}
			words[i] = "/" + name
		}
	}
	escaped, err := types.Escape(strings.Join(words, " "))
	if err != nil {
		return err
	}
	widget["DA"] = types.StringLiteral(*escaped)
	return g.from.err
}

// font brings a font of the other form along and returns the name it has here.
func (m *merger) font(g *group, name string) (string, error) {
	if known, ok := g.fonts[name]; ok {
		return known, nil
	}
	g.fonts[name] = name
	key, err := types.DecodeName(name)
	if err != nil {
		return name, nil
	}
	theirs := as[types.Dict](g.from, as[types.Dict](g.from, g.from.common["DR"])["Font"])
	font := theirs[key]
	if as[types.Dict](g.from, font) == nil {
		return name, g.from.err
	}
	if m.fonts == nil {
		resources, err := m.DereferenceDict(m.form["DR"])
		if err != nil {
			return "", err
		}
		fonts, err := m.DereferenceDict(resources["Font"])
		if err != nil {
			return "", err
		}
		if err := m.spend(len(resources) + len(fonts)); err != nil {
			return "", err
		}
		// Other parts of the file may use the same dictionaries.
		m.fonts = types.Dict{}
		maps.Copy(m.fonts, fonts)
		own := types.Dict{"Font": m.fonts}
		for key, value := range resources {
			if key != "Font" {
				own[key] = value
			}
		}
		m.form["DR"] = own
	}
	free := key
	for number := 2; m.fonts[free] != nil; number++ {
		if m.sameFont(m.fonts[free], g.from, font) {
			g.fonts[name] = types.EncodeName(free)
			return g.fonts[name], nil
		}
		free = fmt.Sprintf("%s%d", key, number)
	}
	copied, err := m.bring(g, font, 0)
	if err != nil {
		return "", err
	}
	m.fonts[free] = copied
	g.fonts[name] = types.EncodeName(free)
	return g.fonts[name], nil
}

// sameFont compares fonts without a file of their own, like Helvetica.
func (m *merger) sameFont(own types.Object, from *formReader, other types.Object) bool {
	d, err := m.DereferenceDict(own)
	if err != nil || d["FontDescriptor"] != nil || as[types.Dict](from, other)["FontDescriptor"] != nil {
		return false
	}
	var a, b strings.Builder
	return m.canonical(&a, own, 0) == nil && from.canonical(&b, other, 0) == nil && a.String() == b.String()
}

// bring copies an object of the other file with all it refers to.
func (m *merger) bring(g *group, o types.Object, depth int) (types.Object, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("%w: a font is nested too deeply", ErrTooLarge)
	}
	if ref, ok := o.(types.IndirectRef); ok {
		number := ref.ObjectNumber.Value()
		if known, ok := g.copied[number]; ok {
			return known, nil
		}
		place, err := m.InsertObject(nil)
		if err != nil {
			return nil, err
		}
		own := *types.NewIndirectRef(place, 0)
		g.copied[number] = own
		found, err := g.from.Dereference(o)
		if err != nil {
			return nil, err
		}
		copied, err := m.bring(g, found, depth+1)
		if err != nil {
			return nil, err
		}
		if entry, ok := m.FindTableEntryLight(place); ok {
			entry.Object = copied
			m.Write.IncrementWithObjNr(place)
		}
		return own, nil
	}
	if err := m.spend(1); err != nil {
		return nil, err
	}
	entries := func(d types.Dict) (types.Dict, error) {
		own := types.Dict{}
		for key, value := range d {
			copied, err := m.bring(g, value, depth+1)
			if err != nil {
				return nil, err
			}
			own[key] = copied
		}
		return own, nil
	}
	switch o := o.(type) {
	case types.Dict:
		return entries(o)
	case types.StreamDict:
		if err := m.spend(len(o.Raw) / elementSize); err != nil {
			return nil, err
		}
		d, err := entries(o.Dict)
		o.Dict = d
		return o, err
	case types.Array:
		own := make(types.Array, len(o))
		for i := range o {
			copied, err := m.bring(g, o[i], depth+1)
			if err != nil {
				return nil, err
			}
			own[i] = copied
		}
		return own, nil
	}
	return o, nil
}

// plain copies short text, names, numbers and lists of them. Anything else is nil.
func (r *formReader) plain(o types.Object, depth int) types.Object {
	const deepest = 3 // the two values of an option
	switch o := r.at(o).(type) {
	case types.StringLiteral, types.HexLiteral, types.Name:
		// Thousands of fields can have it from the same parent.
		size := elements(o, 0)
		if size > 8*maxFieldValue/elementSize {
			return nil
		}
		r.charge(size)
		return o
	case types.Integer, types.Float, types.Boolean:
		return o
	case types.Array:
		if depth == deepest {
			return nil
		}
		r.charge(len(o))
		copied := types.Array{}
		for _, entry := range o {
			if value := r.plain(entry, depth+1); value != nil {
				copied = append(copied, value)
			}
		}
		return copied
	}
	return nil
}

// formulas writes the standard scripts of the fields again, with their new names. No script of the other file is taken.
func (m *merger) formulas(g *group) error {
	event := func(field *mergedField, key, script string) {
		if script == "" {
			return
		}
		events, _ := field.dict["AA"].(types.Dict)
		if events == nil {
			events = types.Dict{}
			field.dict["AA"] = events
		}
		events[key] = types.Dict{"S": types.Name("JavaScript"), "JS": text(script)}
	}
	for index, field := range g.fields {
		if format := g.from.form.Fields[index].Format; format != nil {
			event(field, "F", forms.NumberScript(*format))
		}
	}
	names := map[*mergedField]string{}
	for name, node := range g.nodes {
		names[node] = name
	}
	for _, index := range g.from.form.Order {
		field, formula := g.fields[index], g.from.form.Fields[index].Formula
		if field == nil || formula == nil {
			continue
		}
		var inputs []string
		for _, input := range formula.Inputs {
			if from := g.fields[input]; from != nil {
				inputs = append(inputs, names[from])
			}
		}
		if len(inputs) == 0 {
			inputs = []string{""}
		}
		event(field, "C", forms.CalculationScript(formula.Function, inputs))
		if err := m.append("CO", field.ref); err != nil {
			return err
		}
	}
	return nil
}
