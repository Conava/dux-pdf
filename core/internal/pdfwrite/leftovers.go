package pdfwrite

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

// ErrLeftover has no text from the file.
var ErrLeftover = errors.New("something of a redacted page is left")

// Original is a file that pages of a result come from, in the form that Prepare got it.
type Original struct {
	File     *io.SectionReader
	Password string
	Fields   []doc.Settled // as in Preparation
}

// Traced is a page of the result: which original it comes from, its place there, and how it was redacted, if it was.
type Traced struct {
	File, Index int
	Redaction   *Redaction
}

// Leftovers reads a finished file and fails with ErrLeftover when it still has something of what redacted pages showed.
// The first original is the document itself, whose attachments stay. result has to be the whole file as it is written
// to disk.
func Leftovers(ctx context.Context, originals []Original, result *io.SectionReader, password string, pages []Traced) error {
	_, err := alone(ctx, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, leftovers(ctx, originals, result, password, pages)
	})
	return err
}

func leftovers(ctx context.Context, originals []Original, result *io.SectionReader, password string, pages []Traced) error {
	allowed, content, annots := prints{}, prints{}, prints{}
	kept := map[*Content]prints{}
	placements := make([]placed, len(originals))
	for i, original := range originals {
		f, err := read(ctx, original.File, original.Password, model.LISTINFO)
		if err != nil {
			return fmt.Errorf("read the original: %w", err)
		}
		if len(original.Fields) > 0 {
			form, err := f.form()
			if err != nil {
				return fmt.Errorf("read the original: %w", err)
			}
			settled, err := form.settled(original.Fields)
			if err != nil {
				return fmt.Errorf("read the original: %w", err)
			}
			placements[i] = placed{form, settled}
		}
		if err := f.fingerprints(i, pages, placements[i], allowed, content, annots, kept); err != nil {
			return fmt.Errorf("read the original: %w", err)
		}
	}
	for print := range allowed {
		delete(content, print)
		delete(annots, print)
	}
	if err := singleRevision(ctx, result); err != nil {
		return err
	}
	f, err := read(ctx, result, password, model.LISTINFO)
	if err != nil {
		return fmt.Errorf("read the result: %w", err)
	}
	if len(f.pages) != len(pages) {
		return fmt.Errorf("the result has %d pages instead of %d", len(f.pages), len(pages))
	}
	if err := f.nothingBetween(); err != nil {
		return err
	}
	if err := f.noneOf(content, annots); err != nil {
		return err
	}
	for i, page := range pages {
		if page.File < 0 || page.File >= len(originals) {
			return fmt.Errorf("page %d comes from nowhere", i+1)
		}
		if page.Redaction != nil {
			if err := f.showsOnly(i, page.Redaction, kept[page.Redaction.Content]); err != nil {
				return fmt.Errorf("page %d: %w", i+1, err)
			}
		}
	}
	return errors.Join(f.forgotten(placements, pages), f.noCopies(pages))
}

// prints are fingerprints of streams, packed and unpacked, and of annotations and fields.
type prints map[[sha256.Size]byte]bool

