package pdfwrite

import (
	"bytes"
	"context"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func TestAFileThatUnfoldsIsRefusedBeforeItTakesMemory(t *testing.T) {
	for name, data := range map[string][]byte{
		"entries for one object":     pdftest.Unfolding(1_000_000),
		"few entries for one object": pdftest.Unfolding(15_000),
		"entries for one stream":     pdftest.UnfoldingStreams(2_000, 50_000),
		"objects inside of objects":  pdftest.Overlapping(20_000),
		"streams with many objects":  pdftest.Claiming(100, 50_000),
		"a long list":                pdftest.LongList(7_000_000),
		"a longer list":              pdftest.LongList(100_000_000),
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			start := time.Now()
			_, err := Inspect(t.Context(), bytes.NewReader(data), "")
			runtime.ReadMemStats(&after)
			allocated := (after.TotalAlloc - before.TotalAlloc) >> 20
			t.Logf("%d KB, %v, %d MB allocated in total: %v", len(data)>>10, time.Since(start), allocated, err)
			assert.ErrorIs(t, err, ErrTooLarge)
			assert.Less(t, allocated, uint64(900))
		})
	}
}

func TestOneFileAtATimeIsParsed(t *testing.T) {
	parsing <- struct{}{}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err := Inspect(ctx, section(pdftest.Text(1)), "")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.NotErrorIs(t, err, ErrTooLarge)
	<-parsing
	_, err = Inspect(t.Context(), section(pdftest.Text(1)), "")
	require.NoError(t, err)
}

func TestTheSizeOfSoundFilesIsFine(t *testing.T) {
	files := map[string][]byte{
		"packed": repacked(t, pdftest.Annotations()),
		"many":   pdftest.ManyObjects(200_000, true),
	}
	for name, make := range pdftest.Fixtures() {
		files[name] = make()
	}
	for _, name := range []string{"cut-off.pdf", "bad-xref.pdf", "not-a-pdf.pdf"} {
		assert.Error(t, CheckSize(t.Context(), bytes.NewReader(files[name])), name)
		assert.NotErrorIs(t, CheckSize(t.Context(), bytes.NewReader(files[name])), ErrTooLarge, name)
		delete(files, name)
	}
	files["added to"] = appended(t, files["packed"], "", Changes{Pages: pagesOf(2, Page{Page: &doc.Page{Added: samples()}})})
	files["spaces before the data"] = padded(files["packed"])
	for name, data := range files {
		assert.NoError(t, CheckSize(t.Context(), bytes.NewReader(data)), name)
	}
}

// padded has spaces between the dictionary of its cross-references and their data. They stand last, so nothing else
// moves.
func padded(data []byte) []byte {
	at := bytes.LastIndex(data, []byte("\nstream"))
	return slices.Concat(data[:at], bytes.Repeat([]byte(" "), 40), data[at:])
}
