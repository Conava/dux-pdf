package pdfwrite

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

const maxXMP = 16 << 20

func (w *writer) info(info Info) error {
	edited := info.New != info.Old
	d, lost, err := w.infoDict(info)
	if err != nil {
		return err
	}
	if !edited && info.Modified.IsZero() && !lost {
		return nil
	}
	for key, value := range map[string][2]string{
		"Title": {info.Old.Title, info.New.Title}, "Author": {info.Old.Author, info.New.Author},
		"Subject": {info.Old.Subject, info.New.Subject}, "Keywords": {info.Old.Keywords, info.New.Keywords},
	} {
		switch {
		case value[0] == value[1]:
		case value[1] == "":
			delete(d, key)
		default:
			d[key] = text(value[1])
		}
	}
	if !info.Modified.IsZero() {
		d["ModDate"] = date(info.Modified)
	}
	if w.Info == nil {
		ref, err := w.add(d)
		if err != nil {
			return err
		}
		w.Info = &ref
	} else {
		w.rewrite(*w.Info)
	}
	if !edited && info.Modified.IsZero() {
		return nil
	}
	return w.xmp(info)
}

// lost says that the file has a dictionary which isn't an object of its own. pdfcpu drops such a one, so it is put
// together again from what was read of it.
func (w *writer) infoDict(info Info) (d types.Dict, lost bool, err error) {
	if w.Info != nil {
		o, err := w.Dereference(*w.Info)
		if err != nil {
			return nil, false, err
		}
		// In a file that was put together from a damaged one the reference can lead to something else.
		if d, ok := o.(types.Dict); ok {
			return d, false, nil
		}
		w.Info = nil
	}
	d = types.Dict{}
	for key, value := range map[string]string{
		"Title": info.Old.Title, "Author": info.Old.Author, "Subject": info.Old.Subject, "Keywords": info.Old.Keywords,
		"Creator": info.Creator, "Producer": info.Producer,
	} {
		if value != "" {
			d[key] = text(value)
		}
	}
	if !info.Created.IsZero() {
		d["CreationDate"] = date(info.Created)
	}
	return d, len(d) > 0, nil
}

func (w *writer) xmp(info Info) error {
	catalog, err := w.Catalog()
	if err != nil {
		return err
	}
	ref, ok := catalog["Metadata"].(types.IndirectRef)
	if !ok {
		return nil
	}
	entry, ok := w.FindTableEntryForIndRef(&ref)
	if !ok {
		return nil
	}
	stream, ok := entry.Object.(types.StreamDict)
	if !ok {
		return nil
	}
	if err := stream.DecodeWithLimit(maxXMP); err != nil {
		log.Warnf("XMP metadata left as it is: %v", err)
		return nil
	}
	packet, err := editXMP(w.ctx, stream.Content, info)
	if stopped := w.ctx.Err(); stopped != nil {
		return stopped
	}
	if err != nil {
		log.Warnf("XMP metadata left as it is: %v", err)
		return nil
	}
	stream.Content = packet
	if err := stream.Encode(); err != nil {
		return err
	}
	if w.readable(&stream) {
		leaveReadable(&stream)
	}
	entry.Object = stream
	w.rewrite(ref)
	return nil
}

const (
	nsRDF = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	nsDC  = "http://purl.org/dc/elements/1.1/"
	nsPDF = "http://ns.adobe.com/pdf/1.3/"
	nsXMP = "http://ns.adobe.com/xap/1.0/"
)

// An empty property removes what is there.
type property struct {
	name xml.Name
	xml  string // the whole element
	// present writes the property only where the file already has it.
	present bool
}