// kept gets what a page may still use of the file.
func (f *file) fingerprints(number int, pages []Traced, form placed, allowed, content, annots prints, kept map[*Content]prints) error {
	redactions, plain := map[int]Redaction{}, map[int]bool{}
	for _, page := range pages {
		switch {
		case page.File != number:
		case page.Index < 0 || page.Index >= len(f.pages):
			return fmt.Errorf("no page %d", page.Index+1)
		case page.Redaction == nil:
			plain[page.Index] = true
		default:
			r := *page.Redaction
			if other, twice := redactions[page.Index]; twice {
				// What is gone from only one copy of the page is still on the other.
				r.Annots = slices.DeleteFunc(slices.Clone(r.Annots), func(i int) bool { return !slices.Contains(other.Annots, i) })
			}
			redactions[page.Index] = r
		}
	}
	// What the document shows at another place anyway isn't left over.
	maps.DeleteFunc(redactions, func(page int, _ Redaction) bool { return plain[page] })
	s, err := f.secrets(redactions, func(page int) bool { return plain[page] })
	if err != nil {
		return err
	}
	stop := maps.Clone(s.nodes)
	maps.Copy(stop, s.annots)
	p := f.printer()
	if len(form.settled) > 0 {
		if err := p.ofValues(form.formReader, form.settled, annots, content, allowed, stop); err != nil {
			return err
		}
	}
	secret := maps.Clone(s.content)
	maps.Copy(secret, s.looks)
	staying := f.tracer(stop, secret)
	for page, ref := range f.pages {
		_, list, err := f.annots(page)
		if err != nil {
			return err
		}
		_, redacted := redactions[page]
		switch {
		case plain[page]:
			err = staying.page(ref, list)
		case redacted:
			var left types.Array
			for i, o := range list {
				if !s.leaves[page][i] {
					left = append(left, o)
				}
			}
			err = staying.from(left)
		}
		if err != nil {
			return err
		}
	}
	if number == 0 {
		list, err := f.keptInCatalog()
		if err != nil {
			return err
		}
		if err := staying.from(list...); err != nil {
			return err
		}
	}
	for _, page := range pages {
		if page.File != number || page.Redaction == nil || page.Redaction.Content == nil {
			continue
		}
		used, uses := page.Redaction.Content, f.tracer(stop, secret)
		if err := uses.from(used.kept...); err != nil {
			return err
		}
		kept[used] = prints{}
		for number := range uses.seen {
			if err := p.stream(number, kept[used]); err != nil {
				return err
			}
		}
		maps.Copy(staying.seen, uses.seen)
	}
	for _, part := range []struct {
		objects map[int]bool
		into    prints
	}{{staying.seen, allowed}, {s.content, content}, {s.looks, annots}} {
		for number := range part.objects {
			if err := p.stream(number, part.into); err != nil {
				return err
			}
		}
	}
	for number := range staying.seen {
		if err := p.dict(*types.NewIndirectRef(number, 0), allowed); err != nil {
			return err
		}
	}
	// An annotation can stand in the list itself.
	for page := range redactions {
		_, list, err := f.annots(page)
		if err != nil {
			return err
		}
		for i, o := range list {
			if s.leaves[page][i] {
				if err := p.dict(o, annots); err != nil {
					return err
				}
			}
		}
	}
	gone, err := f.fieldsWithout(s.annots)
	if err != nil {
		return err
	}
	for number := range gone {
		if err := p.dict(*types.NewIndirectRef(number, 0), annots); err != nil {
			return err
		}
	}
	return nil
}

func (f *file) keptInCatalog() (list []types.Object, err error) {
	catalog, err := f.Catalog()
	if err != nil {
		return nil, err
	}
	// Pages are looked at one by one.
	apart := []string{"Pages", "Names", "AcroForm", "StructTreeRoot", "Outlines", "Threads"}
	for key, value := range catalog {
		if slices.Contains(keptOfCatalog, key) && !slices.Contains(apart, key) {
			list = append(list, value)
		}
	}
	names, err := f.DereferenceDict(catalog["Names"])
	if err != nil {
		return nil, err
	}
	for key, value := range names {
		if slices.Contains(keptOfNames, key) {
			list = append(list, value)
		}
	}
	form, err := f.DereferenceDict(catalog["AcroForm"])
	if err != nil {
		return nil, err
	}
	resources, err := f.DereferenceDict(form["DR"])
	if err != nil {
		return nil, err
	}
	fonts, err := f.letters(resources["Font"])
	return append(list, fonts, resources["Encoding"]), err
}

