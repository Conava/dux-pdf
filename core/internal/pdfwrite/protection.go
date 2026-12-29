package pdfwrite

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Report is what has to be the same in a file and in the one made from it.
type Report struct {
	Annots     []int  // entries on each page, unlisted ones like popups and links included
	Missing    []int  // of these, the ones that are no annotation
	Shared     []bool // whether the page is in the file at several places, so a change shows at all of them
	Shown      []Shown
	Inherits   bool // a page has something from the page tree that it could lose
	Gaps       bool // a page has entries that lead nowhere, which would cost a copy of it more than them
	Encryption string
	Metadata   []StoredMetadata
}

// Inspect reads with pdfcpu, so that PDFium isn't the only judge of what it wrote itself.
func Inspect(ctx context.Context, data source, password string) (Report, error) {
	return sharing(ctx, shareOf(data.Size()), func(ctx context.Context) (Report, error) {
		f, err := read(ctx, data, password, model.LISTINFO)
		if err != nil {
			return Report{}, err
		}
		return f.report()
	})
}

func (f *file) report() (report Report, err error) {
	report.Annots, report.Missing, report.Shared = make([]int, len(f.pages)), make([]int, len(f.pages)), make([]bool, len(f.pages))
	report.Shown = make([]Shown, len(f.pages))
	tree, err := f.branches()
	if err != nil {
		return Report{}, err
	}
	if report.Inherits, err = tree.inherits(); err != nil {
		return Report{}, err
	}
	counter := counter{tree, map[int]Shown{}, map[int]int{}}
	places, counted := map[int]int{}, map[int]int{} // counted has the first page that is the same
	for _, ref := range f.pages {
		places[ref.ObjectNumber.Value()]++
	}
	for page, ref := range f.pages {
		report.Shared[page] = places[ref.ObjectNumber.Value()] > 1
		if first, ok := counted[ref.ObjectNumber.Value()]; ok {
			report.Annots[page], report.Missing[page], report.Shown[page] = report.Annots[first], report.Missing[first], report.Shown[first]
			continue
		}
		d, list, err := f.annots(page)
		if err != nil {
			return Report{}, err
		}
		if report.Shown[page], err = counter.shown(d); err != nil {
			return Report{}, err
		}
		_, gaps, err := f.gapless(d)
		if err != nil {
			return Report{}, err
		}
		dead, err := f.dead(d)
		if err != nil {
			return Report{}, err
		}
		report.Gaps = report.Gaps || gaps || len(dead) > 0
		report.Annots[page] = len(list)
		for _, o := range list {
			found, err := f.Dereference(o)
			if err != nil {
				return Report{}, err
			}
			if leadsNowhere(o, found) {
				report.Missing[page]++
			}
		}
		counted[ref.ObjectNumber.Value()] = page
	}
	if report.Metadata, err = f.metadata(); err != nil {
		return Report{}, err
	}
	if f.Encrypt == nil {
		return report, nil
	}
	d, err := f.EncryptDict()
	if err != nil {
		return Report{}, err
	}
	var b strings.Builder
	err = f.canonical(&b, d, 0)
	report.Encryption = b.String()
	return report, err
}

const maxEncryption = 1 << 20

// Equal objects give the same text, however their strings are written.
func (f *file) canonical(b *strings.Builder, o types.Object, depth int) error {
	if depth > maxDepth {
		return errors.New("encryption dictionary is nested too deeply")
	}
	// An object that is referred to at several places is written at each of them.
	if b.Len() > maxEncryption {
		return fmt.Errorf("%w: its encryption dictionary is too long", ErrTooLarge)
	}
	if err := f.spend(1); err != nil {
		return err
	}
	o, err := f.Dereference(o)
	if err != nil {
		return err
	}
	switch o := o.(type) {
	case types.Dict:
		keys := make([]string, 0, len(o))
		for key := range o {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			b.WriteString("/" + key + " ")
			if err := f.canonical(b, o[key], depth+1); err != nil {
				return err
			}
		}
	case types.StringLiteral:
		raw, err := types.Unescape(o.Value())
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "<%x>", raw)
	case types.HexLiteral:
		b.WriteString("<" + strings.ToLower(o.Value()) + ">")
	case nil:
		b.WriteString("null ")
	default:
		b.WriteString(o.PDFString() + " ")
	}
	return nil
}

