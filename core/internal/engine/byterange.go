package engine

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

const (
	maxRanges   = 1000
	maxGapBytes = 64 << 20 // of all signatures of a file
	gapMargin   = 64
)

// gapReader looks at what signatures leave out of the bytes they cover.
type gapReader struct {
	src  *Source
	left int64
}

// misfit says that a signature with this /ByteRange can't be valid: the part it leaves out has to be its own
// /Contents, and that isn't there any more once the file was written anew. Everything else counts as fitting, also what
// can't be told.
func (g *gapReader) misfit(ranges []int) (bool, error) {
	if len(ranges) < 4 || len(ranges)%2 != 0 || len(ranges) > maxRanges {
		return false, nil
	}
	header, err := g.header()
	if err != nil {
		return false, err
	}
	// Some programs count from the header instead of the start of the file.
	for _, start := range slices.Compact([]int64{0, header}) {
		fits, err := g.fits(ranges, start)
		if err != nil || fits {
			return false, err
		}
	}
	return true, nil
}

func (g *gapReader) header() (int64, error) {
	head := make([]byte, min(g.src.size, headerSearch))
	if _, err := g.src.reader.ReadAt(head, 0); err != nil && !errors.Is(err, io.EOF) {
		return 0, err
	}
	return int64(max(0, bytes.Index(head, []byte("%PDF-")))), nil
}

func (g *gapReader) fits(ranges []int, start int64) (bool, error) {
	end := int64(0)
	var gaps [][2]int64
	for i := 0; i < len(ranges); i += 2 {
		from, length := int64(ranges[i]), int64(ranges[i+1])
		if from < end || length < 0 || from > g.src.size || length > g.src.size-from-start {
			return false, nil
		}
		if i > 0 {
			gaps = append(gaps, [2]int64{start + end, start + from})
		}
		end = from + length
	}
	for _, gap := range gaps {
		if text, err := g.isText(gap[0], gap[1]); err != nil || text {
			return text, err
		}
	}
	return false, nil
}

// isText says whether a string fills the part but for a few bytes at its ends, or up to its brackets.
func (g *gapReader) isText(from, to int64) (bool, error) {
	from, to = max(0, from-1), min(to+1, g.src.size)
	if g.left -= to - from; g.left < 0 {
		return true, nil // too much to look at
	}
	r := bufio.NewReader(io.NewSectionReader(g.src.reader, from, to-from))
	const (
		outside = iota
		hex
		literal
	)
	state, digits, closed := outside, false, int64(0)
	for at := from; at < to; at++ {
		c, err := r.ReadByte()
		if err != nil {
			return false, err
		}
		switch state {
		case outside, hex:
			switch {
			case c == '<' && at-from <= gapMargin:
				state, digits = hex, false
			case state == hex && c == '>':
				if digits && to-at <= gapMargin {
					return true, nil
				}
				state = outside
			case state == hex && isHex(c):
				digits = true
			case state == hex && !isSpace(c):
				state = outside
			case state == outside && c == '(' && at-from <= 1:
				state = literal
			}
			if state == outside && at-from > gapMargin {
				return false, nil
			}
		case literal:
			if c == ')' {
				closed = at
			}
		}
	}
	return state == literal && to-closed <= gapMargin, nil
}

func isHex(c byte) bool { return hexDigit(c) != 0 || c == '0' }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isSpace(c byte) bool {
	return c == 0 || c == '\t' || c == '\n' || c == '\f' || c == '\r' || c == ' '
}

// holder is an object in use, or the start of the file.
type holder struct {
	number   int
	at       int64
	mentions []int64
}

// explain fails when one of the mentions may belong to a signature that is in use and that the walk hasn't come across.
// Left are those of signatures that were removed, or of objects that a newer one replaced.
func (w *signatureWalk) explain(mentions []int64, rebuilt bool) error {
	if len(mentions) > maxMentions {
		return errors.New("the file mentions too many signatures")
	}
	holders, err := w.holders(mentions)
	if err != nil || len(holders) == 0 {
		return err
	}
	if rebuilt {
		return fmt.Errorf("the file is damaged and mentions a signature at %d that isn't found", holders[0].mentions[0])
	}
	used, err := w.references()
	if err != nil {
		return err
	}
	for _, h := range holders {
		if err := w.explainIn(h, used); err != nil {
			return err
		}
	}
	return nil
}