// fieldsWithout returns the annotations with the fields above them that have no other place.
func (f *file) fieldsWithout(annots map[int]bool) (map[int]bool, error) {
	gone := maps.Clone(annots)
	for number := range annots {
		for range maxDepth {
			d, err := f.annotation(*types.NewIndirectRef(number, 0))
			if err != nil {
				return nil, err
			}
			parent, ok := d["Parent"].(types.IndirectRef)
			if kind := d["Subtype"]; !ok || kind != nil && kind != types.Name("Widget") || gone[parent.ObjectNumber.Value()] {
				break
			}
			above, err := f.DereferenceDict(parent)
			if err != nil {
				return nil, err
			}
			kids, err := f.DereferenceArray(above["Kids"])
			if err != nil {
				return nil, err
			}
			if err := f.spend(len(kids)); err != nil {
				return nil, err
			}
			if slices.ContainsFunc(kids, func(o types.Object) bool {
				ref, ok := o.(types.IndirectRef)
				return !ok || !gone[ref.ObjectNumber.Value()]
			}) {
				break
			}
			number = parent.ObjectNumber.Value()
			gone[number] = true
		}
	}
	return gone, nil
}

type printer struct {
	*file
	left, pictures int64 // bytes to unpack, pictures apart
}

func (f *file) printer() *printer {
	return &printer{file: f, left: unpackedInAll, pictures: unpackedInAll / 2}
}

// stream adds what tells the stream from others, packed and unpacked, since a writer may pack it anew.
func (p *printer) stream(number int, into prints) error {
	o, err := p.Dereference(*types.NewIndirectRef(number, 0))
	if err != nil {
		return err
	}
	stream, ok := o.(types.StreamDict)
	if !ok {
		return nil
	}
	packed, unpacked, err := p.data(stream)
	if err != nil {
		return err
	}
	for _, data := range [][]byte{packed, unpacked} {
		// Next to nothing is the same in many files.
		if len(bytes.TrimSpace(data)) > 0 {
			into[sha256.Sum256(data)] = true
		}
	}
	return nil
}

func (p *printer) data(stream types.StreamDict) (packed, unpacked []byte, err error) {
	if err := p.ctx.Err(); err != nil {
		return nil, nil, err
	}
	left := &p.left
	if packing := stream.FilterPipeline; stream.Dict["Subtype"] == types.Name("Image") && len(packing) > 0 {
		// Nobody packs a picture anew, and unpacking many fax pages takes most of a minute.
		if left = &p.pictures; *left == 0 || packing[len(packing)-1].Name == filter.CCITTFax {
			return stream.Raw, nil, nil
		}
	}
	// What can't be unpacked is copied as it is.
	if err := stream.DecodeWithLimit(min(unpackedStream, *left)); err != nil {
		return stream.Raw, nil, nil
	}
	*left -= min(int64(len(stream.Content)), *left)
	if p.left == 0 {
		return nil, nil, fmt.Errorf("%w: its streams are too long to check", ErrTooLarge)
	}
	return stream.Raw, stream.Content, nil
}

// dict adds what an annotation or field says itself, without what it refers to.
func (p *printer) dict(o types.Object, into prints) error {
	print, ok, err := p.of(o)
	if ok {
		into[print] = true
	}
	return err
}

func (p *printer) of(o types.Object) (print [sha256.Size]byte, ok bool, err error) {
	o, err = p.Dereference(o)
	if err != nil {
		return print, false, err
	}
	d, isDict := o.(types.Dict)
	if !isDict || d["Subtype"] == nil && d["FT"] == nil && d["T"] == nil && d["V"] == nil {
		return print, false, nil
	}
	if err := p.spend(elements(d, 0)); err != nil {
		return print, false, err
	}
	var b strings.Builder
	write(&b, d, 0)
	return sha256.Sum256([]byte(b.String())), true, nil
}

// write gives equal objects the same text, however their strings and numbers are written. References are only counted.
func write(b *strings.Builder, o types.Object, depth int) {
	if depth > maxDepth {
		return
	}
	number := func(n float64) { b.WriteString(rounded(n, 2) + " ") }
	switch o := o.(type) {
	case types.Dict:
		b.WriteString("<<")
		for _, key := range slices.Sorted(maps.Keys(o)) {
			b.WriteString("/" + key + " ")
			write(b, o[key], depth+1)
		}
		b.WriteString(">>")
	case types.Array:
		b.WriteString("[")
		for _, entry := range o {
			write(b, entry, depth+1)
		}
		b.WriteString("]")
	case types.IndirectRef:
		b.WriteString("R ")
	case types.Integer:
		number(float64(o))
	case types.Float:
		if n := float64(o); !math.IsNaN(n) && !math.IsInf(n, 0) {
			number(n)
		}
	case types.StringLiteral, types.HexLiteral:
		raw, _ := unescaped(o)
		fmt.Fprintf(b, "<%x>", raw)
	case nil:
	default:
		b.WriteString(o.PDFString() + " ")
	}
}

