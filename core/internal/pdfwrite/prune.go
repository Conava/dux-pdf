package pdfwrite

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

// maxTags limits how deep the elements of a tagged file lie in each other.
const maxTags = 500

type Preparation struct {
	Encrypted bool // what another reader found
	// Kept says which pages of a file that is written anew stay. It is nil for a file that pages are copied from.
	Kept []bool
	// TakeMetadata is for an encrypted result. With DropMetadata it can't be put back.
	TakeMetadata, DropMetadata bool
	// Redactions are by the page's place in the file. With one the whole file loses its descriptions, and all copies of
	// what was on the page. The caller has to have PDFium write the result anew, or the content stays in it unused.
	Redactions map[int]Redaction
	// Redacted is for the other files that go into the same result.
	Redacted bool
	// Fields are those of the form that lose their value or calculation with what was redacted.
	Fields []doc.Settled
}

func (p Preparation) redacted() bool { return p.Redacted || len(p.Redactions) > 0 }

// PDFium adds a missing identifier when it writes an encrypted file. The key depends on it, so no password would work
// any more.
var ErrNoID = errors.New("the encrypted file has no identifier")

// Prepare removes what PDFium would leave in the file or write wrongly. It returns nil when there is nothing to change.
//
// For pages that aren't kept, that is their form fields, annotations, text for screen readers, labels, names and entries
// in the table of contents. PDFium removes the pages themselves. In a file that pages are copied from, missing
// annotations become empty entries, so that the others keep their places. Append removes those.
//
// Pages that are kept get what they inherit as entries of their own. Those to copy lose content that leads nowhere.
func Prepare(ctx context.Context, data *io.SectionReader, password string, p Preparation) (out *io.SectionReader, taken Metadata, err error) {
	out, err = sharing(ctx, shareOf(data.Size()), func(ctx context.Context) (*io.SectionReader, error) {
		w, err := open(ctx, data, password, p.Encrypted)
		if err != nil {
			return nil, err
		}
		if p.Kept != nil {
			const mixesID = 4 // the last revision that does
			if p.Encrypted && w.E.R <= mixesID && len(w.ID) == 0 {
				return nil, ErrNoID
			}
			if err = w.withoutPages(p.Kept, p); err == nil {
				err = w.spellOut(p.Kept)
			}
		} else if err = errors.Join(w.emptyMissing(), w.closeGaps()); err == nil {
			err = w.withoutPages(slices.Repeat([]bool{true}, len(w.pages)), p)
		}
		if err != nil {
			return nil, err
		}
		if p.redacted() || p.TakeMetadata {
			taken = w.takeMetadata(p.DropMetadata || p.redacted())
		}
		if p.redacted() {
			w.rewrite(*w.Root) // so that there is a new trailer in any case
		}
		tail, err := w.tail(ctx, data)
		if err == nil && p.redacted() {
			tail, err = withoutTrailerEntries(ctx, data, tail)
		}
		if len(tail) == 0 || err != nil {
			return nil, err
		}
		return joined(data, tail), nil
	})
	return out, taken, err
}

// entry is from a list of annotations and leads to found.
func leadsNowhere(entry, found types.Object) bool {
	d, direct := entry.(types.Dict)
	return found == nil || direct && len(d) == 0
}

func (w *writer) emptyMissing() error {
	for page := range w.pages {
		d, list, err := w.annots(page)
		if err != nil {
			return err
		}
		changed := false
		for i, o := range list {
			found, err := w.Dereference(o)
			if err != nil {
				return err
			}
			if found == nil {
				list[i], changed = types.Dict{}, true
			}
		}
		if !changed {
			continue
		}
		if err := w.relist(page, d, list); err != nil {
			return err
		}
	}
	return nil
}

func (w *writer) dropEmpty(page int) error {
	d, list, err := w.annots(page)
	if err != nil {
		return err
	}
	left := slices.DeleteFunc(slices.Clone(list), func(o types.Object) bool { return leadsNowhere(o, o) })
	if len(left) == len(list) {
		return nil
	}
	return w.relist(page, d, left)
}