// holders leaves out the objects whose mentions are all from signatures the walk has seen.
func (w *signatureWalk) holders(mentions []int64) ([]holder, error) {
	placed := []holder{{}}
	for number, entry := range w.file.Table {
		if entry != nil && !entry.Free && entry.ObjectStream == nil && entry.Offset != nil {
			placed = append(placed, holder{number: number, at: *entry.Offset})
		}
	}
	slices.SortFunc(placed, func(a, b holder) int {
		if a.at != b.at {
			return cmp.Compare(a.at, b.at)
		}
		return a.number - b.number
	})
	var found []holder
	for i := 0; i < len(placed); i++ {
		h, n := placed[i], 0
		for n < len(mentions) && (i+1 == len(placed) || mentions[n] < placed[i+1].at) {
			n++
		}
		if n == 0 {
			continue
		}
		h.mentions, mentions = mentions[:n], mentions[n:]
		if h.number != 0 {
			dicts, err := w.signatureDicts(h.number)
			if err != nil {
				return nil, err
			}
			seen := 0
			for _, d := range dicts {
				if _, ok := w.broken[address(d)]; ok {
					seen++
				}
			}
			if seen >= n {
				continue
			}
		}
		found = append(found, h)
	}
	return found, nil
}

func (w *signatureWalk) object(number int) (types.Object, error) {
	return w.resolve(*types.NewIndirectRef(number, 0))
}

// signatureDicts are the dictionaries with a /ByteRange in an object.
func (w *signatureWalk) signatureDicts(number int) ([]types.Dict, error) {
	o, err := w.object(number)
	if err != nil {
		return nil, err
	}
	var found []types.Dict
	err = within(o, 0, func(o types.Object) {
		if d, ok := o.(types.Dict); ok && d["ByteRange"] != nil {
			found = append(found, d)
		}
	})
	return found, err
}

// within visits o and everything in it, but follows no references.
func within(o types.Object, depth int, visit func(types.Object)) error {
	if depth > maxFormDepth {
		return errors.New("an object is nested too deeply")
	}
	switch s := o.(type) {
	case types.StreamDict:
		o = s.Dict
	case types.ObjectStreamDict:
		o = s.Dict
	case types.XRefStreamDict:
		o = s.Dict
	}
	visit(o)
	switch o := o.(type) {
	case types.Array:
		for _, entry := range o {
			if err := within(entry, depth+1, visit); err != nil {
				return err
			}
		}
	case types.Dict:
		for _, entry := range o {
			if err := within(entry, depth+1, visit); err != nil {
				return err
			}
		}
	}
	return nil
}

// references has the objects that another one refers to. It fails when it comes across an unknown signature in one of
// them.
func (w *signatureWalk) references() (map[int]bool, error) {
	used := map[int]bool{}
	for _, root := range []*types.IndirectRef{w.file.Root, w.file.Info, w.file.Encrypt} {
		if root != nil {
			used[root.ObjectNumber.Value()] = true
		}
	}
	unknown := map[int][]types.Dict{}
	for number, entry := range w.file.Table {
		if entry == nil || entry.Free {
			continue
		}
		o, err := w.object(number)
		if err != nil {
			return nil, fmt.Errorf("object %d: %w", number, err)
		}
		if err := within(o, 0, func(o types.Object) {
			switch o := o.(type) {
			case types.IndirectRef:
				if to := o.ObjectNumber.Value(); to != number {
					used[to] = true
				}
			case types.Dict:
				if _, seen := w.broken[address(o)]; !seen && o["ByteRange"] != nil {
					unknown[number] = append(unknown[number], o)
				}
			}
		}); err != nil {
			return nil, err
		}
	}
	for number, dicts := range unknown {
		if !used[number] {
			continue
		}
		for _, d := range dicts {
			if broken, err := w.misfit(d); err != nil || !broken {
				return nil, cmp.Or(err, fmt.Errorf("nothing leads to the signature in object %d", number))
			}
		}
	}
	return used, nil
}

