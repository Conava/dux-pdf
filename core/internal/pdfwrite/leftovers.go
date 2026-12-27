package pdfwrite

import (
	"bytes"
	"cmp"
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
	removal "github.com/Conava/dux-pdf/core/internal/redact"
)

// ErrLeftover has no text from the file.
var ErrLeftover = errors.New("something of a redacted page is left")

// Original is a file that pages of a result come from, in the form that Prepare got it.
type Original struct {
	File     *io.SectionReader
	Password string
	Fields   []doc.Settled // as in Preparation
	// Struck are all pages of the file, or of another one with the same bytes, that something was redacted on. The result
	// needn't have them.
	Struck []int
}

// Traced is a page of the result: which original it comes from, its place there, and how it was redacted, if it was.
type Traced struct {
	File, Index int
	Redaction   *Redaction
}

// Leftovers reads a finished file and fails with ErrLeftover when it still has something of what redacted pages showed.
// The first original is the document itself, whose attachments stay. made is what Clean got, wrote what it made itself, and
// result has to be the whole file as it is written to disk.
func Leftovers(ctx context.Context, originals []Original, made, result *io.SectionReader, wrote Wrote, password string, pages []Traced) error {
	size := result.Size() + made.Size()
	for _, original := range originals {
		size += original.File.Size()
	}
	share := shareOf(size + result.Size())
	_, err := sharing(ctx, share, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, leftovers(ctx, originals, made, result, wrote, password, pages, share < allRoom)
	})
	return err
}

// known is what the originals have.
type known struct {
	allowed, content, annots, fonts, tags prints
	kept                                  map[*Content]prints
	placements                            []placed
}

func fromOriginals(ctx context.Context, originals []Original, pages []Traced) (known, error) {
	k := known{prints{}, prints{}, prints{}, prints{}, prints{}, map[*Content]prints{}, make([]placed, len(originals))}
	otherTags := prints{}
	for i, original := range originals {
		if err := k.add(ctx, i, original, pages, otherTags); err != nil {
			return k, fmt.Errorf("read the original: %w", err)
		}
	}
	for print := range otherTags {
		delete(k.tags, print)
	}
	for print := range k.allowed {
		delete(k.content, print)
		delete(k.annots, print)
	}
	return k, nil
}

func (k *known) add(ctx context.Context, i int, original Original, pages []Traced, otherTags prints) error {
	f, err := read(ctx, original.File, original.Password, model.LISTINFO)
	if err != nil {
		return err
	}
	if len(original.Fields) > 0 {
		form, err := f.form()
		if err != nil {
			return err
		}
		settled, err := form.settled(original.Fields)
		if err != nil {
			return err
		}
		k.placements[i] = placed{form, settled}
	}
	if err := f.fingerprints(i, original.Struck, pages, k.placements[i], k.allowed, k.content, k.annots, k.fonts, k.kept); err != nil {
		return err
	}
	plain, struck := map[int]bool{}, map[int]bool{}
	for _, page := range original.Struck {
		struck[page] = true
	}
	for _, page := range pages {
		if page.File == i {
			plain[page.Index] = plain[page.Index] || page.Redaction == nil
			struck[page.Index] = struck[page.Index] || page.Redaction != nil
		}
	}
	return f.tagsOf(func(page int) bool { return struck[page] && !plain[page] }, k.tags, otherTags)
}

// leftovers reads the result twice when there is room, so that two halves of the checks can run beside each other. No
// file of pdfcpu may be used by two of them.
func leftovers(ctx context.Context, originals []Original, made, result *io.SectionReader, wrote Wrote, password string, pages []Traced, beside bool) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var steps []*step
	defer func() {
		stop()
		for _, s := range steps {
			<-s.done
		}
	}()
	run := func(do func() error) *step {
		s := begin(func() error {
			err := do()
			if err != nil && !errors.Is(err, ErrLeftover) {
				stop()
			}
			return err
		})
		if steps = append(steps, s); !beside {
			<-s.done
		}
		return s
	}
	var (
		k             known
		before, after removal.Seen
	)
	// The object numbers stay the same from here to the result.
	wrote = maps.Clone(wrote)
	if wrote == nil {
		wrote = Wrote{}
	}
	first := run(func() (err error) {
		k, err = fromOriginals(ctx, originals, pages)
		return err
	})
	second := run(func() error {
		f, err := readResult(ctx, made, password, pages)
		if err != nil {
			return err
		}
		d, err := f.document()
		if err != nil {
			return err
		}
		if before, err = removal.See(ctx, d, false); err != nil {
			return err
		}
		if first.wait() != nil {
			return ctx.Err()
		}
		return f.onlyShown(pages, len(originals), k.kept, wrote)
	})
	run(func() (err error) {
		if err := singleRevision(ctx, result); err != nil {
			return err
		}
		f, err := readResult(ctx, result, password, pages)
		if err != nil {
			return err
		}
		if err := errors.Join(f.nothingBetween(), f.keepsRules()); err != nil {
			return err
		}
		if after, err = f.shows(); err != nil || first.wait() != nil || second.wait() != nil {
			return cmp.Or(err, ctx.Err())
		}
		return f.showsSame(before, after, k.fonts)
	})
	run(func() error {
		f, err := readResult(ctx, result, password, pages)
		if err != nil {
			return err
		}
		if err := f.noCopies(pages); err != nil || first.wait() != nil || second.wait() != nil {
			return cmp.Or(err, ctx.Err())
		}
		return errors.Join(f.noneOf(k.content, k.annots, wrote), f.tagsLeft(k.tags), f.forgotten(k.placements, pages))
	})
	var failed []error
	for _, s := range steps {
		if err := s.wait(); err != nil && (ctx.Err() == nil || !errors.Is(err, context.Canceled)) {
			failed = append(failed, err)
		}
	}
	if len(failed) == 0 {
		return ctx.Err()
	}
	return errors.Join(failed...)
}