// WithEncryptionObject returns nil when there is nothing to change. The encryption dictionary may legally stand in the
// trailer itself. pdfcpu then takes the file for one without encryption, and PDFium writes a reference to an object it
// leaves out.
func WithEncryptionObject(data *io.SectionReader) (*io.SectionReader, error) {
	t, err := lastTrailer(data)
	if err != nil {
		return nil, err
	}
	dict, ok := t.entries["Encrypt"]
	if !ok || !bytes.HasPrefix(dict, []byte("<<")) {
		return nil, nil
	}
	number, err := strconv.Atoi(string(t.entries["Size"]))
	if err != nil || number < 1 {
		return nil, errors.New("trailer has no usable size")
	}
	var b bytes.Buffer
	b.WriteByte('\n')
	place := func() int64 { return data.Size() + int64(b.Len()) - t.header }
	object := place()
	fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", number, dict)
	start := place()

	kept := t.kept("Encrypt", "Size")
	if t.stream {
		rows := append(binary.BigEndian.AppendUint64([]byte{1}, uint64(object)), 0, 0)
		// The stream doesn't list itself, or PDFium would copy it into a file that is written anew.
		fmt.Fprintf(&b, "%d 0 obj\n<</Type/XRef/W[1 8 2]/Index[%d 1]/Length %d/Size %d/Prev %d/Encrypt %d 0 R%s>>\nstream\n%s\nendstream\nendobj\n",
			number+1, number, len(rows), number+2, t.offset, number, kept, rows)
	} else {
		fmt.Fprintf(&b, "xref\n%d 1\n%010d 00000 n \ntrailer\n<</Size %d/Prev %d/Encrypt %d 0 R%s>>\n",
			number, object, number+1, t.offset, number, kept)
	}
	fmt.Fprintf(&b, "startxref\n%d\n%%%%EOF\n", start)
	return joined(data, b.Bytes()), nil
}

// kept are the entries that a trailer behind this one repeats, without those named here.
func (t *trailer) kept(without ...string) []byte {
	without = append(without, "Prev", "XRefStm")
	if t.stream {
		without = append(without, "Type", "W", "Index", "Filter", "DecodeParms", "Length", "DL")
	}
	var kept bytes.Buffer
	for _, key := range t.keys {
		if !slices.Contains(without, key) {
			fmt.Fprintf(&kept, "/%s %s", key, t.entries[key])
		}
	}
	return kept.Bytes()
}

func joined(data *io.SectionReader, tail []byte) *io.SectionReader {
	return io.NewSectionReader(extended{data, tail}, 0, data.Size()+int64(len(tail)))
}

type extended struct {
	file *io.SectionReader
	tail []byte
}

