package pdfwrite

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

var ErrTooLarge = errors.New("the file unfolds into too much")

const (
	// What a file may contain, on top of a share of its size. objectLimit allows an object for every 4 bytes, and real
	// files have at least 88 bytes for each.
	fewObjects  = 20_000
	mostObjects = 3_000_000
	fewElements = 4_000_000
	fewDecoded  = 16 << 20 // of one stream of objects or cross-references

	maxSections = 10_000 // one for each time the file was added to
	maxAliases  = 1000   // entries that lead to the place of another one
	maxVersions = 8      // entries for each object
	fewRead     = 64 << 20

	elementSize = 16 // bytes of a string that count like one more element

	heapPeriod = 20 * time.Millisecond

	maxFilters = 4 // in a row, of a stream that is read here

	// Cross-references are read row by row. Only Flate unpacks that way, other filters hold all of it.
	mostFiltered   = 8 << 20
	maxDictionary  = maxTable
	maxCountedDict = 4 << 20 // so that counting stays small
	longestWord    = 32

	// The lines of cross-references are a few bytes wide.
	maxColumns, maxColors = 1 << 12, 4
)

// Tests replace heapGrowth. It leaves room for what the rest of the app does meanwhile, like decoding a large picture.
var heapGrowth uint64 = 1 << 30

const heapPerByte = 32

func objectLimit(size int64) int { return int(min(fewObjects+size/4, mostObjects)) }

type source interface {
	io.ReadSeeker
	io.ReaderAt
	Size() int64
}

// Only tests change it.
var parseLimit = time.Minute

// pdfcpu needs many times the size of a file, so what runs at the same time shares room for this many bytes of files. A
// larger file is worked on alone.
const (
	allRoom   = 16
	roomBytes = 8 << 20
)

var (
	parsing = make(chan struct{}, 1) // held while room is taken, so that a large file gets its turn
	room    = make(chan struct{}, allRoom)
)

func shareOf(size int64) int { return int(min(1+size/roomBytes, allRoom)) }

// alone has all the room.
func alone[T any](ctx context.Context, do func(ctx context.Context) (T, error)) (T, error) {
	return sharing(ctx, allRoom, do)
}

func sharing[T any](ctx context.Context, share int, do func(ctx context.Context) (T, error)) (result T, err error) {
	select {
	case parsing <- struct{}{}:
	case <-ctx.Done():
		return result, ctx.Err()
	}
	taken := 0
	defer func() {
		for range taken {
			<-room
		}
	}()
	for ; taken < share && ctx.Err() == nil; taken++ {
		select {
		case room <- struct{}{}:
		case <-ctx.Done():
			taken--
		}
	}
	<-parsing
	if err := ctx.Err(); err != nil {
		return result, err
	}
	limited, cancel := context.WithTimeout(ctx, parseLimit)
	defer cancel()
	err = guarded(func() (err error) {
		result, err = do(limited)
		return err
	})
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		err = fmt.Errorf("%w: not parsed after %v", ErrTooLarge, parseLimit)
	}
	return result, err
}

func guarded(do func() error) (err error) {
	defer func() {
		// pdfcpu panics on some damaged files.
		if r := recover(); r != nil {
			err = fmt.Errorf("pdfcpu failed: %v", r)
		}
		if errors.Is(err, filter.ErrDecodeLimitExceeded) {
			err = fmt.Errorf("%w: %w", ErrTooLarge, err)
		}
	}()
	return do()
}

// step runs beside others until somebody waits for it.
type step struct {
	done chan struct{}
	err  error
}

func begin(do func() error) *step {
	s := &step{done: make(chan struct{})}
	go func() {
		defer close(s.done)
		s.err = guarded(do)
	}()
	return s
}

func (s *step) wait() error {
	<-s.done
	return s.err
}