func readResult(ctx context.Context, data *io.SectionReader, password string, pages []Traced) (*file, error) {
	// Two that read the same data must not share its position.
	f, err := read(ctx, io.NewSectionReader(data, 0, data.Size()), password, model.LISTINFO)
	if err != nil {
		return nil, fmt.Errorf("read the result: %w", err)
	}
	if len(f.pages) != len(pages) {
		return nil, fmt.Errorf("the result has %d pages instead of %d", len(f.pages), len(pages))
	}
	return f, nil
}

// onlyShown checks that redacted pages show what they were given and nothing else. It adds the streams of pages that
// became pictures to wrote.
func (f *file) onlyShown(pages []Traced, files int, kept map[*Content]prints, wrote Wrote) error {
	for i, page := range pages {
		if page.File < 0 || page.File >= files {
			return fmt.Errorf("page %d comes from nowhere", i+1)
		}
		if page.Redaction != nil {
			if err := f.showsOnly(i, page.Redaction, kept[page.Redaction.Content], wrote); err != nil {
				return fmt.Errorf("page %d: %w", i+1, err)
			}
		}
	}
	return nil
}

// shows returns what all pages show, and fails when something is listed that none does.
func (f *file) shows() (removal.Seen, error) {
	d, err := f.document()
	if err != nil {
		return removal.Seen{}, err
	}
	seen, err := removal.See(f.ctx, d, true)
	if errors.Is(err, removal.ErrTells) {
		return seen, fmt.Errorf("%w: %w", ErrLeftover, err)
	}
	return seen, err
}

// showsSame compares the pages with how they were before their fonts got new numbers. A font that couldn't get any must
// not be from a redacted page.
func (f *file) showsSame(before, seen removal.Seen, fonts prints) error {
	if !slices.Equal(seen.Pages, before.Pages) {
		return fmt.Errorf("%w: a page shows something else than before its fonts were changed", ErrLeftover)
	}
	p := f.printer()
	for _, font := range seen.Odd {
		found := prints{}
		o, err := fromRedact(font, nil)
		if err != nil {
			return err
		}
		if err := p.font(o, found); err != nil {
			return err
		}
		for print := range found {
			if fonts[print] {
				return fmt.Errorf("%w: a font that can't be changed", ErrLeftover)
			}
		}
	}
	return nil
}

// keepsRules fails when Clean would still remove something, and when an object is there without a reason.
func (f *file) keepsRules() error {
	w := &writer{file: f}
	if err := w.formFonts(); err != nil {
		return err
	}
	r, err := w.keepRules()
	if err != nil {
		return err
	}
	if len(w.Write.ObjNrs) > 0 {
		return fmt.Errorf("%w: an entry that no page needs", ErrLeftover)
	}
	for number, entry := range f.Table {
		if entry == nil || entry.Free || entry.Object == nil || r.reached[number] || f.Encrypt != nil && f.Encrypt.ObjectNumber.Value() == number {
			continue
		}
		if stream, ok := entry.Object.(types.StreamDict); ok && stream.Dict["Type"] == types.Name("XRef") {
			continue
		}
		return fmt.Errorf("%w: an object that nothing leads to", ErrLeftover)
	}
	return nil
}

// prints are fingerprints of streams, packed and unpacked, and of annotations and fields.
type prints map[[sha256.Size]byte]bool

