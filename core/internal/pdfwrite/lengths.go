package pdfwrite

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Conava/dux-pdf/core/internal/engine"
)

// Some programs leave the /Length of streams out. A reader then has to guess where the data ends, and takes a line
// break that is the last byte of encrypted data for one that stands behind it: pdfcpu cuts all of them and can't
// decrypt what is left, and PDFium takes "\r\n" for one break and loses the last block without saying so. Both get to
// see such a file with an addition that states the lengths, which is never saved.

func init() { engine.Restate = forPDFium }

// forPDFium gives the file as it is, or with the addition when it needs one. It only looks at encrypted files.
func forPDFium(data io.ReaderAt, size int64) (io.ReaderAt, int64) {
	file := io.NewSectionReader(data, 0, size)
	ctx, cancel := context.WithTimeout(context.Background(), parseLimit)
	defer cancel()
	var view source
	err := guarded(func() error {
		last, err := lastTrailer(file)
		if err != nil || last.entries["Encrypt"] == nil {
			return err
		}
		// Finding the objects takes long with many of them, and reading through the file takes long with a large one.
		if objects, err := strconv.Atoi(string(last.entries["Size"])); err != nil || objects > walkedObjects {
			if stated, err := statesLengths(ctx, file, size); stated || err != nil {
				return err
			}
		}
		if usesAES(ctx, file, last) {
			view, _, _ = withLengths(ctx, file)
		}
		return nil
	})
	if err != nil || view == nil {
		return data, size
	}
	return view, view.Size()
}

const (
	walkedObjects = 1000
	scanBlock     = 1 << 20
)

// statesLengths reads through the file for the keyword "stream" and says whether the dictionary in front of each one
// has a /Length of its own. It is much faster than finding the objects, and false whenever in doubt.
func statesLengths(ctx context.Context, data io.ReaderAt, size int64) (bool, error) {
	var next atomic.Int64
	var doubt atomic.Bool
	var failed error
	var once sync.Once
	var workers sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), 8) {
		workers.Go(func() {
			// A block comes with what is in front of it, where the dictionary can be, and what follows a keyword.
			text := make([]byte, maxStreamDict+scanBlock+len("stream"))
			for !doubt.Load() {
				start := next.Add(scanBlock) - scanBlock
				if start >= size {
					return
				}
				from := max(start-maxStreamDict, 0)
				part := text[:min(start+scanBlock+int64(len("stream")), size)-from]
				err := ctx.Err()
				if err == nil {
					if _, err = data.ReadAt(part, from); errors.Is(err, io.EOF) {
						err = nil
					}
				}
				if err != nil {
					once.Do(func() { failed = err })
					doubt.Store(true)
					return
				}
				if !allStated(part, int(start-from)) {
					doubt.Store(true)
				}
			}
		})
	}
	workers.Wait()
	return !doubt.Load(), failed
}

// allStated looks at the keywords that start in the block of text that begins at at.
func allStated(text []byte, at int) bool {
	for ; ; at++ {
		i := bytes.Index(text[at:], []byte("stream"))
		if i < 0 || at+i >= len(text)-len("stream") {
			return true
		}
		if at += i; !stated(text[:at], text[at+len("stream")]) {
			return false
		}
	}
}

// stated is true when the "stream" behind before, followed by next, is not the start of data without a length.
func stated(before []byte, next byte) bool {
	if bytes.HasSuffix(before, []byte("end")) || next != '\r' && next != '\n' && next != ' ' {
		return true
	}
	if !bytes.HasSuffix(bytes.TrimRight(before, " \t\r\n\f\x00"), []byte(">>")) {
		return false
	}
	at := bytes.LastIndex(before, []byte("/Length"))
	if at < 0 {
		return false
	}
	rest := before[at+len("/Length"):]
	// Only the end of its own dictionary may follow, apart from nested ones that open and close.
	return len(rest) > 0 && bytes.IndexByte([]byte(" \t\r\n"), rest[0]) >= 0 &&
		!bytes.Contains(rest, []byte("obj")) && !bytes.Contains(rest, []byte("stream")) &&
		bytes.Count(rest, []byte(">>"))-bytes.Count(rest, []byte("<<")) == 1
}

