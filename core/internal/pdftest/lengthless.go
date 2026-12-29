package pdftest

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// The fixtures here are encrypted with AES and leave the length of streams out, as some programs write them. Among
// their encrypted streams some end in a line feed and some in a carriage return, which a reader can take for the line
// break behind them. At least one starts with "%" and has no line break: Poppler can take it for a comment and show the
// stream as empty, so what it finds in such a file proves nothing.

// Lengthless is Buttons like that, protected so that filling in is all that is allowed.
func Lengthless() []byte {
	const mayFill = model.PermissionFlags(1 << 8)
	return lengthless(buttons(1000, unsigned), model.PermissionsNone|mayFill, 256, false)
}

// LengthlessOpen is Lengthless that allows everything.
func LengthlessOpen() []byte {
	return lengthless(buttons(1000, unsigned), model.PermissionsAll, 256, false)
}

const (
	lengthlessPages = 2
	lengthlessWords = 600 // of a page, each in a content stream of its own
)

// LengthlessContents are the content streams of the pages of LengthlessText.
func LengthlessContents() [][]string {
	pages := make([][]string, lengthlessPages)
	for p := range pages {
		for i := range lengthlessWords {
			pages[p] = append(pages[p], fmt.Sprintf("BT /F1 4 Tf %d %d Td (p%dw%d) Tj ET", 30+i%10*55, 810-i/10*13, p+1, i))
		}
	}
	return pages
}

// LengthlessText has pages of words. bits is the length of the key, and with xrefStreams the file has its
// cross-references and objects in streams.
func LengthlessText(permissions model.PermissionFlags, bits int, xrefStreams bool) []byte {
	d := newDocument()
	for _, contents := range LengthlessContents() {
		var refs strings.Builder
		for _, content := range contents {
			fmt.Fprintf(&refs, "%d 0 R ", d.stream("", content))
		}
		d.kids = append(d.kids, d.add("<</Type/Page/Parent %d 0 R/MediaBox[0 0 595 842]/Resources<</Font<</F1 %d 0 R>>>>/Contents[%s]>>",
			d.tree, d.regular, refs.String()))
	}
	return lengthless(d.finish(""), permissions, bits, xrefStreams)
}

var statedLength = regexp.MustCompile(`/Length (\d+)`)

func lengthless(plain []byte, permissions model.PermissionFlags, bits int, xrefStreams bool) []byte {
	// pdfcpu only encrypts into cross-reference streams what already has them.
	if xrefStreams {
		conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
		if err != nil {
			panic(fmt.Sprintf("lengthless fixture: %v", err))
		}
		var out bytes.Buffer
		if err := api.Optimize(context.Background(), bytes.NewReader(plain), &out, conf, nil); err != nil {
			panic(fmt.Sprintf("lengthless fixture: %v", err))
		}
		plain = out.Bytes()
	}
	for range 50 {
		conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
		if err != nil {
			panic(fmt.Sprintf("lengthless fixture: %v", err))
		}
		conf.OwnerPW = OwnerPassword
		conf.EncryptUsingAES, conf.EncryptKeyLength = true, bits
		conf.Permissions = permissions
		conf.WriteObjectStream, conf.WriteXRefStream = xrefStreams, xrefStreams
		var out bytes.Buffer
		if err := api.Encrypt(context.Background(), bytes.NewReader(plain), &out, conf); err != nil {
			panic(fmt.Sprintf("lengthless fixture: %v", err))
		}
		data := out.Bytes()
		if bytes.Contains(data, []byte("/XRef")) != xrefStreams {
			panic("lengthless fixture: the cross-references are not as asked for")
		}
		ends, comment := map[byte]bool{}, false
		var stated [][]int // of streams, since the encryption dictionary has a length too
		for _, found := range statedLength.FindAllSubmatchIndex(data, -1) {
			rest := data[found[1]:]
			at := bytes.Index(rest, []byte("stream\n"))
			if end := bytes.Index(rest, []byte("endobj")); at < 0 || end >= 0 && end < at {
				continue
			}
			dict := data[bytes.LastIndex(data[:found[0]], []byte(" obj")) : found[1]+at]
			// Without its length the cross-reference stream is more than other readers put up with.
			if bytes.Contains(dict, []byte("/XRef")) {
				continue
			}
			length, _ := strconv.Atoi(string(data[found[2]:found[3]]))
			if !bytes.Contains(dict, []byte("/ObjStm")) {
				stream := rest[at+len("stream\n"):][:length]
				ends[stream[length-1]] = true
				comment = comment || stream[0] == '%' && !bytes.ContainsAny(stream, "\r\n")
			}
			stated = append(stated, found)
		}
		if ends['\n'] && ends['\r'] && comment {
			// Spaces in their place leave every offset as it is.
			for _, found := range stated {
				copy(data[found[0]:found[1]], bytes.Repeat([]byte(" "), found[1]-found[0]))
			}
			return data
		}
	}
	panic("lengthless fixture: no streams with the bytes that are needed")
}
