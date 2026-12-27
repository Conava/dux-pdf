package engine

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sync"
	"syscall"
	"testing"
	"weak"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

// Compiling PDFium takes 2 s, so the tests share the result.
var compiled string

func TestMain(m *testing.M) {
	own, _ := os.MkdirTemp("", "dpdf-engine")
	compiled = pdftest.CompileCache(own)
	Unhurried()
	code := m.Run()
	os.RemoveAll(own)
	os.Exit(code)
}

// The pool waits for ever on a callback that ends its goroutine, as a failed require does. Here each callback runs
// on a goroutine of its own.
type testEngine struct{ Engine }

func (e testEngine) With(ctx context.Context, src *Source, prio Priority, fn func(Doc) error) error {
	return e.Engine.With(ctx, src, prio, func(d Doc) error {
		err := errors.New("the callback gave up")
		done := make(chan struct{})
		var caught any
		go func() {
			defer close(done)
			defer func() { caught = recover() }()
			err = fn(d)
		}()
		<-done
		if caught != nil {
			panic(caught) // the pool turns it into an error, as in the app
		}
		return err
	})
}

// Starting an engine takes over a second under the race detector, so the tests share one. A test that kills workers,
// lets a call run into its time limit or needs limits of its own starts its own.
var sharedPool = sync.OnceValue(func() *pool { return New(compiled).(*pool) })

// startEngine also sees to it that a test leaves nothing running and no document open.
func startEngine(t *testing.T) Engine {
	t.Helper()
	p := sharedPool()
	t.Cleanup(func() {
		p.Trim(true)
		p.Trim(false)
		p.mu.Lock()
		defer p.mu.Unlock()
		assert.Zero(t, p.running(), "calls still running")
		assert.Zero(t, p.stuck, "stuck calls")
		assert.Zero(t, p.workers, "workers left")
	})
	return testEngine{p}
}

func openFixture(t *testing.T, data []byte) *Source {
	t.Helper()
	src, err := NewSource(bytes.NewReader(data), int64(len(data)), "")
	require.NoError(t, err)
	return src
}

func TestTilesPutTogetherEqualThePageDrawnInOnePiece(t *testing.T) {
	const tile = 1024
	e := startEngine(t)
	documents := map[string][]byte{
		"mixed":       pdftest.Mixed(),
		"text":        pdftest.Text(1),
		"image":       pdftest.Image(),
		"annotations": pdftest.Annotations(),
	}
	for name, data := range documents {
		src := openFixture(t, data)
		require.NoError(t, e.With(context.Background(), src, Interactive, func(d Doc) error {
			pages, err := d.Pages()
			require.NoError(t, err)
			for i, box := range pages {
				for _, turn := range []int{0, 1} {
					w, h := int(box.Width*2.37), int(box.Height*2.37)
					if turn == 1 {
						w, h = h, w
					}
					whole := RenderRequest{Page: i, Rotation: turn, W: w, H: h, Width: w, Height: h}
					want := make([]byte, w*h*4)
					require.NoError(t, d.Render(whole, want))
					require.False(t, blank(want), "%s page %d drew nothing", name, i)

					got := make([]byte, w*h*4)
					for y := 0; y < h; y += tile {
						for x := 0; x < w; x += tile {
							part := whole
							part.X, part.Y = x, y
							part.Width, part.Height = min(tile, w-x), min(tile, h-y)
							pixels := make([]byte, part.Width*part.Height*4)
							require.NoError(t, d.Render(part, pixels))
							for row := range part.Height {
								copy(got[((y+row)*w+x)*4:], pixels[row*part.Width*4:(row+1)*part.Width*4])
							}
						}
					}
					// Clipping changes how PDFium rounds the edges of shapes by up to 2 of 255.
					assert.LessOrEqual(t, largestDifference(want, got), 2, "%s page %d turned by %d", name, i, turn)
				}
			}
			return nil
		}))
	}
}

func blank(pixels []byte) bool {
	for i := 0; i < len(pixels); i += 4 {
		if pixels[i] != 0xff || pixels[i+1] != 0xff || pixels[i+2] != 0xff {
			return false
		}
	}
	return true
}

// The fourth byte says nothing.
func largestDifference(a, b []byte) int {
	largest := 0
	for i := range a {
		if i%4 != 3 {
			largest = max(largest, int(a[i])-int(b[i]), int(b[i])-int(a[i]))
		}
	}
	return largest
}