// parse is the only way into pdfcpu. Its own limits don't depend on the size of the file, and it answers some of them
// with a repair that leaves objects out, so the file is checked before.
func parse(ctx context.Context, data source, conf *model.Configuration) (*model.Context, error) {
	if err := CheckSize(ctx, data); err != nil {
		return nil, err
	}
	conf.Limits.MaxDecodeBytes = fewDecoded + data.Size()/2
	// The view with restated streams is larger than the file, and takes no more room for that.
	most := heapGrowth + heapPerByte*uint64(data.Size())
	read := func(data source) (*model.Context, error) {
		return watchHeap(ctx, most, func(ctx context.Context) (*model.Context, error) {
			return api.ReadContext(ctx, data, conf)
		})
	}
	parsed, err := read(data)
	if err != nil && strings.Contains(err.Error(), cutShort) {
		if view, prev, ok := withLengths(ctx, data); ok {
			// An addition to the file leads back to its own cross-references, not to those of the view.
			if parsed, err = read(view); err == nil {
				*parsed.Write.OffsetPrevXRef = prev
			}
		}
	}
	// pdfcpu stops at objects that lie inside of each other, and has no exported error for it.
	if err != nil && strings.Contains(err.Error(), "object read budget exceeded") {
		return nil, fmt.Errorf("%w: %w", ErrTooLarge, err)
	}
	return parsed, err
}

// watchHeap cancels when the app takes this much more memory. Inside of pdfcpu nothing else can: a list that objects
// share is copied for each of them.
func watchHeap[T any](ctx context.Context, most uint64, do func(context.Context) (*T, error)) (*T, error) {
	watched, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	most += heapSize()
	var watching sync.WaitGroup
	watching.Go(func() {
		tick := time.NewTicker(heapPeriod)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if heapSize() <= most {
				continue
			}
			// Much of it may be garbage.
			if runtime.GC(); heapSize() > most {
				cancel(fmt.Errorf("%w: it takes too much memory", ErrTooLarge))
				return
			}
		}
	})
	result, err := func() (*T, error) {
		defer watching.Wait()
		defer close(done)
		return do(watched)
	}()
	// The result may keep the context, so it is of no use once that was canceled, even at the last moment.
	if cause := context.Cause(watched); errors.Is(cause, ErrTooLarge) {
		return nil, cause
	}
	return result, err
}

func heapSize() uint64 {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(sample)
	return sample[0].Value.Uint64()
}

// CheckSize fails with ErrTooLarge when the cross-references list more than a file of this size can hold, and with
// another error when they can't be followed.
func CheckSize(ctx context.Context, data source) error {
	data = &metered{source: data, ctx: ctx, left: fewRead + 8*data.Size()}
	listed := sized(objectLimit(data.Size()))
	header, err := listed.follow(data)
	if err != nil {
		return err
	}
	if err := listed.check(data, header); err != nil {
		return err
	}
	return listed.checkFilters(data, header)
}

const (
	manyEntries = 1_000_000
	// PDFium skips objects numbered above 4 million, so counting further tells nothing.
	mostCounted = 8 << 20
)

// CheckEntries fails with ErrTooLarge when a file that says it has very many objects lists more than one for every 4
// bytes: PDFium takes memory for each. A file whose cross-references can't be read is left to PDFium. It holds little
// more than a bit for each number, however long the table is.
func CheckEntries(ctx context.Context, data source) (err error) {
	ctx, cancel := context.WithTimeout(ctx, parseLimit)
	defer cancel()
	defer func() {
		switch {
		case recover() != nil:
			err = nil
		case errors.Is(err, context.DeadlineExceeded):
			err = fmt.Errorf("%w: not counted after %v", ErrTooLarge, parseLimit)
		case !errors.Is(err, ErrTooLarge) && !errors.Is(err, context.Canceled):
			err = nil
		}
	}()
	data = &metered{source: data, ctx: ctx, left: fewRead + 8*data.Size()}
	last, err := startOf(data)
	if err != nil {
		return err
	}
	first := table{dictionary: maxCountedDict}
	if err := first.section(data, &last); err != nil {
		return err
	}
	if size, err := strconv.Atoi(string(last.entries["Size"])); err != nil || size <= manyEntries {
		return err
	}
	most := data.Size() / 4
	listed := table{
		limit: int(min(most, mostCounted)), rows: int(min(most, 2*mostCounted)),
		counted: make([]uint64, mostCounted/64), dictionary: maxCountedDict,
	}
	_, err = listed.follow(data)
	return err
}

