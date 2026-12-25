package desktop

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The list is edited in place, so what other applications wrote stays byte for byte.

const (
	nsBookmark = "http://www.freedesktop.org/standards/desktop-bookmarks"
	nsMime     = "http://www.freedesktop.org/standards/shared-mime-info"
	xbelOwner  = "http://freedesktop.org"
	xbelTime   = "2006-01-02T15:04:05.000000Z07:00"

	emptyXbel = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<xbel version=\"1.0\"\n      xmlns:bookmark=\"" +
		nsBookmark + "\"\n      xmlns:mime=\"" + nsMime + "\"\n>\n</xbel>"
)

// A self-closing element has closeStart == openEnd == end.
type element struct {
	name                            string
	attrs                           []xml.Attr
	text                            []byte
	start, openEnd, closeStart, end int
	children                        []*element
}

func (e *element) attr(name string) string {
	for _, a := range e.attrs {
		if a.Name.Local == name && a.Name.Space == "" {
			return a.Value
		}
	}
	return ""
}

func (e *element) child(name string) *element {
	for _, c := range e.children {
		if c.name == name {
			return c
		}
	}
	return nil
}

// metadata is the block that GTK and we write to.
func (e *element) metadata() *element {
	info := e.child("info")
	if info == nil {
		return nil
	}
	for _, m := range info.children {
		if m.name == "metadata" && m.attr("owner") == xbelOwner {
			return m
		}
	}
	return nil
}

func parseXbel(data []byte) (*element, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var root *element
	var open []*element
	for {
		start := int(decoder.InputOffset())
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("damaged recent list: %w", err)
		}
		switch t := token.(type) {
		case xml.StartElement:
			e := &element{name: t.Name.Local, attrs: slices.Clone(t.Attr), start: start, openEnd: int(decoder.InputOffset())}
			switch {
			case len(open) > 0:
				parent := open[len(open)-1]
				parent.children = append(parent.children, e)
			case root != nil:
				return nil, errors.New("damaged recent list: two root elements")
			default:
				root = e
			}
			open = append(open, e)
		case xml.EndElement:
			e := open[len(open)-1]
			open = open[:len(open)-1]
			e.closeStart, e.end = start, int(decoder.InputOffset())
		case xml.CharData:
			if len(open) == 0 {
				if len(bytes.TrimSpace(t)) > 0 {
					return nil, errors.New("damaged recent list: text outside the root element")
				}
				continue
			}
			e := open[len(open)-1]
			e.text = append(e.text, t...)
		}
	}
	if root == nil || root.name != "xbel" || len(open) > 0 {
		return nil, errors.New("damaged recent list: no xbel element")
	}
	return root, nil
}

type splice struct {
	from, to int
	text     string
}

func applySplices(data []byte, splices []splice) []byte {
	slices.SortFunc(splices, func(a, b splice) int { return b.from - a.from })
	for _, s := range splices {
		data = slices.Concat(data[:s.from], []byte(s.text), data[s.to:])
	}
	return data
}

func appendInside(data []byte, e *element, text string) splice {
	if e.openEnd != e.end {
		return splice{e.closeStart, e.closeStart, text}
	}
	name := rawName(data[e.start:e.openEnd])
	return splice{e.openEnd - 2, e.openEnd, ">" + text + "</" + name + ">"}
}

// The parsed name has lost its prefix.
func rawName(tag []byte) string {
	name := tag[1:]
	if i := bytes.IndexAny(name, " \t\r\n/>"); i >= 0 {
		name = name[:i]
	}
	return string(name)
}

// Matching attribute by attribute keeps text inside a quoted value from passing as an attribute.
var tagAttribute = regexp.MustCompile(`([^\s=<>/"']+)\s*=\s*("[^"]*"|'[^']*')`)

func setAttrs(tag []byte, pairs ...string) []byte {
	for i := 0; i < len(pairs); i += 2 {
		name, quoted := pairs[i], `"`+escapeXML(pairs[i+1])+`"`
		found := false
		for _, m := range tagAttribute.FindAllSubmatchIndex(tag, -1) {
			if string(tag[m[2]:m[3]]) != name {
				continue
			}
			tag = slices.Concat(tag[:m[4]], []byte(quoted), tag[m[5]:])
			found = true
			break
		}
		if !found {
			end := len(tag) - 1
			if bytes.HasSuffix(tag, []byte("/>")) {
				end--
			}
			tag = slices.Concat(tag[:end], []byte(" "+name+"="+quoted), tag[end:])
		}
	}
	return tag
}

func escapeXML(text string) string {
	var out strings.Builder
	_ = xml.EscapeText(&out, []byte(text))
	return out.String()
}

