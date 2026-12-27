package pdfwrite

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

const (
	unpackedStream = 64 << 20
	unpackedInAll  = 1 << 30
)

// tracer follows references from pages to what they show.
type tracer struct {
	*file
	stop map[int]bool // objects not to go into, like other pages
	seen map[int]bool
	// used says to leave out what a page only lists, since pages often share a list of resources. What can't be read counts
	// as not used.
	used bool
	todo []types.IndirectRef
	left int64 // bytes to unpack
}

func (f *file) tracer(stop map[int]bool, used bool) *tracer {
	return &tracer{file: f, stop: stop, used: used, seen: map[int]bool{}, left: unpackedInAll}
}

// from follows o, all that it refers to, and so on.
func (t *tracer) from(objects ...types.Object) error {
	for _, o := range objects {
		if err := t.note(o); err != nil {
			return err
		}
	}
	for len(t.todo) > 0 {
		ref := t.todo[len(t.todo)-1]
		t.todo = t.todo[:len(t.todo)-1]
		o, err := t.Dereference(ref)
		if err != nil {
			return err
		}
		d := entries(o)
		if d == nil {
			err = t.note(o)
		} else {
			err = t.object(ref, d, o)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// note keeps the references in o for later.
func (t *tracer) note(o types.Object) error {
	if err := t.spend(1); err != nil {
		return err
	}
	switch o := o.(type) {
	case types.IndirectRef:
		number := o.ObjectNumber.Value()
		if !t.seen[number] && !t.stop[number] {
			t.seen[number] = true
			t.todo = append(t.todo, o)
		}
	case types.Array:
		for _, entry := range o {
			if err := t.note(entry); err != nil {
				return err
			}
		}
	case types.Dict:
		return t.values(o)
	case types.StreamDict:
		return t.note(o.Dict)
	}
	return nil
}

func (t *tracer) values(d types.Dict, except ...string) error {
	if kind := d["Subtype"]; kind == types.Name("Widget") || kind == types.Name("Popup") {
		except = append(except, "Parent") // which leads to all other places of a field
	}
	for key, value := range d {
		if !slices.Contains(except, key) {
			if err := t.note(value); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *tracer) object(ref types.IndirectRef, d types.Dict, o types.Object) error {
	if !t.used || d["Resources"] == nil {
		return t.note(d)
	}
	content := func() ([]byte, error) { return t.unpacked(o) }
	if _, ok := o.(types.StreamDict); !ok {
		if d["Subtype"] != types.Name("Type3") {
			return t.note(d)
		}
		content = func() ([]byte, error) { return t.shapes(d) }
	}
	return errors.Join(t.resources(d["Resources"], content), t.values(d, "Resources"))
}

// page follows what stays of a page. annots are the entries that do.
func (t *tracer) page(ref types.IndirectRef, annots types.Array) error {
	page, err := t.DereferenceDict(ref)
	if err != nil {
		return err
	}
	resources, err := t.inherited(page, "Resources")
	if err != nil {
		return err
	}
	content := func() ([]byte, error) {
		// The look of an annotation without resources uses those of its page.
		return t.joined(append(types.Array{page["Contents"]}, t.looks(annots)...))
	}
	if err := errors.Join(t.resources(resources, content), t.values(page, "Resources", "Annots")); err != nil {
		return err
	}
	return t.from(annots)
}

// resources follows those that the content names.
func (t *tracer) resources(list types.Object, content func() ([]byte, error)) error {
	all, err := t.DereferenceDict(list)
	if err != nil {
		return err
	}
	unused := map[string][]types.Object{}
	for _, value := range all {
		names, err := lenient[types.Dict](t.file, value)
		if err != nil {
			return err
		}
		for name, entry := range names {
			unused[name] = append(unused[name], entry)
		}
	}
	if len(unused) == 0 {
		return nil
	}
	text, err := content()
	if err != nil {
		return t.ctx.Err()
	}
	used := map[string]bool{"DefaultGray": true, "DefaultRGB": true, "DefaultCMYK": true}
	addNames(used, text)
	for {
		var forms []types.Object // which can use the resources of whoever shows them
		for name, entries := range unused {
			if used[name] {
				delete(unused, name)
				forms = append(forms, entries...)
			}
		}
		if len(forms) == 0 {
			return nil
		}
		for _, entry := range forms {
			if err := t.note(entry); err != nil {
				return err
			}
			o, err := t.Dereference(entry)
			if err != nil {
				return err
			}
			if form, ok := o.(types.StreamDict); ok && form.Dict["Resources"] == nil && form.Dict["Subtype"] == types.Name("Form") {
				if inner, err := t.unpacked(form); err == nil {
					addNames(used, inner)
				}
			}
		}
	}
}

func (t *tracer) unpacked(o types.Object) ([]byte, error) {
	stream, ok := o.(types.StreamDict)
	if !ok {
		return nil, nil
	}
	if err := stream.DecodeWithLimit(min(unpackedStream, t.left)); err != nil {
		return nil, err
	}
	if t.left -= int64(len(stream.Content)); t.left <= 0 {
		return nil, fmt.Errorf("%w: its streams are too long", ErrTooLarge)
	}
	return stream.Content, t.ctx.Err()
}

// joined unpacks streams and lists of them.
func (t *tracer) joined(list types.Array) ([]byte, error) {
	var all []byte
	for _, o := range list {
		o, err := t.Dereference(o)
		if err != nil {
			return nil, err
		}
		inner, isList := o.(types.Array)
		if !isList {
			inner = types.Array{o}
		}
		for _, part := range inner {
			if part, err = t.Dereference(part); err != nil {
				return nil, err
			}
			content, err := t.unpacked(part)
			if err != nil {
				return nil, err
			}
			all = append(append(all, content...), '\n')
		}
	}
	return all, nil
}

func (t *tracer) shapes(font types.Dict) ([]byte, error) {
	glyphs, err := t.DereferenceDict(font["CharProcs"])
	if err != nil {
		return nil, err
	}
	return t.joined(slices.Collect(maps.Values(glyphs)))
}

// looks returns the pictures of annotations that have no resources of their own.
func (t *tracer) looks(annots types.Array) (list types.Array) {
	add := func(o types.Object) bool {
		o, _ = t.Dereference(o)
		stream, ok := o.(types.StreamDict)
		if ok && stream.Dict["Resources"] == nil {
			list = append(list, stream)
		}
		return ok
	}
	for _, o := range annots {
		annot, _ := t.annotation(o)
		states, _ := t.DereferenceDict(annot["AP"])
		for _, state := range states {
			if !add(state) {
				each, _ := t.DereferenceDict(state)
				for _, look := range each {
					add(look)
				}
			}
		}
	}
	return list
}

// addNames finds every name in a content stream, also where it is only part of a text.
func addNames(names map[string]bool, content []byte) {
	for {
		at := bytes.IndexByte(content, '/')
		if at < 0 {
			return
		}
		content = content[at+1:]
		end := bytes.IndexAny(content, delimiters)
		if end < 0 {
			end = len(content)
		}
		name := string(content[:end])
		if strings.Contains(name, "#") {
			if decoded, err := types.DecodeName(name); err == nil {
				name = decoded
			}
		}
		names[name] = true
		content = content[end:]
	}
}