// follow reads the table from the last part of the file back to the first, and returns where the header is.
func (t *table) follow(data source) (int64, error) {
	first, err := startOf(data)
	if err != nil {
		return 0, err
	}
	seen := map[int64]bool{}
	for next := []int64{first.offset}; len(next) > 0; next = next[1:] {
		if seen[next[0]] {
			continue
		}
		seen[next[0]] = true
		if len(seen) > maxSections {
			return 0, fmt.Errorf("%w: more than %d parts", ErrTooLarge, maxSections)
		}
		section := trailer{header: first.header, offset: next[0]}
		if err := t.section(data, &section); err != nil {
			return 0, err
		}
		if t.keys != nil {
			for _, key := range section.keys {
				t.keys[key] = true
			}
		}
		// A newer entry goes before an older one, and a stream before the older parts.
		for _, key := range []string{"XRefStm", "Prev"} {
			if value, ok := section.entries[key]; ok {
				at, err := strconv.ParseInt(string(value), 10, 64)
				if err != nil {
					return 0, fmt.Errorf("trailer entry %s: %w", key, err)
				}
				next = append(next, at)
			}
		}
	}
	return first.header, nil
}

// section adds the entries of one part and reads its dictionary. A table without limits only reads.
func (t *table) section(data source, section *trailer) error {
	start := section.header + section.offset
	if start < 0 {
		return errors.New("place before the start of the file")
	}
	text := &words{r: bufio.NewReader(io.NewSectionReader(data, start, data.Size()-start))}
	text.skipSpace()
	if word, _ := text.r.Peek(len("xref")); string(word) != "xref" {
		if _, err := section.load(data, t.dictionary); err != nil {
			return err
		}
		if !section.stream {
			return errors.New("no cross-references where the file says")
		}
		if t.rows == 0 {
			return nil
		}
		return t.addStream(data, section)
	}
	text.discard(len("xref"))
	if err := t.addTable(text); err != nil {
		return err
	}
	at := start + text.read
	for size := int64(1 << 10); ; size *= 4 {
		found, err := part(data, at, size)
		if err != nil {
			return err
		}
		if found = trimSpace(found); bytes.HasPrefix(found, []byte("<<")) {
			if _, err = section.dictionary(found); err == nil {
				return nil
			}
		} else {
			err = errors.New("no trailer dictionary")
		}
		if size >= t.dictionary || at+size >= data.Size() {
			return err
		}
	}
}

// metered limits how much of a file is read in total, since its parts may lie inside of each other.
type metered struct {
	source
	ctx  context.Context
	left int64
}

func (m *metered) ReadAt(p []byte, at int64) (int, error) {
	if err := m.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := m.source.ReadAt(p, at)
	if m.left -= int64(n); m.left < 0 {
		return n, fmt.Errorf("%w: its parts overlap", ErrTooLarge)
	}
	return n, err
}

// A packed object is in the stream with the number at, as the one at index. Any other is at that place in the file.
type entry struct {
	used, packed bool
	at, index    int64
}

// table keeps the first entry of each number, or with counted only counts the numbers.
type table struct {
	limit      int // of objects
	rows, read int // of entries, with those that replace others
	dictionary int64
	byNumber   map[int]entry
	counted    []uint64 // a bit for each number below mostCounted
	count      int
	keys       map[string]bool // of all trailers, nil when nobody asks
}

func sized(limit int) table {
	return table{limit: limit, rows: maxVersions * limit, dictionary: maxDictionary, byNumber: map[int]entry{}}
}

