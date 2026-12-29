package pdfwrite

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	removal "github.com/Conava/dux-pdf/core/internal/redact"
)

// Cleaned is a file in which nothing is listed that no page shows.
type Cleaned struct {
	File *io.SectionReader
	// Guessed are pages with a font that programs may read in different ways, so that somebody should look at them.
	Guessed []int
	// Wrote are the parts of fonts and the contents of pages that were made here.
	Wrote Wrote
	// Before is about the file as it was given.
	Before Report
}

// Wrote are streams by their object number, with a fingerprint of the bytes that were written there.
type Wrote map[int][sha256.Size]byte

func (w Wrote) has(number int, data []byte) bool {
	made, ok := w[number]
	return ok && made == sha256.Sum256(data)
}

// Clean takes the finished file of a redacted document, in which PDFium still has to leave out what nothing leads to.
func Clean(ctx context.Context, data *io.SectionReader, password string, encrypted bool) (cleaned Cleaned, err error) {
	return sharing(ctx, shareOf(data.Size()), func(ctx context.Context) (Cleaned, error) {
		w, err := open(ctx, data, password, encrypted)
		if err != nil {
			return Cleaned{}, err
		}
		if cleaned.Before, err = w.report(); err != nil {
			return Cleaned{}, err
		}
		const mixesID = 4 // the last revision whose key depends on it
		if w.EncKey == nil || w.E.R > mixesID {
			// Some programs make the first half from the text, so that it can prove a guess.
			w.ID = types.Array{newFileID(), newFileID()}
		}
		if err := errors.Join(w.formFonts(), w.renew(&cleaned)); err != nil {
			return Cleaned{}, err
		}
		if _, err := w.keepRules(); err != nil {
			return Cleaned{}, err
		}
		tail, err := w.tail(ctx, data)
		if err != nil {
			return Cleaned{}, err
		}
		cleaned.File = joined(data, tail)
		return cleaned, nil
	})
}

// document is the file as the redact package looks at it.
func (f *file) document() (d removal.Document, err error) {
	d = removal.Document{Size: f.data.Size(), Object: func(ref removal.Ref) (any, error) {
		found, err := f.Dereference(*types.NewIndirectRef(ref.Number, ref.Generation))
		if err != nil {
			return nil, err
		}
		return toRedact(found, 0)
	}}
	for page := range f.pages {
		dict, list, err := f.annots(page)
		if err != nil {
			return d, err
		}
		resources, err := f.inherited(dict, "Resources")
		if err != nil {
			return d, err
		}
		showing := removal.Showing{}
		if showing.Contents, err = toRedact(dict["Contents"], 0); err != nil {
			return d, err
		}
		if showing.Resources, err = toRedact(resources, 0); err != nil {
			return d, err
		}
		looks, err := f.looksOf(list)
		if err != nil {
			return d, err
		}
		for _, look := range looks {
			showing.Looks = append(showing.Looks, removal.Ref{Number: look.ObjectNumber.Value(), Generation: look.GenerationNumber.Value()})
		}
		if showing.Marks, err = f.marksOf(list); err != nil {
			return d, err
		}
		d.Pages = append(d.Pages, showing)
	}
	d.Others, err = f.otherForms(d.Pages)
	return d, err
}

// otherForms returns those that annotations have for something else than their looks, like the icons of buttons.
func (f *file) otherForms(pages []removal.Showing) (list []any, err error) {
	known := map[int]bool{}
	for _, page := range pages {
		for _, look := range page.Looks {
			known[look.(removal.Ref).Number] = true
		}
	}
	stop := maps.Clone(known)
	for _, ref := range f.pages {
		stop[ref.ObjectNumber.Value()] = true
	}
	t := f.tracer(stop, false)
	for page := range f.pages {
		_, annots, err := f.annots(page)
		if err != nil {
			return nil, err
		}
		if err := t.from(annots...); err != nil {
			return nil, err
		}
	}
	for _, number := range slices.Sorted(maps.Keys(t.seen)) {
		o, err := f.Dereference(*types.NewIndirectRef(number, 0))
		if err != nil {
			return nil, err
		}
		if stream, ok := o.(types.StreamDict); ok && stream.Dict["Subtype"] == types.Name("Form") {
			list = append(list, removal.Ref{Number: number})
		}
	}
	return list, nil
}

func (w *writer) renew(cleaned *Cleaned) error {
	d, err := w.document()
	if err != nil {
		return err
	}
	renewed, err := removal.Renew(w.ctx, d)
	if err != nil {
		return err
	}
	cleaned.Guessed, cleaned.Wrote = renewed.Guessed, Wrote{}
	for _, font := range renewed.Stuck {
		log.Infof("a font stays as it is on %d pages: %s", len(font.Pages), font.Reason)
	}
	written := map[*removal.Stream]types.IndirectRef{}
	for _, stream := range renewed.New {
		made, err := streamFrom(stream, written)
		if err != nil {
			return err
		}
		if written[stream], err = w.add(made); err != nil {
			return err
		}
		cleaned.Wrote[written[stream].ObjectNumber.Value()] = sha256.Sum256(made.Raw)
	}
	for ref, value := range renewed.Objects {
		var made types.Object
		if stream, ok := value.(*removal.Stream); ok {
			made, err = streamFrom(stream, written)
		} else {
			made, err = fromRedact(value, written)
		}
		if err != nil {
			return err
		}
		if err := errors.Join(w.spend(elements(made, 0)), w.setApart(made, 0)); err != nil {
			return err
		}
		at := *types.NewIndirectRef(ref.Number, ref.Generation)
		entry, ok := w.FindTableEntryForIndRef(&at)
		if !ok {
			return fmt.Errorf("no object %d", ref.Number)
		}
		entry.Object = made
		w.rewrite(at)
	}
	for page, now := range renewed.Pages {
		dict, err := w.DereferenceDict(w.pages[page])
		if err != nil {
			return err
		}
		resources, err := fromRedact(now.Resources, written)
		if err != nil {
			return err
		}
		if err := w.setApart(resources, 0); err != nil {
			return err
		}
		dict["Resources"] = resources
		if now.Content != nil {
			made, err := w.stream(now.Content, types.Dict{})
			if err != nil {
				return err
			}
			dict["Contents"] = made
			if err := w.wrote(made, cleaned.Wrote); err != nil {
				return err
			}
		}
		w.rewrite(w.pages[page])
	}
	return w.ctx.Err()
}