func usesAES(ctx context.Context, data source, last trailer) bool {
	dict := last.entries["Encrypt"]
	if reference.Match(dict) {
		number, err := strconv.Atoi(string(bytes.Fields(dict)[0]))
		if err != nil {
			return false
		}
		read := &metered{source: data, ctx: ctx, left: fewRead + 8*data.Size()}
		listed := sized(objectLimit(data.Size()))
		if _, err := listed.follow(read); err != nil {
			return false
		}
		if dict, err = part(read, last.header+listed.byNumber[number].at, maxStreamDict); err != nil {
			return false
		}
		dict, _, _ = bytes.Cut(dict, []byte("endobj"))
	}
	return bytes.Contains(dict, []byte("/AESV2")) || bytes.Contains(dict, []byte("/AESV3"))
}

const (
	// AES gives whole blocks, which tells a line break of the data from the one behind it.
	cipherBlock = 16

	maxStreamDict = 64 << 10
	maxRestated   = 4 << 20 // bytes of the addition that are not stream data
)

// cutShort is in the error when pdfcpu has encrypted data that lost bytes.
const cutShort = "decrypt stream content"

// withLengths returns the file with an addition that writes the streams again which pdfcpu would cut short, and where
// the file's own cross-references are. There is nothing to return when it has no such stream.
func withLengths(ctx context.Context, data source) (view source, prev int64, ok bool) {
	last, err := lastTrailer(data)
	if err != nil {
		return nil, 0, false
	}
	read := &metered{source: data, ctx: ctx, left: fewRead + 8*data.Size()}
	listed := sized(objectLimit(data.Size()))
	if _, err := listed.follow(read); err != nil {
		return nil, 0, false
	}

	joined := &spliced{}
	joined.add(data, 0, data.Size())
	var text bytes.Buffer
	text.WriteByte('\n')
	written, restatedData := 0, int64(0)
	flush := func() {
		written += text.Len()
		joined.add(bytes.NewReader(bytes.Clone(text.Bytes())), 0, int64(text.Len()))
		text.Reset()
	}
	place := func() int64 { return joined.size + int64(text.Len()) - last.header }
	var places []restatedAt
	for _, number := range slices.Sorted(maps.Keys(listed.byNumber)) {
		found := listed.byNumber[number]
		if !found.used || found.packed || found.at <= 0 {
			continue
		}
		s, err := lengthless(read, last.header+found.at)
		if ctx.Err() != nil || errors.Is(err, ErrTooLarge) {
			return nil, 0, false
		}
		if err != nil || s == nil {
			continue
		}
		places = append(places, restatedAt{number, s.generation, place()})
		fmt.Fprintf(&text, "%d %d obj\n%s/Length %d>>\nstream\n", number, s.generation, s.entries, s.length)
		flush()
		joined.add(data, s.at, s.length)
		text.WriteString("\nendstream\nendobj\n")
		// Streams that lie inside of each other would make the view many times the file.
		if restatedData += s.length; written+32*len(places) > maxRestated || restatedData > data.Size() {
			return nil, 0, false
		}
	}
	if len(places) == 0 {
		return nil, 0, false
	}
	if err := writeCrossReferences(&text, last, places, place()); err != nil {
		return nil, 0, false
	}
	flush()
	return io.NewSectionReader(joined, 0, joined.size), last.offset, true
}

type restatedAt struct {
	number, generation int
	at                 int64
}

// writeCrossReferences ends an addition that starts at start, in the style of the file, which PDFium expects.
func writeCrossReferences(text *bytes.Buffer, last trailer, places []restatedAt, start int64) error {
	size, err := strconv.Atoi(string(last.entries["Size"]))
	if err != nil {
		return err
	}
	if !last.stream {
		text.WriteString("xref\n")
		for _, p := range places {
			fmt.Fprintf(text, "%d 1\n%010d %05d n \n", p.number, p.at, p.generation)
		}
		fmt.Fprintf(text, "trailer\n<<%s/Size %d/Prev %d>>\n", last.kept("Size"), size, last.offset)
	} else {
		var rows []byte
		var index strings.Builder
		// The stream doesn't list itself, or PDFium would copy it into a file that is written anew.
		for _, p := range places {
			fmt.Fprintf(&index, "%d 1 ", p.number)
			rows = append(rows, 1)
			rows = binary.BigEndian.AppendUint64(rows, uint64(p.at))
			rows = binary.BigEndian.AppendUint16(rows, uint16(p.generation))
		}
		fmt.Fprintf(text, "%d 0 obj\n<</Type/XRef/W[1 8 2]/Index[%s]/Length %d/Size %d/Prev %d%s>>\nstream\n%s\nendstream\nendobj\n",
			size, index.String(), len(rows), size+1, last.offset, last.kept("Size"), rows)
	}
	fmt.Fprintf(text, "startxref\n%d\n%%%%EOF\n", start)
	return nil
}