func (t *table) add(number int64, found entry) error {
	// An entry that is replaced later has to be read as well.
	if t.read++; t.rows > 0 && t.read > t.rows {
		return fmt.Errorf("%w: more than %d cross-references", ErrTooLarge, t.rows)
	}
	switch {
	case t.rows == 0:
		return nil
	case t.counted != nil:
		if number < 0 || number >= mostCounted || t.counted[number/64]&(1<<(number%64)) != 0 {
			return nil
		}
		t.counted[number/64] |= 1 << (number % 64)
		t.count++
	default:
		if _, ok := t.byNumber[int(number)]; ok {
			return nil
		}
		t.byNumber[int(number)] = found
		t.count = len(t.byNumber)
	}
	if t.count > t.limit {
		return fmt.Errorf("%w: more than %d objects", ErrTooLarge, t.limit)
	}
	return nil
}

// words reads a classic table without holding more than a word of it.
type words struct {
	r    *bufio.Reader
	read int64
	word [longestWord]byte
}

func (w *words) discard(n int) {
	done, _ := w.r.Discard(n)
	w.read += int64(done)
}

func (w *words) next() (byte, error) {
	c, err := w.r.ReadByte()
	if err == nil {
		w.read++
	}
	return c, err
}

func (w *words) back() {
	_ = w.r.UnreadByte()
	w.read--
}

// Comments go as well.
func (w *words) skipSpace() {
	comment := false
	for {
		c, err := w.next()
		switch {
		case err != nil:
			return
		case c == '\r' || c == '\n':
			comment = false
		case comment || strings.IndexByte(spaces, c) >= 0:
		case c == '%':
			comment = true
		default:
			w.back()
			return
		}
	}
}

// take returns the next word, which is valid until the one after it.
func (w *words) take() ([]byte, error) {
	w.skipSpace()
	for size := 0; ; size++ {
		c, err := w.next()
		switch {
		case errors.Is(err, io.EOF):
			return w.word[:size], nil
		case err != nil:
			return nil, err
		case strings.IndexByte(spaces, c) >= 0:
			w.back()
			return w.word[:size], nil
		case size == len(w.word):
			return nil, errors.New("cross-reference table with a word that is too long")
		}
		w.word[size] = c
	}
}

func (w *words) number() (int64, error) {
	word, err := w.take()
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(string(word), 10, 64)
}

// addTable reads up to the dictionary behind the table.
func (t *table) addTable(text *words) error {
	for {
		text.skipSpace()
		if word, _ := text.r.Peek(len("trailer")); string(word) == "trailer" {
			text.discard(len(word))
			return nil
		}
		first, err := text.number()
		if err != nil {
			return err
		}
		count, err := text.number()
		if err != nil {
			return err
		}
		for i := range count {
			at, err := text.number()
			if err != nil {
				return err
			}
			if _, err := text.number(); err != nil {
				return err
			}
			kind, err := text.take()
			if err != nil {
				return err
			}
			if err := t.add(first+i, entry{used: string(kind) == "n", at: at}); err != nil {
				return err
			}
		}
	}
}

func (t *table) addStream(data source, section *trailer) error {
	widths, err := integers(section.entries["W"])
	if err != nil {
		return err
	}
	if len(widths) != 3 {
		return errors.New("cross-reference stream without widths")
	}
	row := 0
	for _, width := range widths {
		if width < 0 || width > 8 {
			return errors.New("cross-reference stream with a wrong width")
		}
		row += width
	}
	if row == 0 {
		return errors.New("cross-reference stream without width")
	}
	index, err := integers(section.entries["Index"])
	if err != nil {
		return err
	}
	if len(index) == 0 {
		size, err := strconv.Atoi(string(section.entries["Size"]))
		if err != nil {
			return err
		}
		index = []int{0, size}
	}
	count := 0
	for i := 1; i < len(index); i += 2 {
		// One more than allowed is enough to notice.
		count = min(count+min(max(index[i], 0), t.rows+1), t.rows-t.read+1)
	}
	unpacked, err := section.unpacking(data, row, count)
	if err != nil {
		return err
	}
	lines, buffer := bufio.NewReader(unpacked), make([]byte, row)
	for ; len(index) > 1; index = index[2:] {
		for i := range index[1] {
			if _, err := io.ReadFull(lines, buffer); errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			} else if err != nil {
				return err
			}
			kind := int64(1)
			if widths[0] > 0 {
				kind = bigEndian(buffer[:widths[0]])
			}
			at := bigEndian(buffer[widths[0] : widths[0]+widths[1]])
			found := entry{used: kind == 1 || kind == 2, packed: kind == 2, at: at, index: bigEndian(buffer[widths[0]+widths[1]:])}
			if err := t.add(int64(index[0])+int64(i), found); err != nil {
				return err
			}
		}
	}
	return nil
}

