package pdfwrite

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/Conava/dux-pdf/core/internal/engine"
)

// Redaction says what a page shows instead of its content, and what goes with it.
type Redaction struct {
	// Either Content or Picture is set.
	Content *Content
	Picture *engine.Picture
	// Annots are the entries of its list of annotations that go for good, with their popups and answers. The caller has
	// to name all that touch an area. Empty entries stay in the list, so that the others keep their places.
	Annots []int
}

const imageName = "Im0"

var (
	// Whatever else a page has may tell something about what was on it.
	keptOfPage = []string{
		"Type", "Parent", "MediaBox", "CropBox", "BleedBox", "TrimBox", "ArtBox", "Rotate", "UserUnit", "Annots", "Tabs", "Dur", "Trans",
	}
	// The same for an element of a tagged file with content on such a page.
	keptOfElement = []string{"Type", "S", "P", "K", "Pg", "Lang", "NS"}

	textsOfElement = []string{"ActualText", "Alt", "E", "T"}

	// Programs keep copies of the content in entries of their own, so only what is known not to be one stays.
	keptOfCatalog = []string{
		"Type", "Version", "Extensions", "Pages", "PageLabels", "Names", "Dests", "ViewerPreferences", "PageLayout", "PageMode",
		"Outlines", "Threads", "OpenAction", "AA", "URI", "AcroForm", "StructTreeRoot", "MarkInfo", "Lang", "OutputIntents",
		"OCProperties", "Perms", "Legal", "Requirements", "Collection", "NeedsRendering", "DSS", "AF",
	}
	keptOfNames     = []string{"Dests", "JavaScript", "EmbeddedFiles", "Renditions"}
	keptOfForm      = []string{"Fields", "NeedAppearances", "SigFlags", "CO", "DR", "DA", "Q"}
	keptOfStructure = []string{"Type", "K", "ParentTree", "ParentTreeNextKey", "RoleMap", "ClassMap", "Namespaces"}
	keptOfInfo      = []string{"Title", "Author", "Subject", "Keywords", "Creator", "Producer", "CreationDate", "ModDate", "Trapped"}
	keptOfTrailer   = []string{"Root", "Info", "ID", "Size", "Encrypt", "Type", "W", "Index", "Filter", "DecodeParms", "Length"}
	// Fields draw their values with fonts. Anything else here is there because the list is that of a page.
	keptOfFormResources = []string{"Font", "Encoding", "ProcSet"}
)

// secrets are the objects that redacted pages can show, and the annotations that go with them.
type secrets struct {
	all    bool                 // nothing of the whole file may stay that could tell about them
	pages  map[int]bool         // the redacted ones, by number
	leaves map[int]map[int]bool // entries of annotations, by the place of the page
	annots map[int]bool         // objects of these, with popups that no page lists
	shown  map[int]bool         // annotations that stay on a page
	nodes  map[int]bool         // of the page tree, with all pages

	content, looks map[int]bool // what is reached from the pages, and from the annotations
}

func (f *file) secrets(redactions map[int]Redaction, kept func(page int) bool) (*secrets, error) {
	s := &secrets{all: true, pages: map[int]bool{}, leaves: map[int]map[int]bool{}, annots: map[int]bool{}, shown: map[int]bool{}, nodes: map[int]bool{}}
	for page, ref := range f.pages {
		s.nodes[ref.ObjectNumber.Value()] = true
		if _, ok := redactions[page]; ok {
			s.pages[ref.ObjectNumber.Value()] = true
		}
	}
	if err := f.eachNode(func(ref types.IndirectRef, _ types.Dict) error {
		s.nodes[ref.ObjectNumber.Value()] = true
		return nil
	}); err != nil {
		return nil, err
	}
	content, looks := f.tracer(s.nodes, nil), f.tracer(s.nodes, nil)
	for page := range f.pages {
		d, list, err := f.annots(page)
		if err != nil {
			return nil, err
		}
		redaction, redacted := redactions[page]
		if redacted {
			if s.leaves[page], err = f.together(list, redaction.Annots, s.annots); err != nil {
				return nil, fmt.Errorf("page %d: %w", page+1, err)
			}
			resources, err := f.inherited(d, "Resources")
			if err != nil {
				return nil, err
			}
			if err := errors.Join(content.note(resources), content.values(d, "Annots", "Resources"), content.from()); err != nil {
				return nil, err
			}
		}
		for i, o := range list {
			ref, ok := o.(types.IndirectRef)
			switch {
			case s.leaves[page][i]:
				if err := looks.from(o); err != nil {
					return nil, err
				}
				if ok {
					s.annots[ref.ObjectNumber.Value()] = true
				}
			case ok && kept(page):
				s.shown[ref.ObjectNumber.Value()] = true
			}
		}
	}
	maps.DeleteFunc(s.annots, func(number int, _ bool) bool { return s.shown[number] })
	for number := range s.annots {
		if err := looks.from(*types.NewIndirectRef(number, 0)); err != nil {
			return nil, err
		}
	}
	s.content, s.looks = content.seen, looks.seen
	return s, nil
}

