package pdfwrite

import (
	"context"
	"errors"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// imported has to come before other changes, as long as the annotations of copied pages are in the same order as in the
// file they come from.
func (w *writer) imported(ctx context.Context, changes Changes) error {
	copied := map[*Origin][]int{}
	var origins []*Origin
	unusable := false
	for at, page := range changes.Pages {
		if page.Origin == nil {
			continue
		}
		if copied[page.Origin] == nil {
			origins = append(origins, page.Origin)
		}
		copied[page.Origin] = append(copied[page.Origin], at)
	}
	route := w.newRoute(changes)
	fields := &merger{writer: w}
	for _, origin := range origins {
		pages := copied[origin]
		from, err := read(ctx, origin.File, origin.Password, model.LISTINFO)
		if err != nil {
			log.Warnf("can't look for layers and popups in an inserted file: %v", err)
			from = nil
		}
		var guide *guide
		if from != nil {
			guide = newGuide(from)
		}
		for _, at := range pages {
			if err := w.references(route, guide, at); err != nil {
				return err
			}
		}
		if from == nil {
			continue
		}
		route.take(guide, pages)
		if err := fields.merge(from, pages, changes, changes.hasOwn(pages[0])); err != nil {
			return err
		}
		if err := w.layers(from, pages, changes); err != nil {
			return err
		}
		unusable = unusable || from.unusable || w.unusable
	}
	if fields.changed {
		w.rewriteForm()
	}
	if unusable {
		log.Warnf("damaged layer settings are left out")
	}
	return errors.Join(route.relabel(), route.addContents(), ctx.Err())
}

// hasOwn says whether the document has the pages of this one's file already, so that it is another copy.
func (c *Changes) hasOwn(at int) bool {
	return slices.ContainsFunc(c.Pages, func(p Page) bool { return p.Origin == nil && p.Source == c.Pages[at].Source })
}

// PDFium leaves every /Parent with its number from the other file, where something else has it here. One that leads out
// of the page, as in form fields, is removed. guide is nil when the other file can't be read.
func (w *writer) references(route *route, guide *guide, at int) error {
	page, copies, err := w.annots(at)
	if err != nil {
		return err
	}
	source := route.changes.Pages[at]
	var originals types.Array
	if guide != nil && source.Index < len(guide.pages) {
		if _, originals, err = guide.annots(source.Index); guide.stopped(err) {
			return err
		}
	}
	paired := len(originals) == len(copies)
	places := map[int]int{} // by the number in the other file
	if paired {
		for i, o := range originals {
			if ref, ok := o.(types.IndirectRef); ok {
				places[ref.ObjectNumber.Value()] = i
			}
		}
	}
	relist := false
	for i, o := range copies {
		annot, err := w.annotation(o)
		if err != nil {
			return err
		}
		if annot == nil {
			continue
		}
		var original types.Dict
		if paired {
			if original, err = guide.annotation(originals[i]); err != nil {
				return err
			}
		}
		changed := route.redirect(annot, original, guide, source.Source)
		if annot["Parent"] != nil {
			changed = true
			delete(annot, "Parent")
			if ref, ok := original["Parent"].(types.IndirectRef); ok {
				place, here := places[ref.ObjectNumber.Value()]
				if here && !leadsNowhere(copies[place], copies[place]) {
					annot["Parent"] = copies[place]
				}
			}
		}
		if !changed {
			continue
		}
		if ref, ok := o.(types.IndirectRef); ok {
			w.rewrite(ref)
		} else {
			relist = true
		}
	}
	if err := w.popups(copies); err != nil || !relist {
		return err
	}
	return w.relist(at, page, copies)
}

// A popup may be missing in the list of the page, so its /Parent is set from the other side as well.
func (w *writer) popups(annots types.Array) error {
	for _, o := range annots {
		annot, err := w.annotation(o)
		if err != nil {
			return err
		}
		popup, err := w.annotation(annot["Popup"])
		if err != nil {
			return err
		}
		owner, ownerOK := o.(types.IndirectRef)
		ref, popupOK := annot["Popup"].(types.IndirectRef)
		if kind := popup.Subtype(); kind != nil && *kind == "Popup" && ownerOK && popupOK {
			popup["Parent"] = owner
			w.rewrite(ref)
		}
	}
	return nil
}

// annotation is nil for whatever isn't one. Such entries are no reason to refuse a file.
func (f *file) annotation(o types.Object) (types.Dict, error) {
	found, err := f.Dereference(o)
	if f.stopped(err) {
		return nil, err
	}
	d, _ := found.(types.Dict)
	if kind := d.Type(); err != nil || kind != nil && *kind != "Annot" {
		return nil, nil
	}
	return d, nil
}

// lenient takes what is missing, damaged or of another type for empty.
func lenient[T types.Object](f *file, o types.Object) (typed T, err error) {
	found, err := f.Dereference(o)
	if f.stopped(err) {
		return typed, err
	}
	typed, ok := found.(T)
	f.unusable = f.unusable || err != nil || found != nil && !ok
	return typed, nil
}

func (f *file) stopped(err error) bool {
	return err != nil && (errors.Is(err, ErrTooLarge) || f.ctx.Err() != nil)
}

// PDFium copies layers with the page, but whether they are shown stands in the catalog of the file they come from.
// Without that all are.
func (w *writer) layers(from *file, pages []int, changes Changes) error {
	catalog, err := from.Catalog()
	if err != nil {
		return err
	}
	properties, err := lenient[types.Dict](from, catalog["OCProperties"])
	if properties == nil || err != nil {
		return err
	}
	c := copies{from: from, to: w.file, seen: map[[2]int]bool{}, layers: map[int]types.Array{}}
	for _, at := range pages {
		if index := changes.Pages[at].Index; index < len(from.pages) {
			if err := c.page(index, at); err != nil {
				return err
			}
		}
	}
	if len(c.layers) == 0 {
		return nil
	}
	return w.addLayers(&c, properties)
}

type copies struct {
	from, to *file
	seen     map[[2]int]bool
	layers   map[int]types.Array // by the layer's number in from
}

func (c *copies) page(from, to int) error {
	original, err := c.from.DereferenceDict(c.from.pages[from])
	if err != nil {
		return err
	}
	copied, err := c.to.DereferenceDict(c.to.pages[to])
	if err != nil {
		return err
	}
	originals, err := c.from.inherited(original, "Resources")
	if err != nil {
		return err
	}
	resources, err := c.to.inherited(copied, "Resources")
	if err != nil {
		return err
	}
	return errors.Join(c.pair(originals, resources, "", 0), c.pair(original["Annots"], copied["Annots"], "", 0))
}

// inherited looks past entries that lead nowhere, as readers do.
func (f *file) inherited(page types.Dict, key string) (types.Object, error) {
	for range maxDepth {
		if page == nil {
			return nil, nil
		}
		if there, err := found[types.Object](f, page[key]); there != nil || err != nil {
			return page[key], err
		}
		parent, err := f.DereferenceDict(page["Parent"])
		if err != nil {
			return nil, err
		}
		page = parent
	}
	return nil, errors.New("page tree has a loop")
}

// These entries lead out of the page, or to a lot of data without layers.
var unrelated = []string{"Parent", "P", "Dest", "A", "AA", "Font", "Metadata", "PieceInfo"}

// The keys in these resources are names a page has chosen, which can be the same as one of the entries above.
var named = []string{"Properties", "XObject", "Pattern", "ExtGState", "Shading"}

// key is the entry of a dictionary the two were found in.
func (c *copies) pair(original, copied types.Object, key string, depth int) error {
	if depth > maxDepth {
		return errors.New("page content is nested too deeply")
	}
	if err := c.to.spend(1); err != nil {
		return err
	}
	from, fromOK := original.(types.IndirectRef)
	to, toOK := copied.(types.IndirectRef)
	if fromOK && toOK {
		numbers := [2]int{from.ObjectNumber.Value(), to.ObjectNumber.Value()}
		if c.seen[numbers] {
			return nil
		}
		c.seen[numbers] = true
	}
	original, err := c.from.Dereference(original)
	if err != nil {
		return err
	}
	if copied, err = c.to.Dereference(copied); err != nil {
		return err
	}
	if list, ok := original.(types.Array); ok {
		other, _ := copied.(types.Array)
		if len(list) != len(other) {
			return nil
		}
		for i := range list {
			if err := c.pair(list[i], other[i], "", depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	d, other := entries(original), entries(copied)
	if d == nil || other == nil {
		return nil
	}
	if kind := d.Type(); kind != nil && *kind == "OCG" {
		if fromOK && toOK {
			number := from.ObjectNumber.Value()
			c.layers[number] = append(c.layers[number], to)
		}
		return nil
	}
	names := slices.Contains(named, key)
	for key, value := range d {
		if other[key] == nil || !names && slices.Contains(unrelated, key) {
			continue
		}
		if err := c.pair(value, other[key], key, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func entries(o types.Object) types.Dict {
	switch o := o.(type) {
	case types.Dict:
		return o
	case types.StreamDict:
		return o.Dict
	}
	return nil
}

// list belongs to the other file and may be long.
func (c *copies) listed(list types.Object) (map[int]bool, error) {
	layers, err := lenient[types.Array](c.from, list)
	if err != nil {
		return nil, err
	}
	numbers := map[int]bool{}
	for _, o := range layers {
		ref, ok := o.(types.IndirectRef)
		c.from.unusable = c.from.unusable || !ok
		if ok && c.layers[ref.ObjectNumber.Value()] != nil {
			numbers[ref.ObjectNumber.Value()] = true
		}
	}
	return numbers, c.from.spend(len(layers))
}

func (c *copies) names(list types.Object) (types.Array, error) {
	entries, err := lenient[types.Array](c.from, list)
	if err != nil {
		return nil, err
	}
	names := make(types.Array, 0, len(entries))
	for _, entry := range entries {
		name, err := lenient[types.Name](c.from, entry)
		if err != nil {
			return nil, err
		}
		if name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

func (w *writer) addLayers(c *copies, properties types.Dict) error {
	theirs, err := lenient[types.Dict](c.from, properties["D"])
	if err != nil {
		return err
	}
	catalog, err := w.Catalog()
	if err != nil {
		return err
	}
	own, err := lenient[types.Dict](w.file, catalog["OCProperties"])
	if err != nil {
		return err
	}
	all := types.Dict{"D": types.Dict{"Order": types.Array{}}}
	if own != nil {
		all = own.Clone().(types.Dict)
	}
	config, err := lenient[types.Dict](w.file, all["D"])
	if err != nil {
		return err
	}
	if config == nil {
		config = types.Dict{}
	} else {
		config = config.Clone().(types.Dict)
	}
	extend := func(d types.Dict, key string, more types.Array) error {
		if len(more) == 0 {
			return nil
		}
		list, err := lenient[types.Array](w.file, d[key])
		if key == "Order" {
			d[key] = slices.Concat(list, more)
		} else {
			// Some viewers stop reading at a damaged entry of the document's own.
			d[key] = slices.Concat(more, list)
		}
		return err
	}

	on, err := c.listed(theirs["ON"])
	if err != nil {
		return err
	}
	off, err := c.listed(theirs["OFF"])
	if err != nil {
		return err
	}
	var every, shown, hidden types.Array
	for number, layers := range c.layers {
		every = append(every, layers...)
		if on[number] || !startsHidden(theirs) && !off[number] {
			shown = append(shown, layers...)
		} else {
			hidden = append(hidden, layers...)
		}
	}
	if !startsHidden(config) {
		shown = nil
	}
	err = errors.Join(extend(all, "OCGs", every), extend(config, "ON", shown), extend(config, "OFF", hidden))
	if config["Order"] != nil {
		err = errors.Join(err, extend(config, "Order", every))
	}
	if err != nil {
		return err
	}
	// These switch layers for the screen, for print and for export.
	uses, err := lenient[types.Array](c.from, theirs["AS"])
	if err != nil {
		return err
	}
	var added types.Array
	for _, o := range uses {
		use, err := lenient[types.Dict](c.from, o)
		if err != nil {
			return err
		}
		numbers, err := c.listed(use["OCGs"])
		if err != nil {
			return err
		}
		var layers types.Array
		for number := range numbers {
			layers = append(layers, c.layers[number]...)
		}
		event, err := lenient[types.Name](c.from, use["Event"])
		if err != nil {
			return err
		}
		if event == "" || len(layers) == 0 {
			continue
		}
		categories, err := c.names(use["Category"])
		if err != nil {
			return err
		}
		if err := c.from.spend(elements(event, 0) + elements(categories, 0) + len(layers)); err != nil {
			return err
		}
		added = append(added, types.Dict{"Event": event, "OCGs": layers, "Category": categories})
	}
	if err := extend(config, "AS", added); err != nil {
		return err
	}
	all["D"] = config
	catalog["OCProperties"] = all
	w.rewrite(*w.Root)
	return nil
}

func startsHidden(config types.Dict) bool { return config["BaseState"] == types.Name("OFF") }