func bigEndian(b []byte) (value int64) {
	for _, digit := range b {
		value = value<<8 | int64(digit)
	}
	return value
}

func integers(list []byte) ([]int, error) {
	var found []int
	for _, word := range bytes.Fields(bytes.Trim(list, "[]"+spaces)) {
		value, err := strconv.Atoi(string(word))
		if err != nil {
			return nil, err
		}
		found = append(found, value)
	}
	return found, nil
}

// Entries can lead to the same place, and streams can say they hold any number of objects.
func (t *table) check(data source, header int64) error {
	places := map[int64]bool{}
	streams := map[int]bool{}
	aliases := 0
	for _, found := range t.byNumber {
		switch {
		case !found.used:
		case found.packed:
			streams[int(found.at)] = true
		case found.at > 0 && places[found.at]:
			aliases++
		default:
			places[found.at] = true
		}
	}
	if aliases > maxAliases {
		return fmt.Errorf("%w: %d entries for objects that have one already", ErrTooLarge, aliases)
	}
	held := 0
	for number := range streams {
		stream, ok := t.byNumber[number]
		if !ok || !stream.used || stream.packed {
			continue // pdfcpu refuses the file
		}
		object := trailer{header: header, offset: stream.at}
		if _, err := object.load(data, maxTable); err != nil {
			return fmt.Errorf("object %d: %w", number, err)
		}
		count, err := strconv.Atoi(string(object.entries["N"]))
		if err != nil {
			return fmt.Errorf("object %d doesn't say how many it holds", number)
		}
		// Each may still hold what an addition to the file replaced.
		if held += max(count, 0); held > 2*t.limit {
			return fmt.Errorf("%w: more than %d packed objects", ErrTooLarge, 2*t.limit)
		}
	}
	return nil
}

func (t *trailer) streamStart(data io.ReaderAt) (int64, error) {
	start, err := part(data, t.end, 1<<10)
	if err != nil {
		return 0, err
	}
	rest, ok := bytes.CutPrefix(trimSpace(start), []byte("stream"))
	if !ok {
		return 0, errors.New("stream without data")
	}
	at := t.end + int64(len(start)-len(rest))
	switch {
	case bytes.HasPrefix(rest, []byte("\r\n")):
		at += 2
	case bytes.HasPrefix(rest, []byte("\n")), bytes.HasPrefix(rest, []byte("\r")):
		at++
	}
	return at, nil
}

// packing is where the data of a stream is, and how to unpack it.
type packing struct {
	at, length int64
	names      []string
	parms      map[string]int
}