func (w *writer) withoutPages(kept []bool, preparation Preparation) error {
	if len(w.pages) != len(kept) {
		return fmt.Errorf("file has %d pages instead of %d", len(w.pages), len(kept))
	}
	redactions, redacted := preparation.Redactions, preparation.redacted()
	pagesGo := slices.Contains(kept, false)
	if !pagesGo && !redacted {
		return nil
	}
	p := pruner{writer: w, pages: map[int]bool{}, shown: map[int]bool{}, removed: map[int]bool{}, seen: map[int]bool{}, secrets: &secrets{}}
	stays := func(page int) bool { return kept[page] }
	if redacted {
		err := errors.Join(w.settle(preparation.Fields), checkRedactions(redactions, len(w.pages)), w.separate(redactions))
		if err == nil {
			p.secrets, err = w.secrets(redactions, stays)
		}
		if err != nil {
			return err
		}
	}
	for page, ref := range w.pages {
		// The same page may be listed twice.
		p.pages[ref.ObjectNumber.Value()] = p.pages[ref.ObjectNumber.Value()] || kept[page]
	}
	if err := p.annotations(); err != nil {
		return err
	}
	if err := p.form(); err != nil {
		return err
	}
	// Whatever still refers to one of them gets nothing any more.
	for number := range p.removed {
		if entry, ok := p.FindTableEntryLight(number); ok {
			entry.Object = types.Dict{}
			p.Write.IncrementWithObjNr(number)
		}
	}
	if pagesGo {
		if err := p.withoutTargets(kept); err != nil {
			return err
		}
	}
	if err := p.structure(); err != nil || !redacted {
		return err
	}
	return p.replaceContent(redactions, stays)
}

// The maps go by object number.
type pruner struct {
	*writer
	pages   map[int]bool   // whether they stay
	shown   map[int]bool   // annotations on pages that stay
	removed map[int]bool   // annotations and fields
	seen    map[int]bool   // fields
	secrets *secrets       // empty when no page is redacted
	tagged  map[int]places // what is known of elements of the structure
	roles   types.Dict     // what their own names stand for
	hollow  map[int]bool   // elements that have no content any more
}

func (p *pruner) annotations() error {
	for _, stays := range []bool{true, false} {
		for page, ref := range p.writer.pages {
			if p.pages[ref.ObjectNumber.Value()] != stays {
				continue
			}
			_, list, err := p.annots(page)
			if err != nil {
				return err
			}
			for i, o := range list {
				if ref, ok := o.(types.IndirectRef); ok {
					number := ref.ObjectNumber.Value()
					if stays {
						if p.secrets.leaves[page][i] {
							continue
						}
						p.shown[number] = true
					} else if !p.shown[number] {
						p.removed[number] = true
					}
				}
			}
		}
	}
	maps.Copy(p.removed, p.secrets.annots)
	return nil
}

// ok is false when o leads to no page.
func (p *pruner) gone(o types.Object) (gone, ok bool) {
	ref, ok := o.(types.IndirectRef)
	if !ok {
		return false, false
	}
	stays, ok := p.pages[ref.ObjectNumber.Value()]
	return !stays, ok
}

func (p *pruner) form() error {
	catalog, err := p.Catalog()
	if err != nil {
		return err
	}
	form, err := p.DereferenceDict(catalog["AcroForm"])
	if form == nil || err != nil {
		return err
	}
	list, err := p.DereferenceArray(form["Fields"])
	if err != nil {
		return err
	}
	left, changed, err := p.fields(list, 0)
	if err != nil || !changed {
		return err
	}
	form["Fields"] = left
	order, err := p.DereferenceArray(form["CO"])
	if err != nil {
		return err
	}
	if order != nil {
		form["CO"] = slices.DeleteFunc(slices.Clone(order), p.isRemoved)
	}
	// The same form once more in another format, with the values.
	delete(form, "XFA")
	if ref, ok := catalog["AcroForm"].(types.IndirectRef); ok {
		p.rewrite(ref)
	} else {
		p.rewrite(*p.Root)
	}
	return nil
}

func (p *pruner) isRemoved(o types.Object) bool {
	ref, ok := o.(types.IndirectRef)
	return ok && p.removed[ref.ObjectNumber.Value()]
}