func (e extended) ReadAt(p []byte, at int64) (n int, err error) {
	if at < e.file.Size() {
		n, err = e.file.ReadAt(p[:min(int64(len(p)), e.file.Size()-at)], at)
		if err != nil && !errors.Is(err, io.EOF) || n == len(p) {
			return n, err
		}
	}
	from := at + int64(n) - e.file.Size()
	if from >= int64(len(e.tail)) {
		return n, io.EOF
	}
	n += copy(p[n:], e.tail[from:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// trailer is the one startxref leads to, with its values as they stand in the file.
type trailer struct {
	header, offset int64 // of the header in the file, and of the cross-references behind it
	end            int64 // of the dictionary, in the file
	stream         bool
	keys           []string
	entries        map[string][]byte
}

const (
	headerSearch = 1024
	endSearch    = 2048
	maxTable     = 256 << 20
)

func lastTrailer(data source) (trailer, error) {
	t, err := startOf(data)
	if err == nil {
		_, err = t.load(data, maxTable)
	}
	return t, err
}

// startOf finds the header, and where the newest cross-references are.
func startOf(data source) (trailer, error) {
	var t trailer
	head, err := part(data, 0, headerSearch)
	if err != nil {
		return t, err
	}
	t.header = int64(max(bytes.Index(head, []byte("%PDF-")), 0))
	end, err := part(data, max(data.Size()-endSearch, 0), endSearch)
	if err != nil {
		return t, err
	}
	at := bytes.LastIndex(end, []byte("startxref"))
	if at < 0 {
		return t, errors.New("file has no startxref")
	}
	fields := bytes.Fields(end[at+len("startxref"):])
	if len(fields) == 0 {
		return t, errors.New("startxref has no offset")
	}
	if t.offset, err = strconv.ParseInt(string(fields[0]), 10, 64); err != nil || t.offset < 0 {
		return t, errors.New("startxref has no usable offset")
	}
	return t, nil
}

// load returns the text from the offset to the end of the dictionary or further, but no more than limit.
func (t *trailer) load(data io.ReaderAt, limit int64) ([]byte, error) {
	for size := int64(1 << 10); ; size *= 4 {
		text, err := part(data, t.header+t.offset, size)
		if err != nil {
			return nil, err
		}
		rest, err := t.parse(text)
		if err == nil {
			t.end = t.header + t.offset + int64(len(text)-len(rest))
			return text, nil
		}
		if size >= limit || int64(len(text)) < size {
			return nil, err
		}
	}
}

// Fewer than size bytes mean that the file ends there.
func part(data io.ReaderAt, at, size int64) ([]byte, error) {
	if at < 0 {
		return nil, errors.New("place before the start of the file")
	}
	var b bytes.Buffer
	_, err := b.ReadFrom(io.NewSectionReader(data, at, size))
	return b.Bytes(), err
}

// parse returns the text behind the dictionary.
func (t *trailer) parse(text []byte) ([]byte, error) {
	text = trimSpace(text)
	if bytes.HasPrefix(text, []byte("xref")) {
		at := bytes.Index(text, []byte("trailer"))
		if at < 0 {
			return nil, errors.New("cross-reference table has no trailer")
		}
		text = text[at+len("trailer"):]
	} else {
		header := objectStart.Find(text)
		if header == nil {
			return nil, errors.New("no cross-references where the file says")
		}
		t.stream = true
		text = text[len(header):]
	}
	text = trimSpace(text)
	if !bytes.HasPrefix(text, []byte("<<")) {
		return nil, errors.New("no trailer dictionary")
	}
	return t.dictionary(text)
}

func (t *trailer) dictionary(text []byte) ([]byte, error) {
	errDamaged := errors.New("trailer dictionary is damaged or cut off")
	t.keys, t.entries = nil, map[string][]byte{}
	for text = trimSpace(text[2:]); !bytes.HasPrefix(text, []byte(">>")); text = trimSpace(text) {
		size := objectSize(text)
		if size == 0 || text[0] != '/' {
			return nil, errDamaged
		}
		key := string(text[1:size])
		text = trimSpace(text[size:])
		if size = objectSize(text); size == 0 {
			return nil, errDamaged
		}
		if _, twice := t.entries[key]; !twice {
			t.keys = append(t.keys, key)
		}
		t.entries[key] = text[:size]
		text = text[size:]
	}
	return text[2:], nil
}

const (
	spaces     = "\x00\t\n\f\r "
	delimiters = spaces + "()<>[]{}/%"
)

// Comments go as well.
func trimSpace(text []byte) []byte {
	for {
		text = bytes.TrimLeft(text, spaces)
		if len(text) == 0 || text[0] != '%' {
			return text
		}
		end := bytes.IndexAny(text, "\r\n")
		if end < 0 {
			return nil
		}
		text = text[end:]
	}
}

// The size is 0 when the object doesn't end.
func objectSize(text []byte) int {
	switch {
	case len(text) == 0:
		return 0
	case bytes.HasPrefix(text, []byte("<<")), text[0] == '[':
		return containerSize(text)
	case text[0] == '(':
		return stringSize(text)
	case text[0] == '<':
		return bytes.IndexByte(text, '>') + 1
	}
	if m := reference.Find(text); m != nil {
		return len(m)
	}
	return bytes.IndexAny(text[1:], delimiters) + 1
}

func containerSize(text []byte) int {
	open := 0
	for at := 0; at < len(text); {
		size := 1
		switch rest := text[at:]; {
		case bytes.HasPrefix(rest, []byte("<<")):
			open++
			size = 2
		case bytes.HasPrefix(rest, []byte(">>")):
			open--
			size = 2
		case rest[0] == '[':
			open++
		case rest[0] == ']':
			open--
		case rest[0] == '(', rest[0] == '<':
			if size = objectSize(rest); size == 0 {
				return 0
			}
		case rest[0] == '%':
			size = len(rest) - len(trimSpace(rest))
		}
		at += size
		if open == 0 {
			return at
		}
	}
	return 0
}

func stringSize(text []byte) int {
	open := 0
	for at := 0; at < len(text); at++ {
		switch text[at] {
		case '\\':
			at++
		case '(':
			open++
		case ')':
			if open--; open == 0 {
				return at + 1
			}
		}
	}
	return 0
}
