package pdfwrite

import (
	"crypto/sha256"
	"fmt"
	"maps"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// tagReader looks at all elements of a tagged file, wherever they are written. It doesn't follow the tree from its root,
// since an element that nothing leads to is in the file as well.
type tagReader struct {
	*file
	pages map[int]int          // the places of the pages by object number
	known map[int]map[int]bool // the pages with content of an element, by object number
}

func (f *file) tagReader() *tagReader {
	t := &tagReader{file: f, pages: map[int]int{}, known: map[int]map[int]bool{}}
	for page, ref := range f.pages {
		t.pages[ref.ObjectNumber.Value()] = page
	}
	return t
}

// isElement also finds one that lacks something. An action has a kind too, but none of the others.
func isElement(d types.Dict) bool {
	return d["S"] != nil && (d["Type"] == types.Name("StructElem") || d["P"] != nil || d["K"] != nil || d["Pg"] != nil)
}

// each calls do with every element and the pages that it has content on.
func (t *tagReader) each(do func(d types.Dict, pages map[int]bool) error) error {
	var look func(o types.Object, depth int) error
	look = func(o types.Object, depth int) error {
		if err := t.spend(1); err != nil || depth > maxDepth {
			return err
		}
		switch o := o.(type) {
		case types.Array:
			for _, entry := range o {
				if err := look(entry, depth+1); err != nil {
					return err
				}
			}
		case types.Dict:
			if isElement(o) {
				pages := map[int]bool{}
				if err := t.content(o, nil, pages, 0); err != nil {
					return err
				}
				if err := do(o, pages); err != nil {
					return err
				}
			}
			for _, entry := range o {
				if err := look(entry, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, entry := range t.Table {
		if entry == nil || entry.Free {
			continue
		}
		if err := look(entry.Object, 0); err != nil {
			return err
		}
	}
	return nil
}

// content adds the pages of what is below an element. page is the one that the element above names.
func (t *tagReader) content(o, page types.Object, into map[int]bool, depth int) error {
	if err := t.spend(1); err != nil || depth > maxTags {
		return err
	}
	number := 0
	if ref, ok := o.(types.IndirectRef); ok {
		number = ref.ObjectNumber.Value()
		if pages, ok := t.known[number]; ok {
			maps.Copy(into, pages)
			return nil
		}
		t.known[number] = map[int]bool{} // an element can be below itself
	}
	found, err := t.Dereference(o)
	if err != nil {
		return err
	}
	on := func(o types.Object, into map[int]bool) {
		if ref, ok := o.(types.IndirectRef); ok {
			if place, ok := t.pages[ref.ObjectNumber.Value()]; ok {
				into[place] = true
			}
		}
	}
	switch found := found.(type) {
	case types.Integer:
		on(page, into)
	case types.Array:
		for _, entry := range found {
			if err := t.content(entry, page, into, depth+1); err != nil {
				return err
			}
		}
	case types.Dict:
		own := map[int]bool{}
		on(found["Pg"], own)
		if found["Pg"] == nil {
			found = found.Clone().(types.Dict)
			found["Pg"] = page
		}
		if isContent(found) {
			on(found["Pg"], own)
		} else if err := t.content(found["K"], found["Pg"], own, depth+1); err != nil {
			return err
		}
		if number > 0 {
			t.known[number] = own
		}
		maps.Copy(into, own)
	}
	return nil
}

// texts adds a mark of every text that an element has itself.
func (t *tagReader) texts(d types.Dict, into prints) error {
	var look func(o types.Object, depth int) error
	look = func(o types.Object, depth int) error {
		found, err := t.Dereference(o)
		if err != nil || depth > maxDepth {
			return err
		}
		if err := t.spend(1); err != nil {
			return err
		}
		switch found := found.(type) {
		case types.StringLiteral, types.HexLiteral:
			if text, ok := unescaped(found); ok && text != "" {
				into[sha256.Sum256([]byte(text))] = true
			}
		case types.Array:
			for _, entry := range found {
				if err := look(entry, depth+1); err != nil {
					return err
				}
			}
		case types.Dict:
			for _, entry := range found {
				if err := look(entry, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, key := range []string{"ActualText", "Alt", "E", "T", "ID", "A"} {
		if err := look(d[key], 0); err != nil {
			return err
		}
	}
	return nil
}

// tagsOf sorts the texts of elements into those with content on one of the pages, or on none that is known, and others.
func (f *file) tagsOf(struck func(page int) bool, gone, other prints) error {
	t := f.tagReader()
	return t.each(func(d types.Dict, pages map[int]bool) error {
		into := other
		if len(pages) == 0 {
			into = gone
		}
		for page := range pages {
			if struck(page) {
				into = gone
			}
		}
		return t.texts(d, into)
	})
}

// tagsLeft fails when an element of the result has one of these texts.
func (f *file) tagsLeft(gone prints) error {
	t := f.tagReader()
	return t.each(func(d types.Dict, _ map[int]bool) error {
		found := prints{}
		if err := t.texts(d, found); err != nil {
			return err
		}
		for print := range found {
			if gone[print] {
				return fmt.Errorf("%w: the text of a tag", ErrLeftover)
			}
		}
		return nil
	})
}