func prefixes(data []byte, root *element) (bookmark, mime string, declare []splice, err error) {
	// Declaring our prefix over another meaning would change what those elements are.
	for _, a := range root.attrs {
		if a.Name.Space == "xmlns" && (a.Name.Local == "bookmark" && a.Value != nsBookmark || a.Name.Local == "mime" && a.Value != nsMime) {
			return "", "", nil, fmt.Errorf("recent list binds the prefix %s to %s", a.Name.Local, a.Value)
		}
	}
	bound := func(ns string) string {
		for _, a := range root.attrs {
			if a.Name.Space == "xmlns" && a.Value == ns {
				return a.Name.Local
			}
		}
		return ""
	}
	var missing []string
	bookmark, mime = bound(nsBookmark), bound(nsMime)
	if bookmark == "" {
		bookmark, missing = "bookmark", append(missing, "xmlns:bookmark", nsBookmark)
	}
	if mime == "" {
		mime, missing = "mime", append(missing, "xmlns:mime", nsMime)
	}
	if missing != nil {
		tag := data[root.start:root.openEnd]
		declare = []splice{{root.start, root.openEnd, string(setAttrs(tag, missing...))}}
	}
	return bookmark, mime, declare, nil
}

const uriKept = "!$&'()*+,-./:=@_~"

// fileURI escapes as GLib does, so GTK applications find the same entry.
func fileURI(path string) string {
	var out strings.Builder
	out.WriteString("file://")
	for _, b := range []byte(path) {
		switch {
		case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9', strings.IndexByte(uriKept, b) >= 0:
			out.WriteByte(b)
		default:
			fmt.Fprintf(&out, "%%%02X", b)
		}
	}
	return out.String()
}

func localPath(uri string) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Path == "" || (u.Host != "" && u.Host != "localhost") {
		return "", false
	}
	return filepath.Clean(u.Path), true
}

func entriesFor(root *element, path string) []*element {
	var found []*element
	for _, b := range root.children {
		if p, ok := localPath(b.attr("href")); ok && b.name == "bookmark" && p == path {
			found = append(found, b)
		}
	}
	return found
}

type registration struct{ name, exec, mime string }

func addEntry(data []byte, path string, app registration, now time.Time) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte(emptyXbel)
	}
	root, err := parseXbel(data)
	if err != nil {
		return nil, err
	}
	bookmark, mime, splices, err := prefixes(data, root)
	if err != nil {
		return nil, err
	}
	when := now.UTC().Format(xbelTime)
	application := func(count int) string {
		return fmt.Sprintf(`<%s:application name="%s" exec="%s" modified="%s" count="%d"/>`,
			bookmark, escapeXML(app.name), escapeXML(app.exec), when, count)
	}
	applications := func() string {
		return fmt.Sprintf("<%s:applications>%s</%s:applications>", bookmark, application(1), bookmark)
	}
	metadata := func() string {
		return fmt.Sprintf(`<metadata owner="%s"><%s:mime-type type="%s"/>%s</metadata>`, xbelOwner, mime, app.mime, applications())
	}

	found := entriesFor(root, path)
	if len(found) == 0 {
		entry := fmt.Sprintf("  <bookmark href=\"%s\" added=\"%s\" modified=\"%s\" visited=\"%s\">\n    <info>%s</info>\n  </bookmark>\n",
			escapeXML(fileURI(path)), when, when, when, metadata())
		if root.openEnd == root.end {
			// The root was rewritten above or is replaced here, never both.
			tag := data[root.start:root.openEnd]
			if len(splices) > 0 {
				tag = []byte(splices[0].text)
			}
			tag = append(slices.Clip(bytes.TrimSuffix(tag, []byte("/>"))), '>')
			return applySplices(data, []splice{{root.start, root.openEnd, string(tag) + "\n" + entry + "</" + rawName(tag) + ">"}}), nil
		}
		return applySplices(data, append(splices, splice{root.closeStart, root.closeStart, entry})), nil
	}

	entry := found[0]
	tag := data[entry.start:entry.openEnd]
	splices = append(splices, splice{entry.start, entry.openEnd, string(setAttrs(tag, "modified", when, "visited", when))})
	meta := entry.metadata()
	switch info := entry.child("info"); {
	case meta != nil:
		list := meta.child("applications")
		if list == nil {
			splices = append(splices, appendInside(data, meta, applications()))
			break
		}
		at := slices.IndexFunc(list.children, func(e *element) bool { return e.name == "application" && e.attr("name") == app.name })
		if at < 0 {
			splices = append(splices, appendInside(data, list, application(1)))
			break
		}
		ours := list.children[at]
		count, _ := strconv.Atoi(ours.attr("count"))
		updated := setAttrs(data[ours.start:ours.openEnd], "exec", app.exec, "modified", when, "count", strconv.Itoa(max(count, 1)+1))
		splices = append(splices, splice{ours.start, ours.openEnd, string(updated)})
	case info != nil:
		splices = append(splices, appendInside(data, info, metadata()))
	case entry.openEnd == entry.end:
		return nil, errors.New("damaged recent list: empty bookmark element")
	default:
		splices = append(splices, appendInside(data, entry, "<info>"+metadata()+"</info>"))
	}
	return applySplices(data, splices), nil
}

func removeEntry(data []byte, path string) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return data, nil
	}
	root, err := parseXbel(data)
	if err != nil {
		return nil, err
	}
	var splices []splice
	for _, entry := range entriesFor(root, path) {
		from, to := entry.start, entry.end
		for from > 0 && (data[from-1] == ' ' || data[from-1] == '\t') {
			from--
		}
		if to < len(data) && data[to] == '\n' {
			to++
		}
		splices = append(splices, splice{from, to, ""})
	}
	return applySplices(data, splices), nil
}