// The signatures of h itself are explained. A mention beyond them stands in a string or a stream of h, or behind it in an
// object that isn't used any more, if the table says so.
func (w *signatureWalk) explainIn(h holder, used map[int]bool) error {
	from, own := h.at, 0
	if h.number != 0 {
		header, ok, err := w.headerAt(h.at)
		if err != nil {
			return err
		}
		if !ok || header.number != h.number {
			return fmt.Errorf("object %d isn't where the table says", h.number)
		}
		dicts, err := w.signatureDicts(h.number)
		if err != nil {
			return err
		}
		from, own = header.end, len(dicts)
	}
	last := h.mentions[len(h.mentions)-1]
	first, err := w.replaced(from, last)
	if err != nil {
		return err
	}
	inside := 0
	for _, at := range h.mentions {
		if first < 0 || at < first {
			inside++
		}
	}
	if inside <= own {
		return nil
	}
	if h.number == 0 {
		return errors.New("a signature is mentioned outside of any object")
	}
	o, err := w.object(h.number)
	if err != nil {
		return err
	}
	// Nothing refers to a stream of objects, although they are in use.
	_, objects := o.(types.ObjectStreamDict)
	if stream, ok := o.(types.StreamDict); ok && stream.Type() != nil {
		objects = *stream.Type() == "ObjStm"
	}
	if used[h.number] || objects {
		return fmt.Errorf("object %d mentions a signature", h.number)
	}
	return nil
}

type header struct {
	number     int
	start, end int64
}

const longestHeader = 64

// replaced fails when an object between the two places isn't one that the table has as free or somewhere else. It
// returns where the first one starts, or -1.
func (w *signatureWalk) replaced(from, to int64) (first int64, err error) {
	first = -1
	err = eachHeader(w.ctx, w.src, from, to, func(h header) error {
		if first < 0 {
			first = h.start
		}
		if w.visits++; w.visits > maxFormVisits {
			return errors.New("too many replaced objects")
		}
		entry := w.file.Table[h.number]
		switch {
		case entry == nil:
			return fmt.Errorf("the table doesn't know the object %d at %d", h.number, h.start)
		case entry.Free || entry.ObjectStream != nil:
			return nil
		case entry.Offset == nil:
			return fmt.Errorf("object %d has no place", h.number)
		}
		now, ok, err := w.headerAt(*entry.Offset)
		if err == nil && (!ok || now.number != h.number) {
			err = fmt.Errorf("object %d isn't where the table says", h.number)
		}
		return err
	})
	return first, err
}

func (w *signatureWalk) headerAt(at int64) (header, bool, error) {
	text := make([]byte, longestHeader)
	n, err := w.src.reader.ReadAt(text, at)
	if err != nil && !errors.Is(err, io.EOF) {
		return header{}, false, err
	}
	end := bytes.Index(text[:n], []byte("obj"))
	if end < 0 {
		return header{}, false, nil
	}
	h, ok := headerBefore(text[:end])
	ok = ok && len(bytes.TrimFunc(text[:h.start], func(r rune) bool { return isSpace(byte(r)) })) == 0
	return header{h.number, at + h.start, at + int64(end) + 3}, ok, nil
}

// headerBefore reads the two numbers that text ends with.
func headerBefore(text []byte) (header, bool) {
	end := len(text)
	digits := func() (from, to int) {
		for end > 0 && isSpace(text[end-1]) {
			end--
		}
		to = end
		for end > 0 && isDigit(text[end-1]) {
			end--
		}
		return end, to
	}
	from, to := digits()
	if from == to || from == 0 || !isSpace(text[from-1]) {
		return header{}, false
	}
	if from, to = digits(); from == to || to-from > 10 {
		return header{}, false
	}
	number := 0
	for _, c := range text[from:to] {
		number = number*10 + int(c-'0')
	}
	return header{number: number, start: int64(from)}, true
}

// eachHeader visits what looks like the start of an object, wherever it stands.
func eachHeader(ctx context.Context, src *Source, from, to int64, visit func(header) error) error {
	word := []byte("obj")
	block := make([]byte, longestHeader+searchBlock+len(word))
	for at := from; at < to; at += searchBlock {
		if err := ctx.Err(); err != nil {
			return err
		}
		start := max(from, at-longestHeader)
		end := min(to, at+searchBlock+int64(len(word))-1)
		data := block[:end-start]
		if _, err := src.reader.ReadAt(data, start); err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		for i := int(at - start); ; i += len(word) {
			next := bytes.Index(data[i:], word)
			if next < 0 {
				break
			}
			i += next
			if h, ok := headerBefore(data[max(0, i-longestHeader):i]); ok {
				h.start += start + int64(max(0, i-longestHeader))
				if err := visit(h); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
