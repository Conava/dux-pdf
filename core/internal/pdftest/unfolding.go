package pdftest

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"strings"
)

type compressed struct {
	file, table bytes.Buffer
	count       int
}

func newCompressed() *compressed { return newCompressedWith("") }

func newCompressedWith(pageEntries string) *compressed {
	c := &compressed{}
	c.file.WriteString("%PDF-1.7\n")
	c.entry(0, 0, 0)
	c.object("<</Type/Catalog/Pages 2 0 R>>")
	c.object("<</Type/Pages/Count 1/Kids[3 0 R]>>")
	c.object("<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]" + pageEntries + ">>")
	return c
}

func (c *compressed) entry(kind byte, at, index int) {
	c.table.WriteByte(kind)
	c.table.Write(binary.BigEndian.AppendUint32(nil, uint32(at)))
	c.table.Write(binary.BigEndian.AppendUint16(nil, uint16(index)))
	c.count++
}

func (c *compressed) object(content string) int {
	at := c.file.Len()
	fmt.Fprintf(&c.file, "%d 0 obj\n%s\nendobj\n", c.count, content)
	c.entry(1, at, 0)
	return at
}

func (c *compressed) stream(entries string, data []byte) int {
	var packed bytes.Buffer
	z := zlib.NewWriter(&packed)
	_, _ = z.Write(data)
	_ = z.Close()
	return c.object(fmt.Sprintf("<<%s/Length %d/Filter/FlateDecode>>\nstream\n%s\nendstream", entries, packed.Len(), packed.Bytes()))
}

func (c *compressed) objects(first int, content []string) int {
	var head, body strings.Builder
	for i, object := range content {
		fmt.Fprintf(&head, "%d %d ", first+i, body.Len())
		body.WriteString(object + " ")
	}
	return c.stream(fmt.Sprintf("/Type/ObjStm/N %d/First %d", len(content), head.Len()), []byte(head.String()+body.String()))
}

func (c *compressed) finish() []byte {
	// The table lists itself as well.
	start := c.file.Len()
	c.entry(1, start, 0)
	number, table := c.count-1, bytes.Clone(c.table.Bytes())
	c.count = number
	c.stream(fmt.Sprintf("/Type/XRef/W[1 4 2]/Size %d/Root 1 0 R", number+1), table)
	fmt.Fprintf(&c.file, "startxref\n%d\n%%%%EOF\n", start)
	return c.file.Bytes()
}

// Unfolding is a file of about 10 KB in which each of many cross-reference entries leads to the same object.
func Unfolding(entries int) []byte {
	c := newCompressed()
	for range entries {
		c.entry(1, len("%PDF-1.7\n"), 0)
	}
	return c.finish()
}

// UnfoldingStreams is a small file with many entries for one stream that claims to hold many objects.
func UnfoldingStreams(entries, objects int) []byte {
	c := newCompressed()
	at := c.objects(c.count, slicesOf("<<>>", objects))
	first := c.count - 1
	for range entries - 1 {
		c.entry(1, at, 0)
	}
	for i := range entries {
		c.entry(2, first+i, 0)
	}
	return c.finish()
}

func slicesOf(s string, count int) []string {
	list := make([]string, count)
	for i := range list {
		list[i] = s
	}
	return list
}

func ManyObjects(count int, packed bool) []byte {
	object := func(i int) string {
		return fmt.Sprintf("<</Type/StructElem/S/P/P %d 0 R/Pg 3 0 R/K %d/Alt(Paragraph %x of the text)>>", 4+i/2, i, uint32(i)*2654435761)
	}
	if !packed {
		d := newDocument()
		d.page(595, 842, "", text("F1", 12, 60, 700, "One page"))
		for i := range count {
			d.add("%s", object(i))
		}
		return d.finish("")
	}
	const perStream = 200
	c := newCompressed()
	for from := 0; from < count; from += perStream {
		content := make([]string, min(perStream, count-from))
		for i := range content {
			content[i] = object(from + i)
		}
		number := c.count
		c.objects(number+1, content)
		for i := range content {
			c.entry(2, number, i)
		}
	}
	return c.finish()
}

// Overlapping is a small file in which each object goes on to the end of the last one.
func Overlapping(objects int) []byte {
	c := newCompressed()
	for range objects {
		at := c.file.Len()
		fmt.Fprintf(&c.file, "%d 0 obj ", c.count)
		c.entry(1, at, 0)
	}
	c.file.WriteString("null\nendobj\n")
	return c.finish()
}

// Claiming is a small file with streams that each hold many objects, of which the file uses one.
func Claiming(streams, objects int) []byte {
	c := newCompressed()
	for range streams {
		number := c.count
		head := strings.Repeat(fmt.Sprintf("%d 0 ", number+1), objects)
		c.stream(fmt.Sprintf("/Type/ObjStm/N %d/First %d", objects, len(head)), []byte(head+"<<>>"))
		c.entry(2, number, 0)
	}
	return c.finish()
}

// LongList is a small file whose page has a packed list of annotations with this many entries.
func LongList(annots int) []byte {
	c := newCompressedWith("/Annots 5 0 R")
	c.objects(5, []string{"[" + strings.Repeat("1 ", annots) + "]"})
	c.entry(2, 4, 0)
	return c.finish()
}

// List says how the shared filter list of SharedFilters is written.
type List int

const (
	Plain   List = iota
	Packed       // in a stream of objects
	Escaped      // plain, with an escape in the name of the key and a comment behind it
)

// SharedFilters is a file in which many streams use one list of this many filters.
func SharedFilters(streams, filters int, list List) []byte {
	c := newCompressed()
	content := "[" + strings.Repeat("/FlateDecode ", filters) + "]"
	number, key := c.count, "/Filter"
	switch list {
	case Packed:
		number++
		holder := c.count
		c.objects(number, []string{content})
		c.entry(2, holder, 0)
	case Escaped:
		c.object(content)
		key = "/F#69lter%a comment\n"
	default:
		c.object(content)
	}
	for range streams {
		c.object(fmt.Sprintf("<<%s %d 0 R/Length 0>>\nstream\n\nendstream", key, number))
	}
	return c.finish()
}

// FreeEntries is a tiny file whose table lists this many free objects.
func FreeEntries(count int) []byte {
	c := newCompressed()
	for range count {
		c.entry(0, 0, 0)
	}
	return c.finish()
}

// WideRows is a file of pad bytes whose stream of cross-references unfolds into rows of 24 bytes for the numbers below
// listed, all of them zero, repeats times.
func WideRows(pad, listed, repeats int) []byte {
	var f, packed bytes.Buffer
	f.WriteString("%PDF-1.7\n1 0 obj\n<</Type/Catalog/Pages 2 0 R>>\nendobj\n2 0 obj\n<</Type/Pages/Count 0/Kids[]>>\nendobj\n")
	for f.Len() < pad {
		f.WriteString("%" + strings.Repeat("x", 1<<20) + "\n")
	}
	start := f.Len()
	w := zlib.NewWriter(&packed)
	block := make([]byte, 1<<20)
	for left := 24 * listed * repeats; left > 0; left -= len(block) {
		_, _ = w.Write(block[:min(left, len(block))])
	}
	_ = w.Close()
	fmt.Fprintf(&f, "3 0 obj\n<</Type/XRef/W[8 8 8]/Index[%s]/Size %d/Root 1 0 R/Length %d/Filter/FlateDecode>>\nstream\n",
		strings.Repeat(fmt.Sprintf("0 %d ", listed), repeats), listed, packed.Len())
	f.Write(packed.Bytes())
	fmt.Fprintf(&f, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", start)
	return f.Bytes()
}
