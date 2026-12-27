package engine

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

const mb = 1 << 20

func taken(m *memory, shared uint64) *linearMemory {
	l := m.Allocate(0, 2048*mb).(*linearMemory)
	l.Reallocate(freeMemory + shared)
	return l
}

// waits returns once this many requests are waiting for memory.
func waits(t *testing.T, m *memory, requests int) {
	t.Helper()
	await.Until(t, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.waiters == requests
	}, "a request to wait for memory")
}

// Whatever others took, an instance gets its free share. Beyond all there is, only a new one blames the page.
func TestOnlyANewInstanceSaysThatAPageNeedsTooMuch(t *testing.T) {
	m := newMemory(100 * mb)
	hog, small := taken(m, 100*mb), taken(m, 0)
	assert.Len(t, small.Reallocate(freeMemory), freeMemory)
	for fresh, want := range map[bool]refusal{false: noneLeft, true: tooMuch} {
		l := taken(m, 0)
		l.begin(1, fresh, nil)
		assert.Nil(t, l.Reallocate(freeMemory+101*mb))
		_, refused := l.state()
		assert.Equal(t, want, refused, "new instance: %t", fresh)
		l.Free()
	}
	hog.Free()
	small.Free()
}

func TestMemoryOthersTookIsWaitedFor(t *testing.T) {
	m := newMemory(100 * mb)
	hog, other := taken(m, 90*mb), taken(m, 0)
	grown := make(chan []byte, 1)
	go func() { grown <- other.Reallocate(freeMemory + 50*mb) }()
	waits(t, m, 1)
	assert.Empty(t, grown, "did not wait")
	first := hog.Reallocate(freeMemory + 90*mb) // as large as it is, so only its bytes
	first[5] = 7
	hog.Free()
	assert.Len(t, await.Next(t, grown, "the memory"), freeMemory+50*mb)

	next := taken(m, 0)
	again := next.Reallocate(freeMemory)
	assert.Equal(t, &first[0], &again[0], "the address range is used again")
	assert.Zero(t, again[5])
}

func TestWhenAllWaitTheLatestRequestGivesWay(t *testing.T) {
	m := newMemory(100 * mb)
	early, late := taken(m, 40*mb), taken(m, 60*mb)
	early.begin(1, true, nil)
	late.begin(2, true, nil)
	earlyGrown, lateGrown := make(chan []byte), make(chan []byte)
	go func() { earlyGrown <- early.Reallocate(freeMemory + 90*mb) }()
	waits(t, m, 1)
	go func() { lateGrown <- late.Reallocate(freeMemory + 70*mb) }()
	assert.Nil(t, await.Next(t, lateGrown, "the later request to give way"))
	_, refused := late.state()
	assert.Equal(t, noneLeft, refused, "that says nothing about its page")
	late.Free()
	assert.NotNil(t, await.Next(t, earlyGrown, "the earlier request"))

	// Its request starts over and waits, although it is the latest: it has nothing to give.
	again := taken(m, 0)
	again.begin(2, true, nil)
	go func() { lateGrown <- again.Reallocate(freeMemory + 70*mb) }()
	waits(t, m, 1)
	assert.True(t, early.wasteful(1), "somebody waits for what it has")
	early.Free()
	assert.NotNil(t, await.Next(t, lateGrown, "the request made again"))
	assert.False(t, again.wasteful(1))
	assert.True(t, again.wasteful(2))
}