func TestPageGeometry(t *testing.T) {
	e := startEngine(t)
	require.NoError(t, e.With(context.Background(), openFixture(t, pdftest.Mixed()), Interactive, func(d Doc) error {
		pages, err := d.Pages()
		require.NoError(t, err)
		want := []PageBox{
			4: {Width: 842, Height: 595, Crop: [4]float64{0, 0, 595, 842}, Rotation: 1},
			6: {Width: 842, Height: 595, Crop: [4]float64{0, 0, 595, 842}, Rotation: 3},
			7: {Width: 440, Height: 620, Crop: [4]float64{60, 80, 500, 700}},
			8: {Width: 620, Height: 440, Crop: [4]float64{60, 80, 500, 700}, Rotation: 1},
		}
		require.Len(t, pages, 9)
		for _, i := range []int{4, 6, 7, 8} {
			box, err := d.Box(i)
			require.NoError(t, err)
			assert.Equal(t, want[i], box)
			assert.Equal(t, PageBox{Width: box.Width, Height: box.Height}, pages[i])
		}
		return nil
	}))
}

func TestBrokenFilesGiveAnErrorWithACode(t *testing.T) {
	e := startEngine(t)
	whole := pdftest.Text(3)
	for _, c := range []struct {
		name, password, code string
		data                 []byte
	}{
		{name: "cut off", data: pdftest.CutOff(), code: CodeDamaged},
		{name: "claims a million pages", data: pdftest.ManyPages(), code: CodeTooMany},
		{name: "no PDF", data: pdftest.NotAPDF(), code: CodeNotPDF},
		{name: "empty", code: CodeNotPDF},
		{name: "header only", data: []byte("%PDF-1.7\n"), code: CodeDamaged},
		{name: "zeros after the header", data: append([]byte("%PDF-1.7\n"), make([]byte, 5000)...), code: CodeDamaged},
		{name: "password missing", data: pdftest.Password(), code: CodePassword},
		{name: "password wrong", data: pdftest.Password(), password: "guess", code: CodePassword},
		{name: "password right", data: pdftest.Password(), password: pdftest.UserPassword},
		{name: "cross-reference table lost", data: pdftest.BadXref()},
		{name: "intact", data: whole},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := openAndDraw(e, c.data, c.password)
			if c.code == "" {
				require.NoError(t, err)
				return
			}
			assert.Equal(t, c.code, CodeOf(err), "%v", err)
		})
	}
	for at := 100; at < len(whole); at += len(whole) / 40 {
		t.Run(fmt.Sprintf("garbage at %d", at), func(t *testing.T) {
			data := bytes.Clone(whole)
			copy(data[at:], bytes.Repeat([]byte{0xff, '<', '<', 0, '['}, 40))
			if err := openAndDraw(e, data, ""); err != nil {
				assert.NotEmpty(t, CodeOf(err), "%v", err)
			}
		})
	}
	require.NoError(t, openAndDraw(e, whole, ""), "the engine still works")
}

func openAndDraw(e Engine, data []byte, password string) error {
	src, err := NewSource(bytes.NewReader(data), int64(len(data)), password)
	if err != nil {
		return err
	}
	return e.With(context.Background(), src, Interactive, func(d Doc) error {
		if _, err := d.Pages(); err != nil {
			return err
		}
		return d.Render(RenderRequest{W: 300, H: 400, Width: 300, Height: 400}, make([]byte, 300*400*4))
	})
}

func TestPartOfAHugePageAndAPageTooLarge(t *testing.T) {
	e := startEngine(t)
	require.NoError(t, e.With(context.Background(), openFixture(t, pdftest.HugePage()), Interactive, func(d Doc) error {
		pixels := make([]byte, 1024*1024*4)
		request := RenderRequest{W: maxSide, H: maxSide, Y: 48_000, X: 7_000, Width: 1024, Height: 1024}
		require.NoError(t, d.Render(request, pixels))
		assert.False(t, blank(pixels))
		request.W++
		assert.Equal(t, CodeTooLarge, CodeOf(d.Render(request, pixels)))
		request.W = maxSide
		assert.Equal(t, CodeTooLarge, CodeOf(d.Render(request, pixels[1:])), "too few bytes for the picture")
		request.Width, request.Height = maxArea/1024+1, 1024
		assert.Equal(t, CodeTooLarge, CodeOf(d.Render(request, pixels)), "too many pixels at once")
		return nil
	}))
}

func TestOnlyARegularFileOfABoundedSizeIsOpened(t *testing.T) {
	e := startEngine(t)
	dir := t.TempDir()
	path, pipe := filepath.Join(dir, "a.pdf"), filepath.Join(dir, "pipe")
	require.NoError(t, os.WriteFile(path, pdftest.Text(1), 0o600))
	require.NoError(t, syscall.Mkfifo(pipe, 0o600))

	src, err := OpenSource(path, "")
	require.NoError(t, err)
	defer src.Close()
	require.NoError(t, os.WriteFile(path, []byte("gone"), 0o600))
	require.NoError(t, e.With(context.Background(), src, Interactive, func(d Doc) error {
		return d.Render(RenderRequest{W: 30, H: 40, Width: 30, Height: 40}, make([]byte, 30*40*4))
	}), "a change on disk reached the open file")

	// Without a writer, opening a pipe would wait for one.
	for _, other := range []string{pipe, dir} {
		_, err := OpenSource(other, "")
		assert.Equal(t, CodeNotPDF, CodeOf(err), "%s: %v", other, err)
	}
	_, err = NewSource(bytes.NewReader(nil), maxFileSize+1, "")
	assert.Equal(t, CodeTooLarge, CodeOf(err))
}