func properties(info Info) []property {
	var list []property
	add := func(space, prefix, name, value string, present bool) {
		p := property{name: xml.Name{Space: space, Local: name}, present: present}
		if value != "" {
			p.xml = "<" + prefix + ":" + name + " xmlns:" + prefix + `="` + space + `">` + value + "</" + prefix + ":" + name + ">"
		}
		list = append(list, p)
	}
	listed := func(kind, attribute string, items ...string) string {
		var b strings.Builder
		for _, item := range items {
			if item = strings.TrimSpace(item); item != "" {
				b.WriteString("<rdf:li" + attribute + ">" + escape(item) + "</rdf:li>")
			}
		}
		if b.Len() == 0 {
			return ""
		}
		return "<rdf:" + kind + ` xmlns:rdf="` + nsRDF + `">` + b.String() + "</rdf:" + kind + ">"
	}
	const anyLanguage = ` xml:lang="x-default"`
	if info.New.Title != info.Old.Title {
		add(nsDC, "dc", "title", listed("Alt", anyLanguage, info.New.Title), false)
	}
	if info.New.Author != info.Old.Author {
		add(nsDC, "dc", "creator", listed("Seq", "", info.New.Author), false)
	}
	if info.New.Subject != info.Old.Subject {
		add(nsDC, "dc", "description", listed("Alt", anyLanguage, info.New.Subject), false)
	}
	if words := info.New.Keywords; words != info.Old.Keywords {
		add(nsPDF, "pdf", "Keywords", escape(words), false)
		each := strings.FieldsFunc(words, func(r rune) bool { return r == ',' || r == ';' })
		add(nsDC, "dc", "subject", listed("Bag", "", each...), true)
	}
	if !info.Modified.IsZero() {
		at := info.Modified.Format(time.RFC3339)
		add(nsXMP, "xmp", "ModifyDate", at, false)
		add(nsXMP, "xmp", "MetadataDate", at, true)
	}
	return list
}

func escape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s)) // a Builder doesn't fail
	return b.String()
}

type splice struct {
	start, end int
	text       string
}

var attribute = regexp.MustCompile(`^\s+[^\s=<>"']+\s*=\s*(?:"[^"]*"|'[^']*')`)

// editXMP replaces properties in the text itself, so everything else stays byte for byte. A packet of 16 MB fits into a
// file of a few KB, so each step has to look at a tag only once.
func editXMP(ctx context.Context, packet []byte, info Info) ([]byte, error) {
	props := properties(info)
	found := make([]bool, len(props))
	index := func(name xml.Name) int {
		return slices.IndexFunc(props, func(p property) bool { return p.name == name })
	}
	var (
		edits   []splice
		insert  = -1
		wrap    bool // no description has room, so one has to be made
		about   string
		element []xml.Name
		started = -1 // where the property being skipped began
	)
	description, rdf := xml.Name{Space: nsRDF, Local: "Description"}, xml.Name{Space: nsRDF, Local: "RDF"}
	// A value may contain descriptions of its own, whose properties are about something else.
	isProperty := func() bool {
		depth := len(element)
		return depth > 2 && element[depth-3] == rdf && element[depth-2] == description && index(element[depth-1]) >= 0
	}
	decoder := xml.NewDecoder(bytes.NewReader(packet))
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		start := int(decoder.InputOffset())
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		end := int(decoder.InputOffset())
		switch t := token.(type) {
		case xml.StartElement:
			element = append(element, t.Name)
			depth := len(element)
			switch {
			case t.Name == description && depth > 1 && element[depth-2] == rdf:
				at := start + max(bytes.IndexAny(packet[start:end], " \t\r\n"), 0)
				for _, a := range t.Attr {
					place := attribute.FindIndex(packet[at:end])
					if place == nil {
						return nil, errors.New("attributes can't be told apart")
					}
					if a.Name == (xml.Name{Space: nsRDF, Local: "about"}) {
						about = a.Value
					}
					if i := index(a.Name); i >= 0 {
						found[i] = true
						edits = append(edits, splice{start: at, end: at + place[1]})
					}
					at += place[1]
				}
			case started < 0 && isProperty():
				found[index(t.Name)] = true
				started = start
			}
		case xml.EndElement:
			depth := len(element)
			switch {
			case started >= 0 && isProperty():
				edits = append(edits, splice{start: started, end: end})
				started = -1
			case t.Name == description && insert < 0 && depth > 1 && element[depth-2] == rdf && end > start:
				insert = start
			case t.Name == rdf && insert < 0 && end > start:
				insert, wrap = start, true
			}
			element = element[:depth-1]
		}
	}
	if insert < 0 {
		return nil, errors.New("no place for properties")
	}
	var b strings.Builder
	for i, p := range props {
		if !p.present || found[i] {
			b.WriteString(p.xml)
		}
	}
	added := b.String()
	if wrap && added != "" {
		added = `<rdf:Description xmlns:rdf="` + nsRDF + `" rdf:about="` + escape(about) + `">` + added + "</rdf:Description>"
	}
	edits = append(edits, splice{start: insert, end: insert, text: added})
	slices.SortStableFunc(edits, func(a, b splice) int { return a.start - b.start })
	out := make([]byte, 0, len(packet)+len(added))
	at := 0
	for _, e := range edits {
		if e.start < at {
			return nil, errors.New("properties overlap")
		}
		out = append(append(out, packet[at:e.start]...), e.text...)
		at = e.end
	}
	return append(out, packet[at:]...), nil
}