// fields returns those that still have a place on a page, or never had one. A field with a single place is often one
// object with it.
func (p *pruner) fields(list types.Array, depth int) (left types.Array, changed bool, err error) {
	if depth > maxDepth {
		return nil, false, errors.New("form fields are nested too deeply")
	}
	// Fields may share a list.
	if err := p.spend(elements(list, 0)); err != nil {
		return nil, false, err
	}
	for _, o := range list {
		ref, ok := o.(types.IndirectRef)
		if !ok {
			left = append(left, o)
			continue
		}
		number := ref.ObjectNumber.Value()
		field, err := p.DereferenceDict(ref)
		if err != nil {
			return nil, false, err
		}
		kids, err := p.DereferenceArray(field["Kids"])
		if err != nil {
			return nil, false, err
		}
		if gone, _ := p.gone(field["P"]); (gone || p.redacted(field["P"])) && !p.shown[number] && len(kids) == 0 {
			p.removed[number] = true
		}
		if len(kids) > 0 && !p.removed[number] && !p.seen[number] {
			p.seen[number] = true
			remaining, kidsChanged, err := p.fields(kids, depth+1)
			if err != nil {
				return nil, false, err
			}
			if kidsChanged {
				changed = true
				field["Kids"] = remaining
				p.rewrite(ref)
				if len(remaining) == 0 {
					p.removed[number] = true
				}
			}
		}
		if p.removed[number] {
			changed = true
			continue
		}
		left = append(left, o)
	}
	return left, changed, nil
}

// structure removes the text that elements of a tagged file have for content on a page that goes or is redacted.
func (p *pruner) structure() error {
	catalog, err := p.Catalog()
	if err != nil {
		return err
	}
	root, err := p.DereferenceDict(catalog["StructTreeRoot"])
	if root == nil || err != nil {
		return err
	}
	holder := *p.Root
	if ref, ok := catalog["StructTreeRoot"].(types.IndirectRef); ok {
		holder = ref
	}
	p.tagged, p.hollow = map[int]places{}, map[int]bool{}
	if p.roles, err = lenient[types.Dict](p.file, root["RoleMap"]); err != nil {
		return err
	}
	if _, err = p.tags(root["K"], nil, holder, 0); err != nil {
		return err
	}
	// An element can be left there that no other one has any more.
	if err := p.parentTree(root["ParentTree"], holder, map[int]bool{}, 0); err != nil {
		return err
	}
	if !p.secrets.all {
		return nil
	}
	left, dropped, err := p.withoutContent(root["K"], nil)
	if err != nil {
		return err
	}
	if dropped {
		if root["K"] = left; left == nil {
			delete(root, "K")
		}
	}
	if only(root, keptOfStructure) || dropped {
		p.rewrite(holder)
	}
	return nil
}

func (p *pruner) parentTree(o types.Object, holder types.IndirectRef, seen map[int]bool, depth int) error {
	if ref, ok := o.(types.IndirectRef); ok {
		if seen[ref.ObjectNumber.Value()] {
			return nil
		}
		seen[ref.ObjectNumber.Value()], holder = true, ref
	}
	node, err := lenient[types.Dict](p.file, o)
	if node == nil || err != nil || depth > maxDepth {
		return err
	}
	pairs, err := lenient[types.Array](p.file, node["Nums"])
	if err != nil {
		return err
	}
	for i := 1; i < len(pairs); i += 2 {
		if _, err := p.tags(pairs[i], nil, holder, 0); err != nil {
			return err
		}
	}
	kids, err := lenient[types.Array](p.file, node["Kids"])
	if err != nil {
		return err
	}
	for _, kid := range kids {
		if err := p.parentTree(kid, holder, seen, depth+1); err != nil {
			return err
		}
	}
	return nil
}

type places struct{ gone, stays, redacted bool }

func (a places) and(b places) places {
	return places{a.gone || b.gone, a.stays || b.stays, a.redacted || b.redacted}
}