func (w *writer) wrote(ref types.IndirectRef, into Wrote) error {
	o, err := w.Dereference(ref)
	if stream, ok := o.(types.StreamDict); ok {
		into[ref.ObjectNumber.Value()] = sha256.Sum256(stream.Raw)
	}
	return err
}

// setApart makes the parts of fonts that have to be objects of their own into some.
func (w *writer) setApart(o types.Object, depth int) (err error) {
	if depth > maxDepth {
		return errors.New("a font lies too deep in other objects")
	}
	put := func(o types.Object) (types.Object, error) {
		d, ok := o.(types.Dict)
		if !ok {
			return o, nil
		}
		if err := w.setApart(d, depth+1); err != nil {
			return nil, err
		}
		return w.add(d)
	}
	switch o := o.(type) {
	case types.StreamDict:
		return w.setApart(o.Dict, depth+1)
	case types.Array:
		for _, entry := range o {
			if err := w.setApart(entry, depth+1); err != nil {
				return err
			}
		}
	case types.Dict:
		for _, key := range sortedKeys(o) {
			switch below := o[key].(type) {
			case types.Array:
				if key != "DescendantFonts" {
					continue
				}
				for i := range below {
					if below[i], err = put(below[i]); err != nil {
						return err
					}
				}
			case types.Dict:
				if key != "FontDescriptor" {
					err = w.setApart(below, depth+1)
				} else {
					o[key], err = put(below)
				}
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func streamFrom(stream *removal.Stream, written map[*removal.Stream]types.IndirectRef) (types.StreamDict, error) {
	d, err := fromRedact(stream.Dict, written)
	if err != nil {
		return types.StreamDict{}, err
	}
	length := int64(len(stream.Data))
	made := types.StreamDict{Dict: d.(types.Dict), Raw: stream.Data, StreamLength: &length}
	made.Dict["Length"] = types.Integer(length)
	return made, nil
}

func sortedKeys(d types.Dict) []string { return slices.Sorted(maps.Keys(d)) }

// drawnBy are the entries of an annotation that change how it looks, with or without a form.
var drawnBy = strings.Fields("Subtype Rect F AS C Border BS BE QuadPoints InkList Vertices L LE LL LLE LLO Cap CP CO IC CL RD Sy BM CA ca Q DA Name H MK")

// lineEntries are what the two entries for the look of lines may have.
var lineEntries = map[string][]string{"BS": strings.Fields("Type W S D"), "BE": strings.Fields("S I")}

func (f *file) marksOf(annots types.Array) (removal.Array, error) {
	var marks removal.Array
	for _, o := range annots {
		annot, err := f.annotation(o)
		if err != nil {
			return nil, err
		}
		d := types.Dict{}
		for _, key := range drawnBy {
			if annot[key] != nil {
				d[key] = annot[key]
			}
		}
		for key, known := range lineEntries {
			style, err := lenient[types.Dict](f, d[key])
			if err != nil {
				return nil, err
			}
			if style = style.Clone().(types.Dict); len(style) > 0 {
				only(style, known)
				d[key] = style
			}
		}
		if annot["Subtype"] == types.Name("Widget") {
			delete(d, "MK") // its icons are forms, and its texts are in the look
		}
		mark, err := toRedact(d, 0)
		if err != nil {
			return nil, err
		}
		marks = append(marks, mark)
	}
	return marks, nil
}

// looksOf returns the forms that annotations are drawn with, in all their states.
func (f *file) looksOf(annots types.Array) (list []types.IndirectRef, err error) {
	add := func(o types.Object) (types.Dict, error) {
		found, err := f.Dereference(o)
		if err != nil {
			return nil, err
		}
		ref, ok := o.(types.IndirectRef)
		if _, isStream := found.(types.StreamDict); isStream && ok && !slices.Contains(list, ref) {
			list = append(list, ref)
		}
		states, _ := found.(types.Dict)
		return states, nil
	}
	for _, o := range annots {
		annot, err := f.annotation(o)
		if err != nil {
			return nil, err
		}
		looks, err := f.Dereference(annot["AP"])
		if err != nil {
			return nil, err
		}
		kinds, _ := looks.(types.Dict)
		for _, kind := range sortedKeys(kinds) {
			states, err := add(kinds[kind])
			if err != nil {
				return nil, err
			}
			for _, state := range sortedKeys(states) {
				if _, err := add(states[state]); err != nil {
					return nil, err
				}
			}
		}
	}
	return list, nil
}
