package pdfwrite

import (
	"bytes"
	"compress/zlib"
	"context"
	"io"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

func TestAFileThatUnfoldsIsRefusedBeforeItTakesMemory(t *testing.T) {
	for name, data := range map[string][]byte{
		"entries for one object":      pdftest.Unfolding(1_000_000),
		"few entries for one object":  pdftest.Unfolding(15_000),
		"entries for one stream":      pdftest.UnfoldingStreams(2_000, 50_000),
		"objects inside of objects":   pdftest.Overlapping(20_000),
		"streams with many objects":   pdftest.Claiming(100, 50_000),
		"a long list":                 pdftest.LongList(7_000_000),
		"a longer list":               pdftest.LongList(100_000_000),
		"a shared filter list":        pdftest.SharedFilters(10_000, 10_000, pdftest.Plain),
		"a packed filter list":        pdftest.SharedFilters(10_000, 10_000, pdftest.Packed),
		"a filter key with an escape": pdftest.SharedFilters(10_000, 10_000, pdftest.Escaped),
		"free entries":                pdftest.FreeEntries(4_000_000),
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.GC() // what others left would raise what the watch over the heap allows
			runtime.ReadMemStats(&before)
			_, err := Inspect(t.Context(), bytes.NewReader(data), "")
			runtime.ReadMemStats(&after)
			allocated := (after.TotalAlloc - before.TotalAlloc) >> 20
			t.Logf("%d KB, %d MB allocated in total: %v", len(data)>>10, allocated, err)
			assert.ErrorIs(t, err, ErrTooLarge)
			assert.Less(t, allocated, uint64(900))
		})
	}
}

// endsOnDemand is a request that says when somebody starts to watch for its end.
type endsOnDemand struct {
	context.Context
	once          sync.Once
	watched, done chan struct{}
}

func (c *endsOnDemand) Done() <-chan struct{} {
	c.once.Do(func() { close(c.watched) })
	return c.done
}

func (c *endsOnDemand) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func TestOneFileAtATimeIsParsed(t *testing.T) {
	parsing <- struct{}{}
	ctx := &endsOnDemand{Context: t.Context(), watched: make(chan struct{}), done: make(chan struct{})}
	refused := make(chan error, 1)
	go func() {
		_, err := Inspect(ctx, section(pdftest.Text(1)), "")
		refused <- err
	}()
	await.Next(t, ctx.watched, "it to wait for its turn")
	close(ctx.done)
	err := await.Next(t, refused, "it to give up")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.NotErrorIs(t, err, ErrTooLarge)
	<-parsing
	_, err = Inspect(t.Context(), section(pdftest.Text(1)), "")
	require.NoError(t, err)
}

func TestTheSizeOfSoundFilesIsFine(t *testing.T) {
	files := map[string][]byte{
		"packed":                 repacked(t, pdftest.Annotations()),
		"many":                   pdftest.ManyObjects(200_000, true),
		"few shared filters":     pdftest.SharedFilters(100, 2, pdftest.Plain),
		"shared filters, packed": pdftest.SharedFilters(100, 2, pdftest.Packed),
		"many free entries":      pdftest.FreeEntries(10_000),
	}
	for name, make := range pdftest.Fixtures() {
		files[name] = make()
	}
	for _, name := range []string{"cut-off.pdf", "bad-xref.pdf", "not-a-pdf.pdf"} {
		assert.Error(t, CheckSize(t.Context(), bytes.NewReader(files[name])), name)
		assert.NotErrorIs(t, CheckSize(t.Context(), bytes.NewReader(files[name])), ErrTooLarge, name)
		delete(files, name)
	}
	// A slightly wrong table has entry 0 in use, so it leads to the start of the file and so to the first object.
	objects := []string{"[" + strings.Repeat("500 ", 224) + "]"}
	for range 4000 {
		objects = append(objects, "<</Type/StructElem/S/P/T(x)>>")
	}
	files["entry 0 in use"] = bytes.Replace(written("", objects...), []byte("65535 f"), []byte("65535 n"), 1)
	files["added to"] = appended(t, files["packed"], "", Changes{Pages: pagesOf(2, Page{Page: &doc.Page{Added: samples()}})})
	files["spaces before the data"] = padded(files["packed"])
	for name, data := range files {
		assert.NoError(t, CheckSize(t.Context(), bytes.NewReader(data)), name)
		assert.NoError(t, CheckEntries(t.Context(), bytes.NewReader(data)), name)
	}
}

func TestARealFileWithOverAMillionObjectsIsOpened(t *testing.T) {
	pdftest.TooSlowWithRace(t)
	assert.NoError(t, CheckEntries(t.Context(), bytes.NewReader(pdftest.ManyObjects(1_100_000, true))))
}

func TestCountingObjectsTakesLittleMemory(t *testing.T) {
	pdftest.TooSlowWithRace(t)
	for name, c := range map[string]struct {
		data    []byte
		refused bool
	}{
		"wide rows":     {pdftest.WideRows(5<<20, 1_200_000, 8), true},
		"a long table":  {pdftest.ManyObjects(1_100_000, false), false},
		"a long stream": {pdftest.ManyObjects(1_100_000, true), false},
	} {
		t.Run(name, func(t *testing.T) {
			little(t, 64, func() {
				err := CheckEntries(t.Context(), bytes.NewReader(c.data))
				if c.refused {
					assert.ErrorIs(t, err, ErrTooLarge)
				} else {
					assert.NoError(t, err)
				}
			})
		})
	}
}

// padded has spaces between the dictionary of its cross-references and their data. They stand last, so nothing else
// moves.
func padded(data []byte) []byte {
	at := bytes.LastIndex(data, []byte("\nstream"))
	return slices.Concat(data[:at], bytes.Repeat([]byte(" "), 40), data[at:])
}

// The file is searched in pieces, and a reference may lie across two of them.
func TestASharedFilterListIsFoundAcrossThePiecesOfAFile(t *testing.T) {
	const key = "/Filter%a comment\n5 0 R"
	for _, from := range []int{scanStep - 1, scanStep - len(key) + 1, scanStep - 9, 2*scanStep - 3} {
		data := slices.Concat(bytes.Repeat([]byte{' '}, from), []byte(key), bytes.Repeat([]byte{' '}, scanStep))
		found := table{byNumber: map[int]entry{5: {used: true}}}
		uses, err := found.filterUses(&metered{source: bytes.NewReader(data), ctx: t.Context(), left: fewRead})
		require.NoError(t, err)
		assert.Equal(t, map[int]int{5: 1}, uses, "at %d", from)
	}
}

// pdfcpu writes what it reads, so both must agree on each filter.
func TestLinesAreUnpredictedAsByPdfcpu(t *testing.T) {
	plain := make([]byte, 60*12)
	for i := range plain {
		plain[i] = byte(i*i*7 + i/3)
	}
	for predictor := filter.PredictorNone; predictor <= filter.PredictorOptimum; predictor++ {
		parms := map[string]int{"Predictor": predictor, "Columns": 6, "Colors": 2}
		f, err := filter.NewFilter(filter.Flate, parms)
		require.NoError(t, err)
		packed, err := f.Encode(bytes.NewReader(plain))
		require.NoError(t, err)
		unzipped, err := zlib.NewReader(packed)
		require.NoError(t, err)
		lines, err := newPNGLines(unzipped, parms)
		require.NoError(t, err)
		found, err := io.ReadAll(lines)
		require.NoError(t, err)
		assert.Equal(t, plain, found, "predictor %d", predictor)
	}
}