// together returns the entries that go with the given ones. The numbers of popups that aren't in the list are added to
// unlisted.
func (f *file) together(list types.Array, given []int, unlisted map[int]bool) (map[int]bool, error) {
	leaves, numbers := map[int]bool{}, map[int]bool{}
	leave := func(i int) error {
		leaves[i] = true
		if ref, ok := list[i].(types.IndirectRef); ok {
			numbers[ref.ObjectNumber.Value()] = true
		}
		annot, err := f.annotation(list[i])
		if popup, ok := annot["Popup"].(types.IndirectRef); ok {
			numbers[popup.ObjectNumber.Value()], unlisted[popup.ObjectNumber.Value()] = true, true
		}
		return err
	}
	for _, i := range given {
		if i < 0 || i >= len(list) {
			return nil, fmt.Errorf("no annotation %d", i)
		}
		if err := leave(i); err != nil {
			return nil, err
		}
	}
	for changed := true; changed; {
		changed = false
		for i, o := range list {
			if leaves[i] {
				continue
			}
			annot, err := f.annotation(o)
			if err != nil {
				return nil, err
			}
			goes := func(o types.Object) bool {
				ref, ok := o.(types.IndirectRef)
				return ok && numbers[ref.ObjectNumber.Value()]
			}
			if goes(o) || goes(annot["IRT"]) || annot["Subtype"] == types.Name("Popup") && goes(annot["Parent"]) {
				changed = true
				if err := leave(i); err != nil {
					return nil, err
				}
			}
			if err := f.spend(1); err != nil {
				return nil, err
			}
		}
	}
	return leaves, nil
}

// eachNode goes through the page tree without the pages.
func (f *file) eachNode(do func(ref types.IndirectRef, node types.Dict) error) error {
	seen := map[int]bool{}
	for _, ref := range f.pages {
		page, err := f.DereferenceDict(ref)
		if err != nil {
			return err
		}
		for next, ok := page["Parent"].(types.IndirectRef); ok && !seen[next.ObjectNumber.Value()]; {
			seen[next.ObjectNumber.Value()] = true
			node, err := f.DereferenceDict(next)
			if err != nil {
				return err
			}
			if err := do(next, node); err != nil {
				return err
			}
			next, ok = node["Parent"].(types.IndirectRef)
		}
	}
	return nil
}

func checkRedactions(redactions map[int]Redaction, pages int) error {
	for page, r := range redactions {
		if page < 0 || page >= pages {
			return fmt.Errorf("no page %d to redact", page+1)
		}
		if r.Content != nil && r.Picture == nil {
			continue
		}
		if r.Content != nil || r.Picture == nil || r.Picture.Width < 1 || r.Picture.Height < 1 || len(r.Picture.Data) == 0 {
			return fmt.Errorf("page %d has nothing to show instead", page+1)
		}
	}
	return nil
}

// separate gives a redacted page an object of its own when the file lists it at another place as well.
func (w *writer) separate(redactions map[int]Redaction) error {
	owner := map[int]int{} // the place that keeps the object
	for page, ref := range w.pages {
		number := ref.ObjectNumber.Value()
		first, known := owner[number]
		_, redacted := redactions[page]
		if _, also := redactions[first]; !known || also && !redacted {
			owner[number] = page
		}
	}
	if len(owner) == len(w.pages) {
		return nil
	}
	at := 0
	var walk func(node types.IndirectRef) error
	walk = func(node types.IndirectRef) error {
		d, err := w.DereferenceDict(node)
		if err != nil {
			return err
		}
		kids, err := w.DereferenceArray(d["Kids"])
		if err != nil {
			return err
		}
		own := slices.Clone(kids)
		changed := false
		for i, o := range kids {
			ref, _ := o.(types.IndirectRef)
			kid, err := w.DereferenceDict(ref)
			if err != nil {
				return err
			}
			if kid["Kids"] != nil {
				if err := walk(ref); err != nil {
					return err
				}
				continue
			}
			page := at
			at++
			if _, redacted := redactions[page]; !redacted || owner[ref.ObjectNumber.Value()] == page {
				continue
			}
			if err := w.spend(elements(kid, 0)); err != nil {
				return err
			}
			if w.pages[page], err = w.add(kid.Clone()); err != nil {
				return err
			}
			own[i], changed = w.pages[page], true
		}
		if changed {
			d["Kids"] = own
			w.rewrite(node)
		}
		return nil
	}
	root, err := w.Pages()
	if err != nil {
		return err
	}
	if d, err := w.DereferenceDict(*root); err != nil || d["Kids"] == nil {
		return err
	}
	return walk(*root)
}