// restated is a stream that has to be written again.
type restated struct {
	generation int
	entries    []byte // of its dictionary, without the end
	at, length int64  // of its data
}

// lengthless returns nil for an object that pdfcpu reads right.
func lengthless(data source, at int64) (*restated, error) {
	for size := int64(256); ; size *= 4 {
		text, err := part(data, at, size)
		if err != nil {
			return nil, err
		}
		more := int64(len(text)) == size && size < maxStreamDict
		rest := trimSpace(text)
		header := objectStart.Find(rest)
		if header == nil {
			return nil, nil
		}
		rest = trimSpace(rest[len(header):])
		if !bytes.HasPrefix(rest, []byte("<<")) {
			return nil, nil
		}
		closed := containerSize(rest)
		if closed == 0 || len(trimSpace(rest[closed:])) < len("stream \r\n") {
			if more {
				continue
			}
			if closed == 0 {
				return nil, nil
			}
		}
		after, found := bytes.CutPrefix(trimSpace(rest[closed:]), []byte("stream"))
		if !found {
			return nil, nil
		}
		var d trailer
		if _, err := d.dictionary(rest[:closed]); err != nil || d.entries["Length"] != nil {
			return nil, err
		}
		after = bytes.TrimLeft(after, " ")
		switch {
		case bytes.HasPrefix(after, []byte("\r\n")):
			after = after[2:]
		case bytes.HasPrefix(after, []byte("\n")), bytes.HasPrefix(after, []byte("\r")):
			after = after[1:]
		}
		s := &restated{entries: rest[:closed-2], at: at + int64(len(text)-len(after))}
		if s.generation, err = strconv.Atoi(string(bytes.Fields(header)[1])); err != nil {
			return nil, err
		}
		length, ok, err := lengthInBlocks(data, s.at, data.Size())
		if err != nil || !ok || length == 0 {
			return nil, err
		}
		// Only data that ends in a line break loses anything.
		end, err := part(data, s.at+length-1, 1)
		if err != nil || !bytes.ContainsAny(end, "\r\n") {
			return nil, err
		}
		s.length = length
		return s, nil
	}
}

// lengthInBlocks looks for the end of the data that starts at at. ok is false when no line break in front of it, or
// none at all, leaves whole blocks.
func lengthInBlocks(data io.ReaderAt, at, size int64) (length int64, ok bool, err error) {
	const marker = "endstream"
	block := make([]byte, 32<<10)
	// The two bytes before the marker stay, also when it starts a block.
	kept, from := 0, at
	// Most streams are short, and what is read counts against a limit.
	for chunk := int64(512); from < size; chunk = min(4*chunk, int64(len(block))) {
		most := int64(kept) + min(chunk, int64(len(block)-kept), size-from)
		n, err := data.ReadAt(block[kept:most], from)
		if err != nil && !errors.Is(err, io.EOF) {
			return 0, false, err
		}
		if n == 0 {
			break
		}
		from += int64(n)
		found := block[:kept+n]
		if i := bytes.Index(found, []byte(marker)); i >= 0 {
			end := from - int64(len(found)) + int64(i) - at
			before := found[:i]
			for _, eol := range []string{"\r\n", "\n", "\r", ""} {
				if length = end - int64(len(eol)); bytes.HasSuffix(before, []byte(eol)) && length%cipherBlock == 0 {
					return length, true, nil
				}
			}
			return 0, false, nil
		}
		kept = copy(block, found[max(0, len(found)-len(marker)-1):])
	}
	return 0, false, nil
}

// spliced reads pieces of other data as if they were one.
type spliced struct {
	pieces []*io.SectionReader
	ends   []int64
	size   int64
}

func (s *spliced) add(data io.ReaderAt, at, length int64) {
	s.size += length
	s.pieces = append(s.pieces, io.NewSectionReader(data, at, length))
	s.ends = append(s.ends, s.size)
}

func (s *spliced) ReadAt(p []byte, at int64) (n int, err error) {
	i, found := slices.BinarySearch(s.ends, at)
	if found {
		i++
	}
	for ; i < len(s.pieces) && n < len(p); i++ {
		piece := s.pieces[i]
		read, err := piece.ReadAt(p[n:], at+int64(n)-(s.ends[i]-piece.Size()))
		n += read
		if err != nil && !errors.Is(err, io.EOF) {
			return n, err
		}
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}