// o is one entry or a list, and holder the object it is written in. page is the one the element names.
func (p *pruner) tags(o, page types.Object, holder types.IndirectRef, depth int) (found places, err error) {
	if depth > maxTags {
		return places{}, errors.New("tags are nested too deeply")
	}
	if ref, ok := o.(types.IndirectRef); ok {
		number := ref.ObjectNumber.Value()
		if known, seen := p.tagged[number]; seen {
			return known, nil
		}
		p.tagged[number] = places{}
		defer func() { p.tagged[number] = found }()
		holder = ref
	}
	o, err = p.Dereference(o)
	if err != nil {
		return places{}, err
	}
	switch o := o.(type) {
	case types.Integer:
		return p.place(page), nil
	case types.Array:
		var all places
		for _, entry := range o {
			found, err := p.tags(entry, page, holder, depth+1)
			if err != nil {
				return places{}, err
			}
			all = all.and(found)
		}
		return all, nil
	case types.Dict:
		if isContent(o) {
			return p.place(cmp.Or(o["Pg"], page)), nil
		}
		return p.element(o, holder, depth)
	}
	return places{}, nil
}

// isContent says that an entry leads to content of a page or to an object on it, and isn't an element.
func isContent(d types.Dict) bool {
	kind := d.Type()
	return kind != nil && (*kind == "MCR" || *kind == "OBJR")
}

func (p *pruner) element(d types.Dict, holder types.IndirectRef, depth int) (places, error) {
	all, err := p.tags(d["K"], d["Pg"], holder, depth+1)
	if err != nil {
		return places{}, err
	}
	all = all.and(p.place(d["Pg"]))
	changed := false
	unknown := all == places{}
	switch {
	case all.redacted, all.gone && p.secrets.all:
		content, dropped, err := p.withoutContent(d["K"], d["Pg"])
		if err != nil {
			return places{}, err
		}
		if dropped {
			if d["K"] = content; content == nil {
				delete(d, "K")
				p.hollow[holder.ObjectNumber.Value()] = true
			}
		}
		changed = p.nameless(d) || dropped
	case unknown && p.secrets.all:
		changed = p.nameless(d)
	case all.gone && !all.stays:
		changed = without(d, textsOfElement)
	}
	if changed {
		p.rewrite(holder)
	}
	return all, nil
}

// nameless leaves an element only what says nothing about its content. Its kind can have a name that somebody chose.
func (p *pruner) nameless(d types.Dict) (changed bool) {
	changed = only(d, keptOfElement)
	kind, err := p.Dereference(d["S"])
	if name, ok := kind.(types.Name); err == nil && ok && !slices.Contains(kindsOfElements, name.Value()) {
		d["S"] = types.Name("Div")
		for range maxDepth {
			next, ok := p.roles[name.Value()].(types.Name)
			if !ok {
				break
			}
			if name = next; slices.Contains(kindsOfElements, name.Value()) {
				d["S"] = name
				break
			}
		}
		changed = true
	}
	return changed
}

// withoutContent returns what an element has below it without the content of redacted pages and of those that go, and
// without elements that only had such content. Annotations that stay are no such content.
func (p *pruner) withoutContent(o, page types.Object) (left types.Object, dropped bool, err error) {
	if ref, ok := o.(types.IndirectRef); ok && p.hollow[ref.ObjectNumber.Value()] {
		return nil, true, nil
	}
	found, err := p.Dereference(o)
	if err != nil {
		return nil, false, err
	}
	leaves := func(page types.Object) bool {
		gone, _ := p.gone(page)
		return gone || p.redacted(page)
	}
	switch found := found.(type) {
	case types.Integer:
		if leaves(page) {
			return nil, true, nil
		}
	case types.Dict:
		ref, _ := found["Obj"].(types.IndirectRef)
		if isContent(found) && leaves(cmp.Or(found["Pg"], page)) && !p.shown[ref.ObjectNumber.Value()] {
			return nil, true, nil
		}
	case types.Array:
		var list types.Array
		for _, entry := range found {
			stays, gone, err := p.withoutContent(entry, page)
			if err != nil {
				return nil, false, err
			}
			dropped = dropped || gone
			if stays != nil {
				list = append(list, stays)
			}
		}
		if dropped && len(list) == 0 {
			return nil, true, nil
		}
		if dropped {
			return list, true, p.spend(len(found))
		}
	}
	return o, false, nil
}

func (p *pruner) redacted(page types.Object) bool {
	ref, ok := page.(types.IndirectRef)
	return ok && p.secrets.pages[ref.ObjectNumber.Value()]
}

func (p *pruner) place(page types.Object) places {
	gone, ok := p.gone(page)
	redacted := p.redacted(page)
	return places{gone: ok && gone, stays: ok && !gone && !redacted, redacted: redacted}
}