// replaceContent comes last, when nothing else needs to know any more what the pages had.
func (p *pruner) replaceContent(redactions map[int]Redaction, kept func(page int) bool) error {
	if err := p.withoutCopies(); err != nil {
		return err
	}
	if err := p.ownResources(kept); err != nil {
		return err
	}
	stop := maps.Clone(p.secrets.nodes)
	maps.Copy(stop, p.removed)
	secret := maps.Clone(p.secrets.content)
	maps.Copy(secret, p.secrets.looks)
	staying := p.tracer(stop, secret)
	staying.writer = p.writer
	var program types.IndirectRef // the file of the font for all invisible text
	for _, page := range slices.Sorted(maps.Keys(redactions)) {
		if program == (types.IndirectRef{}) && redactions[page].Picture != nil {
			var err error
			font := glyphless()
			if program, err = p.stream(font, types.Dict{"Length1": types.Integer(len(font))}); err != nil {
				return err
			}
		}
		left, err := p.replacePage(page, redactions[page], program)
		if err != nil {
			return fmt.Errorf("page %d: %w", page+1, err)
		}
		if err := staying.from(left); err != nil {
			return err
		}
	}
	for page, ref := range p.writer.pages {
		if p.secrets.pages[ref.ObjectNumber.Value()] || !kept(page) {
			continue
		}
		_, list, err := p.annots(page)
		if err != nil {
			return err
		}
		if err := staying.page(ref, list); err != nil {
			return fmt.Errorf("page %d: %w", page+1, err)
		}
	}
	return nil
}

// withoutTrailerEntries has the trailer in tail take back entries of all trailers before it, which PDFium would keep. An
// office document can be in one.
func withoutTrailerEntries(ctx context.Context, data *io.SectionReader, tail []byte) ([]byte, error) {
	before := table{dictionary: maxDictionary, keys: map[string]bool{}}
	if _, err := before.follow(&metered{source: data, ctx: ctx, left: fewRead + 8*data.Size()}); err != nil {
		return nil, err
	}
	last, err := startOf(joined(data, tail))
	if err != nil {
		return nil, err
	}
	at := last.header + last.offset - data.Size()
	if at < 0 || at > int64(len(tail)) {
		return nil, errors.New("the addition has no trailer")
	}
	start := bytes.Index(tail[at:], []byte("<<"))
	if start < 0 {
		return nil, errors.New("the addition has no trailer")
	}
	var empty []byte
	for _, key := range slices.Sorted(maps.Keys(before.keys)) {
		if !slices.Contains(append([]string{"Prev", "XRefStm"}, keptOfTrailer...), key) {
			empty = append(empty, "/"+key+" null"...)
		}
	}
	return slices.Insert(tail, int(at)+start+len("<<"), empty...), nil
}

func without(d types.Dict, keys []string) (changed bool) {
	for _, key := range keys {
		changed = changed || d[key] != nil
		delete(d, key)
	}
	return changed
}

func only(d types.Dict, keys []string) (changed bool) {
	before := len(d)
	maps.DeleteFunc(d, func(key string, _ types.Object) bool { return !slices.Contains(keys, key) })
	return len(d) < before
}

func (w *writer) withoutCopies() error {
	catalog, err := w.Catalog()
	if err != nil {
		return err
	}
	if only(catalog, keptOfCatalog) {
		w.rewrite(*w.Root)
	}
	if w.Info != nil {
		// Its other entries are shown by hardly any program.
		if info, err := lenient[types.Dict](w.file, *w.Info); err != nil {
			return err
		} else if only(info, keptOfInfo) {
			w.rewrite(*w.Info)
		}
	}
	names, err := w.DereferenceDict(catalog["Names"])
	if err != nil {
		return err
	}
	if only(names, keptOfNames) {
		w.rewriteEntry(catalog["Names"])
	}
	form, err := w.DereferenceDict(catalog["AcroForm"])
	if err != nil {
		return err
	}
	if only(form, keptOfForm) {
		w.rewriteEntry(catalog["AcroForm"])
	}
	resources, err := w.DereferenceDict(form["DR"])
	if err != nil {
		return err
	}
	fonts, err := w.letters(resources["Font"])
	if err != nil {
		return err
	}
	all, err := w.DereferenceDict(resources["Font"])
	if err != nil {
		return err
	}
	// Pages may have the same list, so theirs stays as it is.
	resources = maps.Clone(resources)
	if only(resources, keptOfFormResources) || len(fonts) < len(all) {
		if fonts != nil {
			resources["Font"] = fonts
		}
		form["DR"] = resources
		w.rewriteEntry(catalog["AcroForm"])
	}
	return nil
}

