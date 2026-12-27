package pdfwrite

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	removal "github.com/Conava/dux-pdf/core/internal/redact"
)

// Extras are parts of a file that redacting its pages leaves as they are.
type Extras struct {
	Attachments  int
	HiddenLayers bool // there are layers that a reader doesn't show at first
	LayerNames   bool
	Scripts      bool
	// Texts has what can be read outside of the pages, by the kind of its place.
	Texts map[string][]string
	// Tags has the texts of tags by the page that they describe. Those without a page, and those for many, are in Texts.
	Tags map[int][]string
}

// The kinds of places are part of the socket API.
const (
	InProperties  = "properties"
	InContents    = "contents"
	InAttachments = "attachments"
	InLayers      = "layers"
	InScripts     = "scripts"
	InFields      = "fields"
	InComments    = "comments"
	InLinks       = "links"
	InLabels      = "labels"
	InTags        = "tags"
	InOther       = "other"
)

const mostSearched = 16 << 20 // bytes of one attachment

type searcher struct {
	*tracer
	tags   *tagReader
	found  Extras
	places []searched
}

// searched is an object to look at, with the kind of what leads to it.
type searched struct {
	object types.Object
	kind   string
	key    string // of the entry that it is in
	pages  []int  // of the tag that it is in
}

// FindExtras looks at the finished file. Whatever has no kind of its own is InOther.
func FindExtras(ctx context.Context, data source, password string) (Extras, error) {
	return sharing(ctx, shareOf(data.Size()), func(ctx context.Context) (Extras, error) {
		f, err := read(ctx, data, password, model.LISTINFO)
		if err != nil {
			return Extras{}, err
		}
		s := &searcher{tracer: f.tracer(nil, false), tags: f.tagReader(), found: Extras{Texts: map[string][]string{}, Tags: map[int][]string{}}}
		g := newGuide(f)
		// Of a damaged list it has what can be read.
		g.read(func() {
			layers, _ := g.at(g.catalog()["OCProperties"]).(types.Dict)
			config, _ := g.at(layers["D"]).(types.Dict)
			s.found.HiddenLayers = len(g.list(config["OFF"])) > 0 || startsHidden(config) && len(g.list(layers["OCGs"])) > 0
		})
		catalog, err := f.Catalog()
		if err != nil {
			return Extras{}, err
		}
		kinds := map[string]string{
			"Outlines": InContents, "PageLabels": InLabels, "AcroForm": InFields, "StructTreeRoot": InTags, "OCProperties": InLayers, "URI": InLinks,
		}
		for _, key := range sortedKeys(catalog) {
			if key != "Names" && key != "Pages" {
				s.add(catalog[key], cmp.Or(kinds[key], InOther), key)
			}
		}
		names, err := lenient[types.Dict](f, catalog["Names"])
		if err != nil {
			return Extras{}, err
		}
		kinds = map[string]string{"EmbeddedFiles": InAttachments, "JavaScript": InScripts}
		for _, key := range sortedKeys(names) {
			s.add(names[key], cmp.Or(kinds[key], InOther), key)
		}
		if f.Info != nil {
			s.add(*f.Info, InProperties, "Info")
		}
		if err := s.all(); err != nil {
			return Extras{}, err
		}
		// The pages come last, because the lists above say more about what they share.
		s.add(catalog["Pages"], InOther, "Pages")
		return s.found, s.all()
	})
}

var (
	// apart are entries that lead back, or to what pages show.
	apart = strings.Fields("Parent P Pg Prev Last IRT DR Dest Dests Obj Stm Data Thumb Metadata B DestOutputProfile Popup")
	// silent are those that are no text for anybody.
	silent = strings.Fields("DA M CreationDate ModDate CheckSum ID ByteRange IDTree O U OE UE Perms")
	// ownNames have names that somebody chose, also as the keys of a list.
	ownNames = strings.Fields("Name AS S C Kind State N D R RoleMap ClassMap CharSet Colorants Usage NM Schema CI")
)

// standardNames are those of the format that are words as well.
var standardNames = strings.Fields("Approved AsIs Confidential Departmental Draft Experimental Expired Final ForComment ForPublicRelease NotApproved " +
	"NotForPublicRelease Sold TopSecret Comment Help Insert Key NewParagraph Note Paragraph Graph PushPin Paperclip Tag Speaker Mic None Off On Yes " +
	"Table Layout List PrintField Attribute User UserProperties Decimal UpperRoman LowerRoman UpperAlpha LowerAlpha Circle Square Disc Block Inline Center Start End " +
	"Before After Justify Solid Dashed Dotted Double Groove Ridge Inset Outset Hidden Dissolve Glitter Blinds Split Wipe Uncover Cover Push Fade Fly Replace " +
	"Black Cyan Magenta Yellow DefaultGray DefaultRGB DefaultCMYK NextPage PrevPage FirstPage LastPage Print Launch Named Movie Sound Rendition Thread Hide Trans View Design Export Import Invert All None")