func TestAWorkerThatEndedDoesNotKeepTheFile(t *testing.T) {
	rt, err := startPDFium(compiled, sharedMemory)
	require.NoError(t, err)
	defer rt.close()
	ends := map[string]func(instance, document){
		"closed":          func(i instance, _ document) { i.close() },
		"killed":          func(i instance, _ document) { i.kill() },
		"document closed": func(_ instance, d document) { d.close() },
	}
	for name, end := range ends {
		// Of a page that was drawn, the annotations are read from a second document.
		file, inst := func() (weak.Pointer[bytes.Reader], instance) {
			reader := bytes.NewReader(pdftest.Annotations())
			src, err := NewSource(reader, reader.Size(), "")
			require.NoError(t, err)
			inst, err := rt.start()
			require.NoError(t, err)
			d, err := inst.open(src)
			require.NoError(t, err)
			_, _, err = d.draw(RenderRequest{W: 100, H: 100, Width: 100, Height: 100}, never)
			require.NoError(t, err)
			_, err = d.Annots(0, func() bool { return false })
			require.NoError(t, err)
			end(inst, d)
			return weak.Make(reader), inst
		}()
		await.Until(t, func() bool { goruntime.GC(); return file.Value() == nil }, "the file to be let go: "+name)
		goruntime.KeepAlive(inst)
	}

	// go-pdfium holds on to more when the drawing was cut off in the middle.
	file := func() weak.Pointer[bytes.Reader] {
		reader := bytes.NewReader(blended(3000))
		src, err := NewSource(reader, reader.Size(), "")
		require.NoError(t, err)
		inst, err := rt.start()
		require.NoError(t, err)
		d, err := inst.open(src)
		require.NoError(t, err)
		page := guarded{open: func() (document, error) { return d, nil }, dog: newWatchdog()}
		end := onCheckpoint(t, inst, func(n int) {
			if n == 1000 {
				inst.interrupt()
			}
		})
		err = page.Render(RenderRequest{W: 595, H: 842, Width: 595, Height: 842}, make([]byte, 595*842*4))
		end()
		require.Error(t, err)
		require.True(t, inst.broken())
		inst.kill()
		return weak.Make(reader)
	}()
	await.Until(t, func() bool { goruntime.GC(); return file.Value() == nil }, "the file of the drawing cut off to be let go")
}

func TestOnlyTheExpectedModuleGetsCheckpoints(t *testing.T) {
	_, err := addCheckpoints(pdfiumModule)
	require.NoError(t, err)
	number := func(data []byte) (int, int) {
		n, length := binary.Uvarint(data)
		return int(n), length
	}
	sized := func(out, body []byte) []byte { return append(binary.AppendUvarint(out, uint64(len(body))), body...) }
	// A module is a header of 8 bytes and sections, each with its number and size.
	module := func(change func(id byte, body []byte) []byte) []byte {
		out := bytes.Clone(pdfiumModule[:8])
		for rest := pdfiumModule[8:]; len(rest) > 0; {
			size, length := number(rest[1:])
			id, body := rest[0], rest[1+length:][:size]
			out = sized(append(out, id), change(id, bytes.Clone(body)))
			rest = rest[1+length+size:]
		}
		return out
	}
	lastFunction := func(body []byte, change func([]byte) []byte) []byte {
		count, at := number(body)
		for range count - 1 {
			size, length := number(body[at:])
			at += length + size
		}
		size, length := number(body[at:])
		return sized(body[:at], change(body[at+length:][:size]))
	}
	for name, change := range map[string]func(id byte, body []byte) []byte{
		"stack below the data": func(id byte, body []byte) []byte {
			if id == sectionGlobal {
				return append(binary.AppendUvarint([]byte{1, 0x7f, 1, opConst}, 512), opEnd)
			}
			return body
		},
		"code after the end": func(id byte, body []byte) []byte {
			if id == sectionCode {
				return lastFunction(body, func(code []byte) []byte { return append(code, 1) })
			}
			return body
		},
		"no end": func(id byte, body []byte) []byte {
			if id == sectionCode {
				return lastFunction(body, func(code []byte) []byte { return code[:len(code)-1] })
			}
			return body
		},
		"an imported variable": func(id byte, body []byte) []byte {
			if id == sectionImport {
				count, length := number(body)
				out := append(binary.AppendUvarint(nil, uint64(count+1)), body[length:]...)
				return append(out, 1, 'e', 1, 'v', 3, 0x7f, 0)
			}
			return body
		},
	} {
		changed, err := addCheckpoints(module(change))
		assert.ErrorIs(t, err, errModule, name)
		assert.Nil(t, changed)
	}
}