// letters returns a list of fonts without those whose characters are drawings, which can show anything.
func (f *file) letters(list types.Object) (types.Dict, error) {
	fonts, err := f.DereferenceDict(list)
	if err != nil {
		return nil, err
	}
	fonts = maps.Clone(fonts)
	for name, font := range fonts {
		d, err := f.DereferenceDict(font)
		if err != nil {
			return nil, err
		}
		if d["Subtype"] == types.Name("Type3") {
			delete(fonts, name)
		}
	}
	return fonts, f.spend(len(fonts))
}

// ownResources has no page inherit its resources, since those would stay in the file with the page tree.
func (p *pruner) ownResources(kept func(page int) bool) error {
	for page, ref := range p.writer.pages {
		if !kept(page) {
			continue
		}
		d, err := p.DereferenceDict(ref)
		if err != nil {
			return err
		}
		if d["Resources"] != nil {
			continue
		}
		inherited, err := p.inherited(d, "Resources")
		if err != nil {
			return err
		}
		if direct, ok := inherited.(types.Dict); ok {
			// All pages below get the same object.
			added, err := p.add(direct)
			if err != nil {
				return err
			}
			p.secrets.content[added.ObjectNumber.Value()] = true
			inherited = added
			if err := p.replaceInherited(d, added); err != nil {
				return err
			}
		}
		if inherited != nil {
			d["Resources"] = inherited
			p.rewrite(ref)
		}
	}
	return p.eachNode(func(ref types.IndirectRef, node types.Dict) error {
		if without(node, []string{"Resources"}) {
			p.rewrite(ref)
		}
		return nil
	})
}

func (p *pruner) replaceInherited(page types.Dict, resources types.IndirectRef) error {
	for range maxDepth {
		node, err := p.DereferenceDict(page["Parent"])
		if err != nil || node == nil {
			return err
		}
		if node["Resources"] != nil {
			node["Resources"] = resources
			return nil
		}
		page = node
	}
	return nil
}

// replacePage returns the annotations that stay.
func (p *pruner) replacePage(page int, r Redaction, program types.IndirectRef) (left types.Array, err error) {
	d, list, err := p.annots(page)
	if err != nil {
		return nil, err
	}
	only(d, keptOfPage)
	var content types.IndirectRef
	var resources types.Dict
	if r.Content != nil {
		content, resources, err = p.stripped(r.Content)
	} else {
		content, resources, err = p.pictured(r.Picture, program)
	}
	if err != nil {
		return nil, err
	}
	d["Contents"], d["Resources"] = content, resources
	for i := range list {
		if p.secrets.leaves[page][i] {
			list[i] = types.Dict{}
		} else {
			left = append(left, list[i])
		}
	}
	if list != nil {
		return left, p.relist(page, d, list)
	}
	p.rewrite(p.writer.pages[page])
	return nil, nil
}

// pictured writes the picture of a page with its text, and returns what the page gets.
func (w *writer) pictured(picture *engine.Picture, program types.IndirectRef) (content types.IndirectRef, resources types.Dict, err error) {
	show := newDrawing(picture)
	image, err := w.add(show.image)
	if err != nil {
		return content, nil, err
	}
	resources = types.Dict{"XObject": types.Dict{imageName: image}}
	if show.text.codes > 0 {
		font, err := w.layerFont(show.text, program)
		if err != nil {
			return content, nil, err
		}
		resources["Font"] = types.Dict{layerFont: font}
	}
	content, err = w.stream(show.content, types.Dict{})
	return content, resources, err
}

// drawing is all that a page shows that became a picture.
type drawing struct {
	content []byte
	image   types.StreamDict
	text    textLayer
}

func newDrawing(p *engine.Picture) drawing {
	space, packed := types.Name("DeviceRGB"), types.Name(filter.Flate)
	if p.Gray {
		space = "DeviceGray"
	}
	if p.JPEG {
		packed = filter.DCT
	}
	length := int64(len(p.Data))
	d := drawing{text: newTextLayer(p.Text), image: types.StreamDict{
		Dict: types.Dict{
			"Type": types.Name("XObject"), "Subtype": types.Name("Image"), "Width": types.Integer(p.Width), "Height": types.Integer(p.Height),
			"BitsPerComponent": types.Integer(8), "ColorSpace": space, "Filter": packed, "Length": types.Integer(length),
		},
		Raw: p.Data, StreamLength: &length, FilterPipeline: []types.PDFFilter{{Name: string(packed)}},
	}}
	at := func(n float64) string { return rounded(n, 4) }
	d.content = fmt.Appendf(nil, "q\n%s 0 0 %s %s %s cm\n/%s Do\nQ\n", at(p.Crop[2]-p.Crop[0]), at(p.Crop[3]-p.Crop[1]), at(p.Crop[0]), at(p.Crop[1]), imageName)
	if d.text.codes > 0 {
		d.content = append(d.content, d.text.content...)
	}
	return d
}
