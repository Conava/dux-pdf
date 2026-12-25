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
