package pdfwrite

import (
	"slices"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// ownNames gives annotations of copied pages a name of their own, since /NM is what tells annotations apart. The new
// name has the page's id, so saving again gives the same one.
func (w *writer) ownNames(changes Changes) error {
	if !slices.ContainsFunc(changes.Pages, func(p Page) bool { return p.Origin != nil }) {
		return nil
	}
	taken := map[string]bool{}
	// The pages that were in the file keep their names.
	for _, copies := range []bool{false, true} {
		for at, page := range changes.Pages {
			if (page.Origin != nil) != copies {
				continue
			}
			if err := w.names(at, page, taken); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *writer) names(at int, page Page, taken map[string]bool) error {
	d, list, err := w.annots(at)
	if err != nil {
		return err
	}
	relist := false
	for i, o := range list {
		annot, err := w.annotation(o)
		if err != nil {
			return err
		}
		if annot == nil || annot["NM"] == nil {
			continue
		}
		object, err := w.Dereference(annot["NM"])
		if w.stopped(err) {
			return err
		}
		name, ok := unescaped(object)
		if !ok || name == "" {
			continue
		}
		if page.Origin == nil || !taken[name] {
			taken[name] = true
			continue
		}
		for taken[name] {
			name += "." + page.ID
		}
		taken[name] = true
		renamed := annot.Clone().(types.Dict)
		renamed["NM"] = text(name)
		if ref, ok := o.(types.IndirectRef); ok {
			if entry, found := w.FindTableEntryForIndRef(&ref); found {
				entry.Object = renamed
				w.rewrite(ref)
			}
		} else {
			list[i], relist = renamed, true
		}
	}
	if relist {
		return w.relist(at, d, list)
	}
	return nil
}
