package pdfwrite

import (
	"bytes"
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
	parseLimit = time.Minute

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

// pdfcpu needs many times the size of a file, so this package runs one operation at a time.
var parsing = make(chan struct{}, 1)

func alone[T any](ctx context.Context, do func(ctx context.Context) (T, error)) (result T, err error) {
	select {
	case parsing <- struct{}{}:
		defer func() { <-parsing }()
	case <-ctx.Done():
		return result, ctx.Err()
	}
	limited, cancel := context.WithTimeout(ctx, parseLimit)
	defer cancel()
	defer func() {
		// pdfcpu panics on some damaged files.
		if r := recover(); r != nil {
			err = fmt.Errorf("pdfcpu failed: %v", r)
		}
		if errors.Is(err, filter.ErrDecodeLimitExceeded) {
			err = fmt.Errorf("%w: %w", ErrTooLarge, err)
		}
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			err = fmt.Errorf("%w: not parsed after %v", ErrTooLarge, parseLimit)
		}
	}()
	return do(limited)
}

// parse is the only way into pdfcpu. Its own limits don't depend on the size of the file, and it answers some of them
// with a repair that leaves objects out, so the file is checked before.
func parse(ctx context.Context, data source, conf *model.Configuration) (*model.Context, error) {
	if err := CheckSize(ctx, data); err != nil {
		return nil, err
	}
	conf.Limits.MaxDecodeBytes = fewDecoded + data.Size()/2
	parsed, err := watchHeap(ctx, heapGrowth+heapPerByte*uint64(data.Size()), func(ctx context.Context) (*model.Context, error) {
		return api.ReadContext(ctx, data, conf)
	})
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
	limit := objectLimit(data.Size())
	listed := table{limit: limit, byNumber: map[int]entry{}}
	first, err := lastTrailer(data)
	if err != nil {
		return err
	}
	seen := map[int64]bool{}
	for next := []int64{first.offset}; len(next) > 0; next = next[1:] {
		if seen[next[0]] {
			continue
		}
		seen[next[0]] = true
		if len(seen) > maxSections {
			return fmt.Errorf("%w: more than %d parts", ErrTooLarge, maxSections)
		}
		section := trailer{header: first.header, offset: next[0]}
		text, err := section.load(data, maxTable)
		if err != nil {
			return err
		}
		if section.stream {
			err = listed.addStream(data, &section)
		} else {
			err = listed.addTable(text)
		}
		if err != nil {
			return err
		}
		// A newer entry goes before an older one, and a stream before the older parts.
		for _, key := range []string{"XRefStm", "Prev"} {
			if value, ok := section.entries[key]; ok {
				at, err := strconv.ParseInt(string(value), 10, 64)
				if err != nil {
					return fmt.Errorf("trailer entry %s: %w", key, err)
				}
				next = append(next, at)
			}
		}
	}
	return listed.check(data, first.header)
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

// A packed object is in the stream with the number at, any other at that place in the file.
type entry struct {
	used, packed bool
	at           int64
}

type table struct {
	limit    int
	read     int
	byNumber map[int]entry
}

func (t *table) add(number int64, found entry) error {
	// An entry that is replaced later has to be read as well.
	if t.read++; t.read > maxVersions*t.limit {
		return fmt.Errorf("%w: more than %d cross-references", ErrTooLarge, maxVersions*t.limit)
	}
	if _, ok := t.byNumber[int(number)]; ok {
		return nil
	}
	if len(t.byNumber) >= t.limit {
		return fmt.Errorf("%w: more than %d objects", ErrTooLarge, t.limit)
	}
	t.byNumber[int(number)] = found
	return nil
}

func (t *table) addTable(text []byte) error {
	text = trimSpace(text)[len("xref"):]
	word := func() []byte {
		text = trimSpace(text)
		end := bytes.IndexAny(text, spaces)
		if end < 0 {
			end = len(text)
		}
		found := text[:end]
		text = text[end:]
		return found
	}
	number := func() (int64, error) { return strconv.ParseInt(string(word()), 10, 64) }
	for {
		text = trimSpace(text)
		if len(text) == 0 || bytes.HasPrefix(text, []byte("trailer")) {
			return nil
		}
		first, err := number()
		if err != nil {
			return err
		}
		count, err := number()
		if err != nil {
			return err
		}
		for i := range count {
			at, err := number()
			if err != nil {
				return err
			}
			if _, err := number(); err != nil {
				return err
			}
			if err := t.add(first+i, entry{used: string(word()) == "n", at: at}); err != nil {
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
		count = min(count+min(max(index[i], 0), maxVersions*t.limit), maxVersions*t.limit-t.read+1)
	}
	rows, err := section.content(data, row, count)
	if err != nil {
		return err
	}
	for ; len(index) > 1; index = index[2:] {
		for i := range index[1] {
			if len(rows) < row {
				return nil
			}
			kind, at := int64(1), int64(0)
			if widths[0] > 0 {
				kind = bigEndian(rows[:widths[0]])
			}
			at = bigEndian(rows[widths[0] : widths[0]+widths[1]])
			rows = rows[row:]
			if err := t.add(int64(index[0])+int64(i), entry{used: kind == 1 || kind == 2, packed: kind == 2, at: at}); err != nil {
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

// It returns fewer than count rows when the stream ends before.
func (t *trailer) content(data source, row, count int) ([]byte, error) {
	length, err := strconv.ParseInt(string(t.entries["Length"]), 10, 64)
	if err != nil {
		return nil, err
	}
	at, err := t.streamStart(data)
	if err != nil {
		return nil, err
	}
	length, wanted := max(length, 0), int64(row)*int64(count)
	name := bytes.Trim(t.entries["Filter"], "[]"+spaces)
	if len(name) == 0 {
		return part(data, at, min(length, wanted))
	}
	parms := map[string]int{}
	if list := bytes.Trim(t.entries["DecodeParms"], "[]"+spaces); bytes.HasPrefix(list, []byte("<<")) {
		var d trailer
		if _, err := d.dictionary(list); err != nil {
			return nil, err
		}
		for key, value := range d.entries {
			if parms[key], err = strconv.Atoi(string(value)); err != nil {
				return nil, err
			}
		}
	}
	// The filter takes memory for a whole line, however short its data is.
	if parms["Columns"] > maxColumns || parms["Colors"] > maxColors {
		return nil, errors.New("cross-reference stream with lines that are too wide")
	}
	f, err := filter.NewFilter(string(name[1:]), parms, max(wanted, fewDecoded))
	if err != nil {
		return nil, err
	}
	unpacked, err := f.DecodeLength(io.NewSectionReader(data, at, length), wanted)
	// At the end of the data it returns both.
	if unpacked == nil || err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return io.ReadAll(unpacked)
}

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