func (t *trailer) packing(data source) (packing, error) {
	var found packing
	at, err := t.streamStart(data)
	if err != nil {
		return found, err
	}
	length, err := strconv.ParseInt(string(t.entries["Length"]), 10, 64)
	// A length that is another object isn't followed. The data says itself where it ends.
	if err != nil && reference.Match(t.entries["Length"]) {
		length, err = data.Size()-at, nil
	}
	if err != nil {
		return found, err
	}
	found = packing{at: at, length: max(length, 0), names: filterList(t.entries["Filter"]), parms: map[string]int{}}
	if list := bytes.Trim(t.entries["DecodeParms"], "[]"+spaces); bytes.HasPrefix(list, []byte("<<")) && len(found.names) == 1 {
		var d trailer
		if _, err := d.dictionary(list); err != nil {
			return found, err
		}
		for key, value := range d.entries {
			if found.parms[key], err = strconv.Atoi(string(value)); err != nil {
				return found, err
			}
		}
	}
	// The filter takes memory for a whole line, however short its data is.
	if found.parms["Columns"] > maxColumns || found.parms["Colors"] > maxColors {
		return found, errors.New("cross-reference stream with lines that are too wide")
	}
	return found, nil
}

// It returns fewer than count rows when the stream ends before.
func (t *trailer) content(data source, row, count int) ([]byte, error) {
	s, err := t.packing(data)
	if err != nil {
		return nil, err
	}
	return s.all(data, int64(row)*int64(count))
}

// all returns the first wanted bytes.
func (s packing) all(data source, wanted int64) ([]byte, error) {
	if len(s.names) == 0 {
		return part(data, s.at, min(s.length, wanted))
	}
	var next io.Reader = io.NewSectionReader(data, s.at, s.length)
	for _, name := range s.names {
		f, err := filter.NewFilter(name, s.parms, max(wanted, fewDecoded))
		if err != nil {
			return nil, err
		}
		unpacked, err := f.DecodeLength(next, wanted)
		// At the end of the data it returns both.
		if unpacked == nil || err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		next = unpacked
	}
	return io.ReadAll(next)
}

// unpacking reads the first count rows of a stream, without holding them where it can.
func (t *trailer) unpacking(data source, row, count int) (io.Reader, error) {
	s, err := t.packing(data)
	if err != nil {
		return nil, err
	}
	wanted := int64(row) * int64(count)
	predictor := s.parms["Predictor"]
	switch {
	case len(s.names) == 0:
		return io.NewSectionReader(data, s.at, min(s.length, wanted)), nil
	case len(s.names) == 1 && s.names[0] == filter.Flate && (predictor <= filter.PredictorNo ||
		predictor >= filter.PredictorNone && predictor <= filter.PredictorOptimum):
		unzipped, err := zlib.NewReader(io.NewSectionReader(data, s.at, s.length))
		if err != nil {
			return nil, err
		}
		if predictor <= filter.PredictorNo {
			return io.LimitReader(unzipped, wanted), nil
		}
		lines, err := newPNGLines(unzipped, s.parms)
		if err != nil {
			return nil, err
		}
		return io.LimitReader(lines, wanted), nil
	}
	s.length = min(s.length, 2*mostFiltered)
	rows, err := s.all(data, min(wanted, mostFiltered+1))
	if err == nil && len(rows) > mostFiltered {
		err = fmt.Errorf("%w: its cross-references are too long", ErrTooLarge)
	}
	return bytes.NewReader(rows), err
}

// pngLines undoes the PNG predictors line by line, which pdfcpu only does for a whole stream.
type pngLines struct {
	data                    io.Reader
	line, previous, pending []byte // line and previous start with the byte that names the filter
	pixel                   int
}

func newPNGLines(data io.Reader, parms map[string]int) (*pngLines, error) {
	value := func(name string, otherwise int) int {
		if found, ok := parms[name]; ok {
			return found
		}
		return otherwise
	}
	colors, bits, columns := value("Colors", 1), value("BitsPerComponent", 8), value("Columns", 1)
	if colors < 1 || columns < 1 || bits != 1 && bits != 2 && bits != 4 && bits != 8 && bits != 16 {
		return nil, errors.New("cross-reference stream with a wrong predictor")
	}
	size := (colors*bits*columns+7)/8 + 1
	return &pngLines{data: data, line: make([]byte, size), previous: make([]byte, size), pixel: (colors*bits + 7) / 8}, nil
}