// kept gets what a page may still use of the file, and fonts those that redacted pages used.
func (f *file) fingerprints(number int, struck []int, pages []Traced, form placed, allowed, content, annots, fonts prints, kept map[*Content]prints) error {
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
	for _, page := range struck {
		if page < 0 || page >= len(f.pages) {
			return fmt.Errorf("no page %d", page+1)
		}
		if _, known := redactions[page]; !known {
			// No page of this file shows any of it.
			_, list, err := f.annots(page)
			if err != nil {
				return err
			}
			all := make([]int, len(list))
			for i := range all {
				all[i] = i
			}
			redactions[page] = Redaction{Annots: all}
		}
	}
	if err := f.fontsOf(redactions, fonts); err != nil {
		return err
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
	staying := f.tracer(stop, true)
	for page, ref := range f.pages {
		_, list, err := f.annots(page)
		if err != nil {
			return err
		}
		_, redacted := redactions[page]
		var left types.Array
		switch {
		case plain[page]:
			left = list
			err = staying.page(ref, list)
		case redacted:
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
		// An annotation can stand in the list itself.
		for _, o := range left {
			if _, isObject := o.(types.IndirectRef); !isObject {
				if err := p.dict(o, allowed); err != nil {
					return err
				}
			}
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
		used, uses := page.Redaction.Content, f.tracer(stop, true)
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

// fontsOf adds the fonts that the pages list.
func (f *file) fontsOf(pages map[int]Redaction, into prints) error {
	nodes, err := f.pageTree()
	if err != nil {
		return err
	}
	listed := f.tracer(nodes, false)
	p := f.printer()
	for page := range pages {
		d, list, err := f.annots(page)
		if err != nil {
			return err
		}
		resources, err := f.inherited(d, "Resources")
		if err != nil {
			return err
		}
		direct, err := lenient[types.Dict](f, resources)
		if err != nil {
			return err
		}
		fonts, err := lenient[types.Dict](f, direct["Font"])
		if err != nil {
			return err
		}
		for _, font := range fonts {
			if err := p.font(font, into); err != nil {
				return err
			}
		}
		if err := listed.from(append(types.Array{resources}, list...)...); err != nil {
			return err
		}
	}
	for number := range listed.seen {
		if err := p.font(*types.NewIndirectRef(number, 0), into); err != nil {
			return err
		}
	}
	return nil
}

// font adds what tells a font from others, when o is one.
func (p *printer) font(o types.Object, into prints) error {
	d, err := lenient[types.Dict](p.file, o)
	if err != nil || d == nil {
		return err
	}
	kind, _ := d["Subtype"].(types.Name)
	if !strings.HasPrefix(string(kind), "Type") && kind != "TrueType" && kind != "MMType1" && !strings.HasPrefix(string(kind), "CIDFont") {
		return nil
	}
	descriptor, err := lenient[types.Dict](p.file, d["FontDescriptor"])
	if err != nil {
		return err
	}
	streams := []types.Object{d["ToUnicode"], d["Encoding"], d["CIDToGIDMap"], descriptor["FontFile"], descriptor["FontFile2"], descriptor["FontFile3"]}
	drawings, err := lenient[types.Dict](p.file, d["CharProcs"])
	if err != nil {
		return err
	}
	for _, o := range drawings {
		streams = append(streams, o)
	}
	for _, o := range streams {
		if ref, ok := o.(types.IndirectRef); ok {
			if err := p.stream(ref.ObjectNumber.Value(), into); err != nil {
				return err
			}
		}
	}
	encoding, err := lenient[types.Dict](p.file, d["Encoding"])
	if err != nil {
		return err
	}
	for key, value := range map[string]types.Object{"W": d["W"], "W2": d["W2"], "Widths": d["Widths"], "Differences": encoding["Differences"]} {
		list, err := lenient[types.Array](p.file, value)
		if err != nil {
			return err
		}
		if len(list) > 0 {
			var b strings.Builder
			b.WriteString(key)
			write(&b, list, 0)
			into[sha256.Sum256([]byte(b.String()))] = true
		}
	}
	below, err := lenient[types.Array](p.file, d["DescendantFonts"])
	if err != nil {
		return err
	}
	for _, o := range below {
		if o, err := lenient[types.Dict](p.file, o); err != nil {
			return err
		} else if o["DescendantFonts"] == nil {
			if err := p.font(o, into); err != nil {
				return err
			}
		}
	}
	return nil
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
// A stream that this save made can be the same as an old one, for example the table of a font with the same characters.
// It is known by its number, and the pages were already compared with what they should show.
func (f *file) noneOf(content, annots prints, wrote Wrote) error {
	// Looks of annotations are often the same, like the icon of a comment, so those of the ones that are here may be.
	shown := f.tracer(nil, false)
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
		stream, _ := entry.Object.(types.StreamDict)
		own := wrote.has(number, stream.Raw)
		for print := range found {
			if content[print] && !own || annots[print] && !shown.seen[number] {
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
func (f *file) showsOnly(page int, r *Redaction, kept prints, wrote Wrote) error {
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
	seen := f.tracer(nil, false)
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
		if r.Picture != nil {
			if _, twice := wrote[number]; !twice {
				wrote[number] = sha256.Sum256(packed)
			}
		}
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