// singleRevision fails when a file was added to, because then it can still have what was there before.
func singleRevision(ctx context.Context, data *io.SectionReader) error {
	last, err := startOf(data)
	if err != nil {
		return err
	}
	reader := table{dictionary: maxDictionary}
	if err := reader.section(&metered{source: data, ctx: ctx, left: fewRead + 8*data.Size()}, &last); err != nil {
		return err
	}
	if last.entries["Prev"] != nil || last.entries["XRefStm"] != nil {
		return fmt.Errorf("%w: the file has an earlier form of itself", ErrLeftover)
	}
	if slices.ContainsFunc(last.keys, func(key string) bool {
		return !slices.Contains(keptOfTrailer, key) && string(last.entries[key]) != "null"
	}) {
		return fmt.Errorf("%w: an entry of the trailer", ErrLeftover)
	}
	return nil
}

// nothingBetween fails when the file has objects that its table doesn't list. No reader shows them, but they can be
// found.
func (f *file) nothingBetween() error {
	start, err := startOf(f.data)
	if err != nil {
		return err
	}
	table := start.header + start.offset
	places := []int64{table}
	for _, entry := range f.Table {
		if entry == nil || entry.Free {
			continue
		}
		if entry.Compressed {
			return fmt.Errorf("%w: objects are packed together, which PDFium doesn't do", ErrLeftover)
		}
		if entry.Offset != nil && *entry.Offset > 0 {
			places = append(places, start.header+*entry.Offset)
		}
	}
	slices.Sort(places)
	places = slices.Compact(places)
	const header = 64
	if places[0] > header || places[len(places)-1] != table {
		return fmt.Errorf("%w: there is something outside of the objects", ErrLeftover)
	}
	for i, at := range places[:len(places)-1] {
		if err := f.ctx.Err(); err != nil {
			return err
		}
		rest, err := f.behind(at, places[i+1])
		if err != nil {
			return err
		}
		if bytes.Count(rest, []byte("endobj")) != 1 || !bytes.HasSuffix(bytes.TrimSpace(rest), []byte("endobj")) {
			return fmt.Errorf("%w: there is something between two objects", ErrLeftover)
		}
	}
	return nil
}

// behind returns the text of the object at a place up to the next one, of a stream only what follows its data.
func (f *file) behind(at, next int64) ([]byte, error) {
	object := trailer{offset: at}
	if _, err := object.load(io.NewSectionReader(f.data, 0, next), next-at); err == nil {
		if from, err := object.streamStart(f.data); err == nil && from < next {
			length, err := strconv.ParseInt(string(object.entries["Length"]), 10, 64)
			if err != nil || length < 0 || length > next-from {
				return nil, errors.New("a stream of the result has no usable length")
			}
			return part(f.data, from+length, next-from-length)
		}
	}
	return part(f.data, at, next-at)
}

// noneOf looks at every object of the file, also at those that nothing refers to.
func (f *file) noneOf(content, annots prints) error {
	// Looks of annotations are often the same, like the icon of a comment, so those of the ones that are here may be.
	shown := f.tracer(map[int]bool{}, nil)
	p := f.printer()
	for page := range f.pages {
		_, list, err := f.annots(page)
		if err != nil {
			return err
		}
		for _, o := range list {
			annot, err := f.annotation(o)
			if err != nil {
				return err
			}
			if err := errors.Join(shown.from(annot["AP"]), p.said(o, annots)); err != nil {
				return err
			}
		}
	}
	for number, entry := range f.Table {
		if entry == nil || entry.Free {
			continue
		}
		found := prints{}
		if err := p.stream(number, found); err != nil {
			return err
		}
		for print := range found {
			if content[print] || annots[print] && !shown.seen[number] {
				return fmt.Errorf("%w: a part of its content", ErrLeftover)
			}
		}
		if err := p.said(*types.NewIndirectRef(number, 0), annots); err != nil {
			return err
		}
	}
	return nil
}

