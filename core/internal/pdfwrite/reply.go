package pdfwrite

import (
	"fmt"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

// Hidden, and like a note that can't be zoomed or turned. Other apps list it with what it answers.
const replyFlags = 30

// answeredRefs gives every annotation of the file that gets a reply an object of its own, since a reply can only refer
// to such a one. It says whether the list changed by that.
func (w *writer) answeredRefs(list types.Array, p Page) (relist bool, err error) {
	for _, a := range p.Added {
		index, fromFile := doc.FileIndex(a.Parent)
		if !fromFile {
			continue
		}
		if index >= len(list) {
			return false, fmt.Errorf("no annotation %d", index)
		}
		if _, ok := list[index].(types.IndirectRef); ok {
			continue
		}
		answered, err := w.DereferenceDict(list[index])
		if err != nil {
			return false, err
		}
		if answered == nil {
			return false, fmt.Errorf("annotation %d is empty", index)
		}
		if list[index], err = w.add(answered); err != nil {
			return false, err
		}
		relist = true
	}
	return relist, nil
}

func (w *writer) reply(a *doc.Annot, page types.IndirectRef) types.Dict {
	d := types.Dict{
		"Type": types.Name("Annot"), "Subtype": types.Name("Text"), "P": page, "F": types.Integer(replyFlags),
		"NM": text(a.NM), "Contents": text(a.Text), "RT": types.Name("R"), "Rect": numbers(a.Rect[:]),
	}
	if a.Author != "" {
		d["T"] = text(a.Author)
	}
	if !a.Created.IsZero() {
		d["CreationDate"] = date(a.Created)
	}
	if !a.Modified.IsZero() {
		d["M"] = date(a.Modified)
	}
	if a.Color != "" {
		d["C"] = colorArray(a.Color)
	}
	return d
}

// answer points each added reply to what it answers, once every added annotation has its object.
func answer(list types.Array, p Page, added map[string]types.IndirectRef, replies map[string]types.Dict) error {
	for _, a := range p.Added {
		reply := replies[a.ID]
		if reply == nil {
			continue
		}
		ref, ok := added[a.Parent]
		if index, fromFile := doc.FileIndex(a.Parent); fromFile {
			ref, ok = list[index].(types.IndirectRef)
		}
		if !ok {
			return fmt.Errorf("a reply to the missing annotation %s", a.Parent)
		}
		reply["IRT"] = ref
	}
	return nil
}