func (p *pngLines) Read(to []byte) (int, error) {
	if len(p.pending) == 0 {
		if _, err := io.ReadFull(p.data, p.line); err != nil {
			return 0, err
		}
		line, above := p.line[1:], p.previous[1:]
		for i := range line {
			var left, corner byte
			if i >= p.pixel {
				left, corner = line[i-p.pixel], above[i-p.pixel]
			}
			switch p.line[0] {
			case filter.PNGNone:
			case filter.PNGSub:
				line[i] += left
			case filter.PNGUp:
				line[i] += above[i]
			case filter.PNGAverage:
				line[i] += byte((int(left) + int(above[i])) / 2)
			case filter.PNGPaeth:
				line[i] += paeth(left, above[i], corner)
			default:
				return 0, fmt.Errorf("unknown PNG filter %d", p.line[0])
			}
		}
		p.pending = line
		p.line, p.previous = p.previous, p.line
	}
	n := copy(to, p.pending)
	p.pending = p.pending[n:]
	return n, nil
}

// paeth picks the neighbor that is closest to left + above - corner.
func paeth(left, above, corner byte) byte {
	distance := func(a, b int) int { return max(a-b, b-a) }
	estimate := int(left) + int(above) - int(corner)
	a, b, c := distance(estimate, int(left)), distance(estimate, int(above)), distance(estimate, int(corner))
	switch {
	case a <= b && a <= c:
		return left
	case b <= c:
		return above
	}
	return corner
}

// filterList splits the value of a Filter entry into its names.
func filterList(value []byte) []string {
	var names []string
	for _, word := range bytes.Split(value, []byte("/")) {
		name := string(bytes.Trim(word, "[]"+spaces))
		if decoded, err := types.DecodeName(name); err == nil {
			name = decoded
		}
		if name != "" {
			names = append(names, cmp.Or(filterAliases[name], name))
		}
	}
	// More than a few in a row is nothing a real file does.
	return names[:min(len(names), maxFilters)]
}

// pdfcpu accepts these as well.
var filterAliases = map[string]string{"Fl": filter.Flate, "AHx": filter.ASCIIHex, "A85": filter.ASCII85}

// Packed objects unfold only here, so this is where their size counts.
func (f *file) Dereference(o types.Object) (types.Object, error) {
	if err := f.ctx.Err(); err != nil {
		return nil, err
	}
	found, err := f.Context.Dereference(o)
	ref, ok := o.(types.IndirectRef)
	if !ok || err != nil || f.weighed[ref.ObjectNumber.Value()] {
		return found, err
	}
	f.weighed[ref.ObjectNumber.Value()] = true
	return found, f.spend(elements(found, 0))
}

func (f *file) spend(count int) error {
	if f.left -= count; f.left < 0 {
		return fmt.Errorf("%w: its objects are too long", ErrTooLarge)
	}
	return nil
}

// Long strings and names count more.
func elements(o types.Object, depth int) int {
	count := 1
	if depth > maxDepth {
		return count
	}
	switch o := o.(type) {
	case types.Array:
		for _, entry := range o {
			count += elements(entry, depth+1)
		}
	case types.Dict:
		for key, entry := range o {
			count += len(key)/elementSize + elements(entry, depth+1)
		}
	case types.Name:
		count += len(o) / elementSize
	case types.StringLiteral:
		count += len(o) / elementSize
	case types.HexLiteral:
		count += len(o) / elementSize
	}
	return count
}

func (f *file) DereferenceDict(o types.Object) (types.Dict, error) {
	return dereferenced[types.Dict](f, o)
}

func (f *file) DereferenceArray(o types.Object) (types.Array, error) {
	return dereferenced[types.Array](f, o)
}

func dereferenced[T types.Dict | types.Array](f *file, o types.Object) (T, error) {
	found, err := f.Dereference(o)
	if found == nil || err != nil {
		return nil, err
	}
	wanted, ok := found.(T)
	if !ok {
		return nil, fmt.Errorf("%T instead of %T", found, wanted)
	}
	return wanted, nil
}