func (p *printer) said(o types.Object, annots prints) error {
	print, ok, err := p.of(o)
	if ok && annots[print] {
		return fmt.Errorf("%w: an annotation or a field", ErrLeftover)
	}
	return err
}

// showsOnly compares all that a page can show with what it was given, and with what it kept.
func (f *file) showsOnly(page int, r *Redaction, kept prints) error {
	d, _, err := f.annots(page)
	if err != nil {
		return err
	}
	if only(maps.Clone(d), append([]string{"Contents", "Resources"}, keptOfPage...)) {
		return fmt.Errorf("%w: an entry of the page", ErrLeftover)
	}
	resources, err := f.DereferenceDict(d["Resources"])
	if err != nil {
		return err
	}
	if r.Picture != nil && only(maps.Clone(resources), []string{"XObject", "Font", "ProcSet"}) {
		return fmt.Errorf("%w: a resource of the page", ErrLeftover)
	}
	seen := f.tracer(nil, nil)
	if err := seen.from(d["Contents"], resources); err != nil {
		return err
	}
	expected := r.shows()
	p := f.printer()
	for number := range seen.seen {
		o, err := f.Dereference(*types.NewIndirectRef(number, 0))
		if err != nil {
			return err
		}
		stream, ok := o.(types.StreamDict)
		if !ok {
			continue
		}
		packed, unpacked, err := p.data(stream)
		if err != nil {
			return err
		}
		at := slices.IndexFunc(expected, func(data []byte) bool { return bytes.Equal(data, packed) || bytes.Equal(data, unpacked) })
		if at < 0 {
			if kept[sha256.Sum256(packed)] || kept[sha256.Sum256(unpacked)] || len(bytes.TrimSpace(packed)) == 0 {
				continue
			}
			return fmt.Errorf("%w: another content", ErrLeftover)
		}
		expected = slices.Delete(expected, at, at+1)
	}
	if len(expected) > 0 {
		return errors.New("the page doesn't show what it should")
	}
	return nil
}

// shows returns all streams that were made for the page.
func (r *Redaction) shows() [][]byte {
	if r.Content != nil {
		made := [][]byte{r.Content.stripped.Content}
		for _, stream := range r.Content.stripped.New {
			made = append(made, stream.Data)
		}
		return made
	}
	want := newDrawing(r.Picture)
	made := [][]byte{want.content, want.image.Raw}
	if want.text.codes > 0 {
		made = append(made, want.text.toUnicode, want.text.toGlyph(), glyphless())
	}
	return made
}

// noCopies tries to remove again what Prepare removes, and fails when there is any.
func (f *file) noCopies(pages []Traced) error {
	for _, entry := range f.Table {
		if entry == nil || entry.Free {
			continue
		}
		if stream, ok := isMetadata(entry.Object); ok && len(stream.Raw) > 0 {
			return fmt.Errorf("%w: a description", ErrLeftover)
		}
	}
	redacted, shown := map[int]bool{}, map[int]bool{}
	w := &writer{file: f}
	p := pruner{writer: w, pages: map[int]bool{}, shown: shown, secrets: &secrets{all: true, pages: redacted}}
	for page, ref := range f.pages {
		p.pages[ref.ObjectNumber.Value()] = true
		if pages[page].Redaction != nil {
			redacted[ref.ObjectNumber.Value()] = true
		}
		_, list, err := f.annots(page)
		if err != nil {
			return err
		}
		for _, o := range list {
			if ref, ok := o.(types.IndirectRef); ok {
				shown[ref.ObjectNumber.Value()] = true
			}
		}
	}
	if err := errors.Join(w.withoutCopies(), p.structure()); err != nil {
		return err
	}
	if len(w.Write.ObjNrs) > 0 {
		return fmt.Errorf("%w: a copy for other programs", ErrLeftover)
	}
	return nil
}