// Decoding one of these pictures takes over 100 MB, because it is a progressive JPEG, and its page keeps it.
func scans(pages int) []byte {
	const width, height = 4960, 7016
	var jpeg bytes.Buffer
	segment := func(marker byte, data ...byte) {
		jpeg.Write([]byte{0xff, marker, 0, byte(len(data) + 2)})
		jpeg.Write(data)
	}
	jpeg.Write([]byte{0xff, 0xd8})
	segment(0xdb, append([]byte{0}, bytes.Repeat([]byte{1}, 64)...)...)
	segment(0xc2, 8, height>>8, height&0xff, width>>8, width&0xff, 3, 1, 0x22, 0, 2, 0x11, 0, 3, 0x11, 0)
	segment(0xc4, append([]byte{0, 1}, make([]byte, 16)...)...) // the bit 0 means no difference to the last block
	segment(0xda, 3, 1, 0, 2, 0, 3, 0, 0, 0, 0)
	jpeg.Write(make([]byte, (width+15)/16*((height+15)/16)*6/8+1))
	jpeg.Write([]byte{0xff, 0xd9})
	picture := pdfStream(fmt.Sprintf("/Type/XObject/Subtype/Image/Width %d/Height %d/ColorSpace/DeviceRGB/BitsPerComponent 8/Filter/DCTDecode", width, height), jpeg.String())
	kids := ""
	objects := []string{"<</Type/Catalog/Pages 2 0 R>>", "", pdfStream("", "595 0 0 842 0 0 cm /I Do")}
	for i := range pages {
		kids += fmt.Sprintf("%d 0 R ", 4+2*i)
		objects = append(objects,
			fmt.Sprintf("<</Type/Page/Parent 2 0 R/Contents 3 0 R/MediaBox[0 0 595 842]/Resources<</XObject<</I %d 0 R>>>>>>", 5+2*i), picture)
	}
	objects[1] = fmt.Sprintf("<</Type/Pages/Count %d/Kids[%s]>>", pages, kids)
	return pdfFile(objects...)
}

func startEngineWith(t *testing.T, shared uint64) Engine {
	t.Helper()
	e := testEngine{newPool(func() (runtime, error) { return startPDFium(compiled, shared) })}
	t.Cleanup(func() { assert.NoError(t, e.Close()) })
	return e
}

func TestLargeScansAreAllDrawn(t *testing.T) {
	const pages = 14
	data := scans(pages)
	tests := map[string]struct {
		shared            uint64
		documents, atOnce int
		code              string
	}{
		"one after the other":             {sharedMemory, 1, 1, ""},
		"three at once":                   {sharedMemory, 1, 3, ""},
		"three at once in four documents": {sharedMemory, 4, 3, ""},
		"when only one fits at a time":    {200 * mb, 1, 3, ""},
		"when not even one fits":          {40 * mb, 1, 3, CodeTooLarge},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			e := startEngineWith(t, test.shared)
			var documents []*Source
			for range test.documents {
				documents = append(documents, openFixture(t, data))
			}
			var running sync.WaitGroup
			for first := range test.atOnce {
				running.Go(func() {
					for page := first; page < pages; page += test.atOnce {
						err := renderPage(e, documents[page%len(documents)], page)
						if assert.Equal(t, test.code, CodeOf(err)) && test.code == "" {
							assert.NoError(t, err)
						}
					}
				})
			}
			running.Wait()
		})
	}
}

func TestAPageThatNeedsTooMuchMemoryFailsAlone(t *testing.T) {
	// Filling all of sharedMemory takes long.
	e := startEngineWith(t, 100*mb)
	// Every level draws the next ten times, and PDFium keeps all of it.
	const levels = 9
	forms := make([]string, levels)
	for i := range forms {
		content, resources := "0 0 1 1 re f", ""
		if i < levels-1 {
			content = strings.Repeat("/N Do ", 10)
			resources = fmt.Sprintf("/Resources<</XObject<</N %d 0 R>>>>", 5+i+1)
		}
		forms[i] = pdfStream("/Type/XObject/Subtype/Form/BBox[0 0 595 842]"+resources, content)
	}
	bomb := openFixture(t, onePage("/MediaBox[0 0 595 842]/Resources<</XObject<</N 5 0 R>>>>", "", "/N Do", forms...))
	healthy := openFixture(t, pdftest.Text(3))
	failed := make(chan error, 2)
	for range 2 {
		go func() { failed <- renderPage(e, bomb, 0) }()
	}
	for len(failed) < 2 {
		require.NoError(t, renderPage(e, healthy, 1))
	}
	for range 2 {
		assert.Equal(t, CodeTooLarge, CodeOf(<-failed))
	}
	require.NoError(t, renderPage(e, healthy, 2))
}

