package pdfwrite

import (
	"maps"
	"slices"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// inheritable are the entries that a page without them takes from the nodes of the page tree above it. The closest one
// counts, also when it is for resources: lists of several nodes aren't joined.
var inheritable = []string{"Resources", "MediaBox", "CropBox", "Rotate"}

// lent is an entry of a node, which all pages below without one of their own have.
type lent struct {
	object types.Object
	node   int
}

// branches knows what is inherited below each node of the page tree. Of the root it only has what a page of another file
// would take over by mistake: such a page always gets its own resources and size, but may have no crop box and rotation.
type branches struct {
	*file
	root  types.IndirectRef
	nodes map[int]map[string]lent
}

// found is an object of a type. What is missing, damaged or of another type is as good as not there.
func found[T types.Object](f *file, o types.Object) (typed T, err error) {
	at, err := f.Dereference(o)
	if f.stopped(err) {
		return typed, err
	}
	typed, _ = at.(T)
	return typed, nil
}

func (f *file) branches() (*branches, error) {
	root, err := f.Pages()
	if err != nil {
		return nil, err
	}
	b := &branches{file: f, root: *root, nodes: map[int]map[string]lent{}}
	d, err := f.DereferenceDict(*root)
	if err != nil {
		return nil, err
	}
	number := root.ObjectNumber.Value()
	b.nodes[number] = map[string]lent{}
	if d["Kids"] == nil {
		return b, nil // the only page itself, in the place of the tree
	}
	return b, b.add(b.nodes[number], d, number, "CropBox", "Rotate")
}

// add puts the entries of a node over those from above.
func (b *branches) add(known map[string]lent, node types.Dict, number int, keys ...string) error {
	for _, key := range keys {
		there, err := b.has(node, key)
		if err != nil {
			return err
		}
		if there {
			known[key] = lent{node[key], number}
		}
	}
	return nil
}

// above returns what a page gets from the tree, as far as it could lose it. Like PDFium it follows the way up that the
// page names, which in a damaged file can be another one than the way down.
func (b *branches) above(page types.Dict) (map[string]lent, error) {
	type step struct {
		number int
		dict   types.Dict
	}
	var way []step
	var known map[string]lent
	passed := map[int]bool{}
	for next, ok := page["Parent"].(types.IndirectRef); ok; {
		number := next.ObjectNumber.Value()
		if known = b.nodes[number]; known != nil || passed[number] {
			break
		}
		passed[number] = true
		node, err := found[types.Dict](b.file, next)
		if err != nil {
			return nil, err
		}
		way = append(way, step{number, node})
		next, ok = node["Parent"].(types.IndirectRef)
	}
	for _, node := range slices.Backward(way) {
		if known = maps.Clone(known); known == nil {
			known = map[string]lent{}
		}
		if err := b.add(known, node.dict, node.number, inheritable...); err != nil {
			return nil, err
		}
		b.nodes[node.number] = known
	}
	return known, nil
}

// has is false for an entry that leads nowhere, which readers look past.
func (b *branches) has(d types.Dict, key string) (bool, error) {
	o, err := found[types.Object](b.file, d[key])
	return o != nil, err
}

func (b *branches) rootLends() bool { return len(b.nodes[b.root.ObjectNumber.Value()]) > 0 }

// inherits says whether a page could lose something that it doesn't have itself.
func (b *branches) inherits() (bool, error) {
	if b.rootLends() {
		return true, nil // pages of other files could get it, even when all pages here have their own
	}
	for _, ref := range b.pages {
		page, err := b.DereferenceDict(ref)
		if err != nil {
			return false, err
		}
		lent, err := b.above(page)
		if err != nil {
			return false, err
		}
		for key := range lent {
			if own, err := b.has(page, key); err != nil || !own {
				return err == nil, err
			}
		}
	}
	return false, nil
}

// spellOut writes into each page that stays what it inherits. PDFium hangs all pages on the root of the tree when their
// order changes, and those of other files too, so a page would lose what an inner node has, without an error.
func (w *writer) spellOut(kept []bool) error {
	b, err := w.branches()
	if err != nil {
		return err
	}
	shared := map[int]types.IndirectRef{} // lists of resources that were a part of a node
	for i, ref := range w.pages {
		if !kept[i] {
			continue
		}
		page, err := w.DereferenceDict(ref)
		if err != nil {
			return err
		}
		lent, err := b.above(page)
		if err != nil {
			return err
		}
		for _, key := range inheritable {
			from, ok := lent[key]
			if !ok {
				continue
			}
			if own, err := b.has(page, key); err != nil {
				return err
			} else if own {
				continue
			}
			value := from.object
			switch direct := value.(type) {
			case types.Dict:
				if _, ok := shared[from.node]; !ok {
					if shared[from.node], err = w.add(direct); err != nil {
						return err
					}
				}
				value = shared[from.node]
			case types.Array:
				if err := w.spend(elements(direct, 0)); err != nil {
					return err
				}
				value = direct.Clone()
			}
			page[key] = value
			w.rewrite(ref)
		}
	}
	if !b.rootLends() {
		return nil
	}
	root, err := w.DereferenceDict(b.root)
	if err != nil {
		return err
	}
	without(root, []string{"CropBox", "Rotate"})
	w.rewrite(b.root)
	return nil
}

// gapless returns the content streams of a page without the entries that lead nowhere, and whether there were any.
func (f *file) gapless(page types.Dict) (types.Array, bool, error) {
	list, err := found[types.Array](f, page["Contents"])
	if err != nil {
		return nil, false, err
	}
	var left types.Array
	for _, o := range list {
		there, err := found[types.Object](f, o)
		if err != nil {
			return nil, false, err
		}
		if there != nil {
			left = append(left, o)
		}
	}
	return left, len(left) < len(list), f.spend(len(list))
}

// dead returns the entries of a page that lead nowhere, although it could inherit them.
func (f *file) dead(page types.Dict) (keys []string, err error) {
	for _, key := range inheritable {
		if page[key] == nil {
			continue
		}
		o, err := found[types.Object](f, page[key])
		if err != nil {
			return nil, err
		}
		if o == nil {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

// closeGaps is for a file that pages are copied from. PDFium gives a copy no content at all when one entry of the list
// leads nowhere, and nothing from the page tree in the place of such an entry.
func (w *writer) closeGaps() error {
	for _, ref := range w.pages {
		page, err := w.DereferenceDict(ref)
		if err != nil {
			return err
		}
		left, gaps, err := w.gapless(page)
		if err != nil {
			return err
		}
		if gaps {
			page["Contents"] = left
		}
		dead, err := w.dead(page)
		if err != nil {
			return err
		}
		if without(page, dead) || gaps {
			w.rewrite(ref)
		}
	}
	return nil
}

// Shown counts what the content of a page is made of, which is the same in a file and in the one made from it.
type Shown struct {
	Streams int // of content that have data
	Fonts   int
	Drawn   int // pictures and forms
	Others  int // colors, patterns and the like
	Packed  int // bytes of the streams that are compressed. PDFium compresses the others.
}

// Lacks says whether something is gone since before.
func (s Shown) Lacks(before Shown) bool {
	return s.Streams < before.Streams || s.Packed < before.Packed || s.Fonts < before.Fonts || s.Drawn < before.Drawn || s.Others < before.Others
}

// counter remembers the lists that many pages share.
type counter struct {
	*branches
	lists map[int]Shown
	parts map[int]int
}

func (c *counter) shown(page types.Dict) (Shown, error) {
	resources, number := page["Resources"], 0
	if own, err := c.has(page, "Resources"); err != nil {
		return Shown{}, err
	} else if !own {
		above, err := c.above(page)
		if err != nil {
			return Shown{}, err
		}
		from, ok := above["Resources"]
		if !ok {
			root, err := c.DereferenceDict(c.root)
			if err != nil {
				return Shown{}, err
			}
			from = lent{root["Resources"], c.root.ObjectNumber.Value()}
		}
		resources, number = from.object, from.node
	}
	if ref, ok := resources.(types.IndirectRef); ok {
		number = ref.ObjectNumber.Value()
	}
	shown, known := c.lists[number]
	if !known || number == 0 {
		var err error
		if shown, err = c.listed(resources); err != nil {
			return Shown{}, err
		}
		if number > 0 {
			c.lists[number] = shown
		}
	}
	content, err := found[types.Object](c.file, page["Contents"])
	if err != nil {
		return Shown{}, err
	}
	streams, ok := content.(types.Array)
	if !ok {
		streams = types.Array{content}
	}
	for _, o := range streams {
		stream, err := found[types.StreamDict](c.file, o)
		if err != nil {
			return Shown{}, err
		}
		// Damaged files can have a description there, which goes with a redaction.
		if len(stream.Raw) > 0 && stream.Dict["Type"] != types.Name("Metadata") {
			shown.Streams++
			if stream.Dict["Filter"] != nil {
				shown.Packed += len(stream.Raw)
			}
		}
	}
	return shown, c.spend(len(streams))
}

func (c *counter) listed(resources types.Object) (Shown, error) {
	var shown Shown
	lists, err := found[types.Dict](c.file, resources)
	if err != nil {
		return shown, err
	}
	for key, list := range lists {
		count, err := c.entries(list)
		if err != nil {
			return shown, err
		}
		switch key {
		case "Font":
			shown.Fonts += count
		case "XObject":
			shown.Drawn += count
		case "ExtGState", "ColorSpace", "Pattern", "Shading", "Properties":
			shown.Others += count
		}
	}
	return shown, nil
}

// entries counts those of a list that lead somewhere.
func (c *counter) entries(list types.Object) (int, error) {
	ref, shared := list.(types.IndirectRef)
	if count, known := c.parts[ref.ObjectNumber.Value()]; known && shared {
		return count, nil
	}
	all, err := found[types.Dict](c.file, list)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, entry := range all {
		leads, err := found[types.Object](c.file, entry)
		if err != nil {
			return 0, err
		}
		if leads != nil {
			count++
		}
	}
	if shared {
		c.parts[ref.ObjectNumber.Value()] = count
	}
	return count, c.spend(len(all))
}
