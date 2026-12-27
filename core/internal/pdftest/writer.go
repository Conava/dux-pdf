// Package pdftest generates the PDF files the tests run on.
package pdftest

import (
	"bytes"
	"fmt"
	"strings"
)

type writer struct {
	objects []string
}

func (w *writer) add(format string, args ...any) int {
	w.objects = append(w.objects, fmt.Sprintf(format, args...))
	return len(w.objects)
}

// reserve allows references in both directions.
func (w *writer) reserve() int { return w.add("null") }

func (w *writer) set(number int, format string, args ...any) {
	w.objects[number-1] = fmt.Sprintf(format, args...)
}

func (w *writer) stream(dict, data string) int {
	return w.add("<<%s/Length %d>>\nstream\n%s\nendstream", dict, len(data), data)
}

// bytes writes the catalog last, so a file cut off anywhere has lost it.
func (w *writer) bytes(catalog int, trailer string) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, len(w.objects))
	write := func(i int) {
		offsets[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, w.objects[i])
	}
	for i := range w.objects {
		if i != catalog-1 {
			write(i)
		}
	}
	write(catalog - 1)
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<</Size %d/Root %d 0 R%s>>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, catalog, trailer, start)
	return out.Bytes()
}

type document struct {
	info string // more entries of the document information
	writer
	tree, catalog, regular, bold int
	kids                         []int
}

func newDocument() *document {
	d := &document{}
	d.catalog = d.reserve()
	d.tree = d.reserve()
	d.regular = d.add("<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>")
	d.bold = d.add("<</Type/Font/Subtype/Type1/BaseFont/Helvetica-Bold/Encoding/WinAnsiEncoding>>")
	return d
}

func (d *document) page(width, height float64, attributes, content string) int {
	stream := d.stream("", content)
	page := d.add("<</Type/Page/Parent %d 0 R/MediaBox[0 0 %g %g]/Resources<</Font<</F1 %d 0 R/F2 %d 0 R>>>>/Contents %d 0 R%s>>",
		d.tree, width, height, d.regular, d.bold, stream, attributes)
	d.kids = append(d.kids, page)
	return page
}

func (d *document) finish(catalog string) []byte {
	return d.finishCount(len(d.kids), catalog)
}

func (d *document) finishCount(count int, catalog string) []byte {
	refs := make([]string, len(d.kids))
	for i, kid := range d.kids {
		refs[i] = fmt.Sprintf("%d 0 R", kid)
	}
	d.set(d.tree, "<</Type/Pages/Count %d/Kids[%s]>>", count, strings.Join(refs, " "))
	d.set(d.catalog, "<</Type/Catalog/Pages %d 0 R%s>>", d.tree, catalog)
	info := d.add("<</Title(Test document)/Author(Test Author)/Producer(pdftest)/CreationDate(D:20260102030405Z)%s>>", d.info)
	return d.bytes(d.catalog, fmt.Sprintf("/Info %d 0 R", info))
}

func text(font string, size, x, y float64, s string) string {
	s = strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`).Replace(s)
	return fmt.Sprintf("BT /%s %g Tf %g %g Td (%s) Tj ET\n", font, size, x, y, s)
}