func renderPage(e Engine, src *Source, page int) error {
	return e.With(context.Background(), src, Interactive, func(d Doc) error {
		return d.Render(RenderRequest{Page: page, W: 595, H: 842, Width: 595, Height: 842}, make([]byte, 595*842*4))
	})
}

func TestAnInstanceThatCannotStartIsAnError(t *testing.T) {
	rt, err := startPDFium(compiled, sharedMemory)
	require.NoError(t, err)
	defer rt.close()
	m := rt.(*pdfiumRuntime).memory
	m.reserve = 1 << 60
	_, err = rt.start()
	assert.ErrorContains(t, err, "reserve memory")
	m.reserve = maxMemory
	inst, err := rt.start()
	require.NoError(t, err)
	inst.close()
}

func deflated(part string, times int) string {
	return string(pdftest.Deflate([]byte(strings.Repeat(part, times))))
}

func TestALongCallStopsAndFreezesNothing(t *testing.T) {
	var lines strings.Builder
	for i := range 40_000 {
		fmt.Fprintf(&lines, " %d %d l", i*7919%595, i*104729%842)
	}
	const page = "/MediaBox[0 0 595 842]"
	rt, err := startPDFium(compiled, sharedMemory)
	require.NoError(t, err)
	defer rt.close()
	draw := func(d document) error {
		_, _, err := d.draw(RenderRequest{W: 1190, H: 1684, Width: 1024, Height: 1024}, never)
		return err
	}
	// Each case is interrupted at a checkpoint it only reaches when its long loops have them. Without one in the loop
	// over the digits, that drawing has under 3000, without one in the loop over the bits of the predictor under 100,
	// and without one in the loop over those of the fax under 2000.
	const bits = 1 << 20 // zeros, a megabyte of them
	predictor := fmt.Sprintf("/Filter/FlateDecode/DecodeParms<</Predictor 2/Colors 1/BitsPerComponent 1/Columns %d>>", 8*bits)
	const fax = "/Type/XObject/Subtype/Image/Width 1728/Height 2000/BitsPerComponent 1/ColorSpace/DeviceGray" +
		"/Filter[/FlateDecode/CCITTFaxDecode]/DecodeParms[<<>><</K 0/Columns 1728/Rows 2000>>]"
	tests := map[string]struct {
		data []byte
		at   int
		do   func(document) error
	}{
		"one object that takes long":  {onePage(page, "", "[1 1] 0 d 0 0 m"+lines.String()+" S"), 20_000, draw},
		"digits that unfold":          {onePage(page, "/Filter[/FlateDecode/ASCIIHexDecode]", deflated(strings.Repeat("20", 1<<15), 5000)), 100_000, draw},
		"content unpacked bit by bit": {onePage(page, predictor, deflated("\x00", bits)), 5_000, draw},
		"an empty fax": {onePage(page+"/Resources<</XObject<</I 5 0 R>>>>", "", "595 0 0 842 0 0 cm /I Do",
			pdfStream(fax, deflated("\x00", bits))), 5_000, draw},
		"loading a page": {onePage(page, "", strings.Repeat("0 0 1 1 re f\n", 2_000_000)), 10_000, func(d document) error {
			_, err := d.Text(0)
			return err
		}},
	}
	for name, test := range tests {
		inst, err := rt.start()
		require.NoError(t, err)
		d, err := inst.open(openFixture(t, test.data))
		require.NoError(t, err)
		reached := 0
		end := onCheckpoint(t, inst, func(n int) {
			if reached = n; n == test.at {
				inst.interrupt()
			}
		})
		err = test.do(d)
		end()
		assert.Error(t, err, name)
		assert.Equal(t, test.at, reached, "%s: it ends at the checkpoint where it is interrupted", name)
		assert.True(t, inst.broken())
		inst.kill()
	}
}
