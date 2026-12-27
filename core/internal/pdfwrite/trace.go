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

// tracer follows references from pages to what they show. Pages often share a list of resources, so with secret set it
// tells those a page uses from those that it only lists.
type tracer struct {
	*file
	stop   map[int]bool // objects not to go into, like other pages
	seen   map[int]bool
	secret map[int]bool // what redacted pages can show, nil to follow everything
	// writer removes the secrets that aren't used from the lists. Without it they are only not followed.
	writer *writer
	todo   []types.IndirectRef
	left   int64 // bytes to unpack
}

func (f *file) tracer(stop, secret map[int]bool) *tracer {
	return &tracer{file: f, stop: stop, secret: secret, seen: map[int]bool{}, left: unpackedInAll}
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
	if t.secret == nil || d["Resources"] == nil {
		return t.note(d)
	}
	content := func() ([]byte, error) { return t.unpacked(o) }
	if _, ok := o.(types.StreamDict); !ok {
		if d["Subtype"] != types.Name("Type3") {
			return t.note(d)
		}
		content = func() ([]byte, error) { return t.shapes(d) }
	}
	_, err := t.resources(d, ref, content)
	return errors.Join(err, t.values(d, "Resources"))
}

// page follows what stays of a page. annots are the entries that do.
func (t *tracer) page(ref types.IndirectRef, annots types.Array) error {
	page, err := t.DereferenceDict(ref)
	if err != nil {
		return err
	}
	owner := page
	if page["Resources"] == nil {
		inherited, err := t.inherited(page, "Resources")
		if err != nil {
			return err
		}
		owner = types.Dict{"Resources": inherited}
	}
	content := func() ([]byte, error) {
		// The look of an annotation without resources uses those of its page.
		return t.joined(append(types.Array{page["Contents"]}, t.looks(annots)...))
	}
	pruned, err := t.resources(owner, ref, content)
	if err != nil {
		return err
	}
	if pruned {
		page["Resources"] = owner["Resources"]
	}
	if err := t.values(page, "Resources", "Annots"); err != nil {
		return err
	}
	return t.from(annots)
}

// showing are the kinds of resources that can have something to see or to read in them.
var showing = []string{"XObject", "Pattern", "Shading", "ExtGState", "Font", "Properties"}

type listed struct{ kind, name string }

// resources follows those of owner, which is the object ref. pruned says that owner has a new list.
func (t *tracer) resources(owner types.Dict, ref types.IndirectRef, content func() ([]byte, error)) (pruned bool, err error) {
	all, err := t.DereferenceDict(owner["Resources"])
	if err != nil {
		return false, err
	}
	kinds := map[string]types.Dict{}
	unused := map[listed]types.Object{}
	var open []types.Object // forms that use the resources of whoever shows them
	for kind, value := range all {
		o, err := t.Dereference(value)
		if err != nil {
			return false, err
		}
		names, ok := o.(types.Dict)
		if !ok || !slices.Contains(showing, kind) {
			if err := t.note(value); err != nil {
				return false, err
			}
			continue
		}
		kinds[kind] = names
		shared := t.isSecret(owner["Resources"]) || t.isSecret(value)
		for name, entry := range names {
			suspect, err := t.suspect(kind, entry, shared)
			switch {
			case err != nil:
				return false, err
			case suspect:
				unused[listed{kind, name}] = entry
				continue
			case kind == "XObject":
				open = append(open, entry)
			}
			if err := t.note(entry); err != nil {
				return false, err
			}
		}
	}
	if len(unused) == 0 {
		return false, nil
	}
	text, err := content()
	if err != nil {
		return false, fmt.Errorf("a page shares resources with a redacted one, but can't be read: %w", err)
	}
	used := map[string]bool{}
	addNames(used, text)
	for {
		for _, entry := range open {
			o, err := t.Dereference(entry)
			if err != nil {
				return false, err
			}
			if form, ok := o.(types.StreamDict); ok && form.Dict["Resources"] == nil && form.Dict["Subtype"] == types.Name("Form") {
				inner, err := t.unpacked(form)
				if err != nil {
					return false, err
				}
				addNames(used, inner)
			}
		}
		open = nil
		for at, entry := range unused {
			if used[at.name] {
				delete(unused, at)
				open = append(open, entry)
				if err := t.note(entry); err != nil {
					return false, err
				}
			}
		}
		if len(open) == 0 {
			break
		}
	}
	if len(unused) == 0 || t.writer == nil {
		return false, nil
	}
	left := maps.Clone(all)
	for kind, names := range kinds {
		names = maps.Clone(names)
		maps.DeleteFunc(names, func(name string, _ types.Object) bool { return unused[listed{kind, name}] != nil })
		left[kind] = names
	}
	owner["Resources"] = left
	t.writer.rewrite(ref)
	return true, t.spend(elements(left, 0))
}

func (t *tracer) isSecret(o types.Object) bool {
	ref, ok := o.(types.IndirectRef)
	return ok && t.secret[ref.ObjectNumber.Value()]
}

// suspect says whether an entry has to be known to be used before it may stay.
func (t *tracer) suspect(kind string, entry types.Object, shared bool) (bool, error) {
	_, isRef := entry.(types.IndirectRef)
	if isRef && !t.isSecret(entry) || !isRef && !shared {
		return false, nil
	}
	o, err := t.Dereference(entry)
	if err != nil {
		return false, err
	}
	d := entries(o)
	switch kind {
	case "Font":
		return d["Subtype"] == types.Name("Type3"), nil // others have only letters
	case "ExtGState":
		mask, err := t.Dereference(d["SMask"])
		return entries(mask) != nil, err
	case "Properties":
		return d["Type"] != types.Name("OCG") && d["Type"] != types.Name("OCMD"), nil
	}
	return d != nil, nil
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