func (s *searcher) add(o types.Object, kind, key string) {
	if o != nil {
		s.places = append(s.places, searched{object: o, kind: kind, key: key})
	}
}

// below looks at a part of something later.
func (s *searcher) below(o types.Object, kind, key string, from searched) {
	if o != nil {
		s.places = append(s.places, searched{o, kind, key, from.pages})
	}
}

func (s *searcher) all() error {
	for len(s.places) > 0 {
		last := len(s.places) - 1
		next := s.places[last]
		s.places = s.places[:last]
		if err := errors.Join(s.spend(1), s.look(next)); err != nil {
			return err
		}
	}
	return s.ctx.Err()
}

func (s *searcher) look(p searched) error {
	o := p.object
	if ref, ok := o.(types.IndirectRef); ok {
		if s.seen[ref.ObjectNumber.Value()] {
			return nil
		}
		s.seen[ref.ObjectNumber.Value()] = true
		found, err := s.Dereference(ref)
		if err != nil {
			return err
		}
		o = found
	}
	switch o := o.(type) {
	case types.StringLiteral, types.HexLiteral:
		if raw, ok := unescaped(o); ok && !slices.Contains(silent, p.key) {
			text := readable([]byte(raw))
			if p.key == "Contents" && strings.IndexFunc(text, isControl) >= 0 {
				text = printable(text) // the signature itself, with the names in its certificates
			}
			s.saidIn(p, text)
		}
	case types.Name:
		if slices.Contains(ownNames, p.key) {
			s.named(p.kind, string(o))
		}
	case types.Array:
		for _, entry := range slices.Backward(o) {
			s.below(entry, p.kind, p.key, p)
		}
	case types.StreamDict:
		if slices.Contains([]string{"JS", "RC", "RV", "V", "DV", "TI"}, p.key) {
			if content, err := s.unpacked(o); err == nil {
				s.saidIn(p, readable(content))
			}
		}
		return s.dict(o.Dict, p)
	case types.Dict:
		return s.dict(o, p)
	}
	return nil
}

func isControl(r rune) bool { return r < ' ' && r != '\n' && r != '\r' && r != '\t' }

// printable returns the parts of binary data that are long enough to be words.
func printable(text string) string {
	runs := strings.FieldsFunc(text, func(r rune) bool { return isControl(r) || r == 0x7f || r >= 0x80 && r < 0xa0 })
	return strings.Join(slices.DeleteFunc(runs, func(run string) bool { return len(run) < 4 }), "\n")
}

func (s *searcher) said(kind, text string) {
	if text != "" {
		s.found.Texts[kind] = append(s.found.Texts[kind], text)
	}
}

func (s *searcher) saidIn(p searched, text string) {
	if p.kind != InTags || len(p.pages) == 0 {
		s.said(p.kind, text)
		return
	}
	for _, page := range p.pages {
		s.found.Tags[page] = append(s.found.Tags[page], text)
	}
}

const mostTagged = 2 // pages of one tag, since a paragraph can go on on the next one

func (s *searcher) named(kind, name string) {
	if !slices.Contains(standardNames, name) && !slices.Contains(kindsOfElements, name) {
		s.said(kind, name)
	}
}

func (s *searcher) dict(d types.Dict, from searched) error {
	if from.key == "Resources" {
		s.resources(d, from.kind)
		return nil
	}
	kind := s.kindOf(d, from)
	if kind == InTags && isElement(d) {
		pages := map[int]bool{}
		if err := s.tags.content(d, nil, pages, 0); err != nil {
			return err
		}
		if from.pages = nil; len(pages) <= mostTagged {
			from.pages = slices.Sorted(maps.Keys(pages))
		}
	}
	for _, key := range slices.Backward(sortedKeys(d)) {
		_, isText := d[key].(types.StringLiteral)
		if !isText {
			_, isText = d[key].(types.HexLiteral)
		}
		switch {
		case key == "AP":
			s.looks(kind, d[key])
		case key == "Resources":
			s.add(d[key], kind, key)
		case slices.Contains(apart, key) && !isText, key == "Contents" && d["Type"] == types.Name("Page"):
		default:
			s.below(d[key], kind, key, from)
		}
	}
	if slices.Contains([]string{"RoleMap", "ClassMap"}, from.key) {
		for _, key := range sortedKeys(d) {
			s.named(kind, key)
		}
	}
	return nil
}

// kindOf says what a dictionary is. When it is nothing special it belongs to what it is in.
func (s *searcher) kindOf(d types.Dict, from searched) string {
	action, _ := d["S"].(types.Name)
	switch {
	case d["Type"] == types.Name("OCG"):
		s.found.LayerNames = true
		return InLayers
	case d["EF"] != nil:
		s.found.Attachments++
		files, _ := lenient[types.Dict](s.file, d["EF"])
		for _, key := range sortedKeys(files) {
			s.attachment(files[key])
		}
		return InAttachments
	case d["JS"] != nil:
		s.found.Scripts = true
		return InScripts
	case slices.Contains([]string{"URI", "GoToR", "GoToE", "Launch", "SubmitForm", "ImportData"}, string(action)) && d["Pg"] == nil:
		return InLinks
	case d["FT"] != nil || d["Subtype"] == types.Name("Widget") || d["T"] != nil && d["Kids"] != nil:
		return InFields
	case d["Subtype"] != nil && d["Rect"] != nil:
		return InComments
	case d["S"] != nil && isRef(d["P"]):
		return InTags
	}
	return from.kind
}

// resources looks at the names in a list of what a page or an annotation is drawn with, and at the lists of its forms.
// Colors for printing have names as well.
func (s *searcher) resources(d types.Dict, kind string) {
	for _, list := range []string{"XObject", "Font", "ExtGState", "Pattern", "Shading", "Properties", "ColorSpace"} {
		entries, _ := lenient[types.Dict](s.file, d[list])
		for _, key := range sortedKeys(entries) {
			s.named(kind, key)
			switch list {
			case "XObject", "Pattern":
				stream, _ := lenient[types.StreamDict](s.file, entries[key])
				if ref, ok := entries[key].(types.IndirectRef); ok && stream.Dict["Resources"] != nil && !s.seen[ref.ObjectNumber.Value()] {
					s.seen[ref.ObjectNumber.Value()] = true
					s.add(stream.Dict["Resources"], kind, "Resources")
				}
			case "ColorSpace":
				space, _ := lenient[types.Array](s.file, entries[key])
				if len(space) > 1 && (space[0] == types.Name("Separation") || space[0] == types.Name("DeviceN")) {
					s.add(space[1], kind, "Colorants")
				}
			}
		}
	}
}

// looks reads what an annotation shows. The codes are only text when its font has an ordinary encoding.
func (s *searcher) looks(kind string, o types.Object) {
	look, _ := lenient[types.Dict](s.file, o)
	for _, key := range sortedKeys(look) {
		found, _ := s.Dereference(look[key])
		shown := []types.Object{look[key]}
		if states, ok := found.(types.Dict); ok {
			shown = nil
			for _, state := range sortedKeys(states) {
				s.named(kind, state)
				shown = append(shown, states[state])
			}
		}
		for _, o := range shown {
			if ref, ok := o.(types.IndirectRef); ok {
				if s.seen[ref.ObjectNumber.Value()] {
					continue
				}
				s.seen[ref.ObjectNumber.Value()] = true
			}
			stream, _ := s.Dereference(o)
			if form, ok := stream.(types.StreamDict); ok {
				s.add(form.Dict["Resources"], kind, "Resources")
			}
			if content, err := s.unpacked(stream); err == nil {
				s.said(kind, readable(removal.Strings(content)))
			}
		}
	}
}

// attachment looks into a file when it is plain text.
func (s *searcher) attachment(o types.Object) {
	found, _ := s.Dereference(o)
	stream, ok := found.(types.StreamDict)
	if !ok || stream.DecodeWithLimit(mostSearched) != nil {
		return
	}
	if utf8.Valid(stream.Content) && !bytes.Contains(stream.Content, []byte{0}) || bytes.HasPrefix(stream.Content, []byte{0xfe, 0xff}) {
		s.found.Texts[InAttachments] = append(s.found.Texts[InAttachments], readable(stream.Content))
	}
}

// readable gives a text of a file as others are. Without a mark each byte is a character.
func readable(raw []byte) string {
	if bytes.HasPrefix(raw, []byte{0xfe, 0xff}) {
		units := make([]uint16, 0, len(raw)/2)
		for i := 2; i+1 < len(raw); i += 2 {
			units = append(units, uint16(raw[i])<<8|uint16(raw[i+1]))
		}
		return string(utf16.Decode(units))
	}
	if raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}); utf8.Valid(raw) {
		return string(raw)
	}
	characters := make([]rune, len(raw))
	for i, c := range raw {
		characters[i] = rune(c)
	}
	return string(characters)
}

func isRef(o types.Object) bool { _, ok := o.(types.IndirectRef); return ok }
