package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	_ "unsafe" // for linkname

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/enums"
	pdfiumerrors "github.com/klippa-app/go-pdfium/errors"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/sys"

	"github.com/Conava/dux-pdf/core/internal/typeset"
)

const (
	maxPages       = 20_000
	maxLoadedPages = 4
	leftMargin     = 64
)

// New doesn't wait for PDFium, which compiles in about 2 s the first time and loads from cacheDir in about 60 ms
// afterwards.
func New(cacheDir string) Engine {
	p := newPool(func() (runtime, error) { return startPDFium(cacheDir, sharedMemory) })
	go func() {
		if _, err := p.runtime(); err != nil && !errors.Is(err, ErrClosed) {
			log.Errorf("%v", err)
		}
	}()
	return p
}

// go-pdfium keeps the module in an internal package.
//
//go:linkname pdfiumModule github.com/klippa-app/go-pdfium/internal/pdfium_wasm.Module
var pdfiumModule []byte

type pdfiumRuntime struct {
	pool     pdfium.Pool
	memory   *memory
	starting sync.Mutex
}

// wazero looks up its own version without a lock the first time a cache is made. Close doesn't wait for a start, since
// compiling can't be stopped, so two engines may start at the same time.
var cacheMu sync.Mutex

func compilationCache(dir string) (wazero.CompilationCache, error) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	return wazero.NewCompilationCacheWithDir(dir)
}

var fontFolders = []string{"usr/share/fonts", "usr/local/share/fonts"}

// WithoutSystemFonts hides the fonts of the system from PDFium. It is for tests, whose results must not depend on what is
// installed, and has to be called before an engine is made. Each worker reads all these fonts when it starts.
func WithoutSystemFonts() { fontFolders = nil }

func startPDFium(cacheDir string, shared uint64) (runtime, error) {
	module, err := addCheckpoints(pdfiumModule)
	if err != nil {
		return nil, err
	}
	config := wazero.NewRuntimeConfig().
		WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling)
	if cache, err := compilationCache(cacheDir); err == nil {
		config = config.WithCompilationCache(cache)
	}
	memory := newMemory(shared)
	started, err := webassembly.Init(webassembly.Config{
		Context:  experimental.WithMemoryAllocator(context.Background(), memory),
		WASM:     module,
		MaxTotal: -1,
		// The default would let PDFium see the whole disk.
		FSConfig:      wazero.NewFSConfig().WithFSMount(typeset.FontFS(fontFolders...), "/"),
		RuntimeConfig: config,
		Stdout:        io.Discard,
		Stderr:        io.Discard,
	})
	if err != nil {
		return nil, err
	}
	return &pdfiumRuntime{pool: started, memory: memory}, nil
}

func (r *pdfiumRuntime) start() (started instance, err error) {
	// One at a time, so that the last memory is the one of this instance.
	r.starting.Lock()
	defer r.starting.Unlock()
	// Without an address range or memory for it, starting an instance panics.
	defer func() {
		if p := recover(); p != nil {
			started, err = nil, fmt.Errorf("%v", p)
		}
	}()
	in, err := r.pool.GetInstance(startWait)
	if err != nil {
		return nil, err
	}
	return &pdfiumInstance{in: in, memory: r.memory.newest(), files: map[*fileReader]bool{}}, nil
}

func (r *pdfiumRuntime) onShortage(free func()) { r.memory.whenShort(free) }

func (r *pdfiumRuntime) close() { r.pool.Close() }

type pdfiumInstance struct {
	in     pdfium.Pdfium
	memory *linearMemory
	failed bool
	// Something closed after its last use broke PDFium's memory. The next call is not to blame.
	crashed bool

	bitmap                    references.FPDF_BITMAP
	bitmapWidth, bitmapHeight int

	mu    sync.Mutex // kill comes while a call runs
	files map[*fileReader]bool
	ended bool

	docs []*pdfiumDoc
}

// go-pdfium never lets go of the readers of a killed instance, so the file is taken out of them.
type fileReader struct {
	file atomic.Pointer[io.SectionReader]
}

func (r *fileReader) Read(p []byte) (int, error) {
	if file := r.file.Load(); file != nil {
		return file.Read(p)
	}
	return 0, os.ErrClosed
}

func (r *fileReader) Seek(offset int64, whence int) (int64, error) {
	if file := r.file.Load(); file != nil {
		return file.Seek(offset, whence)
	}
	return 0, os.ErrClosed
}

func (i *pdfiumInstance) broken() bool { return i.failed || i.unfit() != nil }
func (i *pdfiumInstance) interrupt()   { i.memory.stop() }

func (i *pdfiumInstance) swollen() bool {
	size, _ := i.memory.state()
	return size > freeMemory
}

func (i *pdfiumInstance) wasteful() bool { return i.memory.wasteful(i.pages()) }

func (i *pdfiumInstance) pages() int {
	pages := 0
	for _, d := range i.docs {
		pages += len(d.loaded)
	}
	return pages
}

func (i *pdfiumInstance) begin(turn uint64, fresh bool, paused func(waiting bool)) {
	i.memory.begin(turn, fresh, paused)
}

func (i *pdfiumInstance) unfit() error {
	if i.crashed {
		return errCrashed
	}
	switch _, refused := i.memory.state(); refused {
	case tooMuch:
		return newError(CodeTooLarge, "PDFium needs too much memory")
	case noneLeft:
		return ErrNoMemory
	}
	return nil
}

func (i *pdfiumInstance) close() { i.in.Close(); i.dropFiles(); i.docs = nil }
func (i *pdfiumInstance) kill()  { _ = i.in.Kill(); i.dropFiles(); i.docs = nil }

func (i *pdfiumInstance) reader(data io.ReaderAt, size int64) *fileReader {
	r := &fileReader{}
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.ended {
		r.file.Store(io.NewSectionReader(data, 0, size))
		i.files[r] = true
	}
	return r
}

func (i *pdfiumInstance) dropFile(r *fileReader) {
	r.file.Store(nil)
	i.mu.Lock()
	defer i.mu.Unlock()
	delete(i.files, r)
}

func (i *pdfiumInstance) dropFiles() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.ended = true
	for r := range i.files {
		r.file.Store(nil)
	}
	clear(i.files)
}

// check gives PDFium's own errors a code. Anything else is a trap inside the module.
func (i *pdfiumInstance) check(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pdfiumerrors.ErrPassword):
		return &Error{code: CodePassword, err: err}
	case errors.Is(err, pdfiumerrors.ErrFormat), errors.Is(err, pdfiumerrors.ErrFile),
		errors.Is(err, pdfiumerrors.ErrPage), errors.Is(err, pdfiumerrors.ErrSecurity),
		errors.Is(err, pdfiumerrors.ErrUnknown), errors.Is(err, pdfiumerrors.ErrSuccess):
		return &Error{code: CodeDamaged, err: err}
	}
	i.failed = true
	return &Error{code: CodeDamaged, err: fmt.Errorf("PDFium failed: %w", err)}
}

// wazero exports no type for a crash inside the module.
func trapped(err error) bool {
	var exit *sys.ExitError
	return errors.As(err, &exit) || strings.Contains(err.Error(), "wasm error") ||
		strings.Contains(err.Error(), "stack overflow") || strings.Contains(err.Error(), "panic occurred")
}

func (i *pdfiumInstance) open(src *Source) (document, error) {
	data, size := src.forPDFium()
	file := i.reader(data, size)
	request := &requests.OpenDocument{
		FileReader:     file,
		FileReaderSize: size,
	}
	if src.password != "" {
		request.Password = &src.password
	}
	opened, err := i.in.OpenDocument(request)
	if err != nil {
		i.dropFile(file)
		return nil, i.check(err)
	}
	d := &pdfiumDoc{pdfiumInstance: i, src: src, file: file, ref: opened.Document, drawn: map[int]bool{}, fields: map[int][]int{}}
	i.docs = append(i.docs, d)
	return d, nil
}

type pdfiumDoc struct {
	*pdfiumInstance
	src    *Source
	file   *fileReader
	ref    references.FPDF_DOCUMENT
	loaded []loadedPage // most recently used last
	layers layers
	worn   *worn // nil when no page is dressed
	drawn  map[int]bool
	fields map[int][]int // the widgets of each page that was looked at
	// A widget was drawn. The list it is on can belong to other pages too.
	retyped bool
}

type loadedPage struct {
	index int
	ref   references.FPDF_PAGE
}

func (d *pdfiumDoc) close() {
	d.unload(0)
	d.layers.close(d)
	_, err := d.in.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: d.ref})
	d.closed(err)
	d.dropFile(d.file)
	d.docs = slices.DeleteFunc(d.docs, func(other *pdfiumDoc) bool { return other == d })
}

func (d *pdfiumDoc) unload(keep int) {
	if len(d.loaded) > keep {
		d.undress()
	}
	for len(d.loaded) > keep {
		_, err := d.in.FPDF_ClosePage(&requests.FPDF_ClosePage{Page: d.loaded[0].ref})
		d.closed(err)
		d.loaded = slices.Delete(d.loaded, 0, 1)
	}
}

// Decoded pictures belong to their page, so a new page can use the memory of the closed ones.
func (d *pdfiumDoc) makeRoom() {
	open := d.pages()
	if open == 0 {
		return
	}
	fits := d.memory.fits(open)
	for _, other := range d.docs {
		if other != d {
			other.unload(max(0, len(other.loaded)-(open+1-fits)))
			open = d.pages()
		}
	}
	d.unload(max(0, len(d.loaded)-(open+1-fits)))
}

// Only a crash matters. Anything else that can go wrong while closing has no effect.
func (i *pdfiumInstance) closed(err error) {
	if err != nil && trapped(err) {
		i.failed, i.crashed = true, true
	}
}

// The last few pages stay loaded, because parsing one takes as long as drawing a tile. None is dressed afterwards.
func (d *pdfiumDoc) page(index int) (requests.Page, error) {
	d.undress()
	if d.crashed {
		return requests.Page{}, errCrashed
	}
	if i := slices.IndexFunc(d.loaded, func(p loadedPage) bool { return p.index == index }); i >= 0 {
		page := d.loaded[i]
		d.loaded = append(slices.Delete(d.loaded, i, i+1), page)
		return requests.Page{ByReference: &page.ref}, nil
	}
	d.unload(maxLoadedPages - 1)
	d.makeRoom()
	if d.crashed {
		return requests.Page{}, errCrashed
	}
	opened, err := d.in.FPDF_LoadPage(&requests.FPDF_LoadPage{Document: d.ref, Index: index})
	if err != nil {
		return requests.Page{}, d.check(err)
	}
	d.loaded = append(d.loaded, loadedPage{index: index, ref: opened.Page})
	return requests.Page{ByReference: &opened.Page}, nil
}

func (d *pdfiumDoc) Pages() ([]PageBox, error) {
	count, err := d.in.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: d.ref})
	if err != nil {
		return nil, d.check(err)
	}
	switch {
	case count.PageCount < 1:
		return nil, newError(CodeDamaged, "file has no pages")
	case count.PageCount > maxPages:
		return nil, newError(CodeTooMany, "file has %d pages, the limit is %d", count.PageCount, maxPages)
	}
	boxes := make([]PageBox, count.PageCount)
	for i := range boxes {
		size, err := d.in.FPDF_GetPageSizeByIndexF(&requests.FPDF_GetPageSizeByIndexF{Document: d.ref, Index: i})
		if err != nil && trapped(err) {
			return nil, d.check(err)
		}
		// One broken page must not keep the rest of the document closed. It fails when it is drawn.
		boxes[i] = PageBox{Width: 612, Height: 792}
		if err == nil && usable(size.Size.Width) && usable(size.Size.Height) {
			boxes[i] = PageBox{Width: float64(size.Size.Width), Height: float64(size.Size.Height)}
		}
	}
	return boxes, nil
}

func usable(side float32) bool { return side > 0 && side < 1e7 }

func (d *pdfiumDoc) Box(index int) (PageBox, error) {
	page, err := d.page(index)
	if err != nil {
		return PageBox{}, err
	}
	rotation, err := d.in.FPDFPage_GetRotation(&requests.FPDFPage_GetRotation{Page: page})
	if err != nil {
		return PageBox{}, d.check(err)
	}
	bounds, err := d.in.FPDF_GetPageBoundingBox(&requests.FPDF_GetPageBoundingBox{Page: page})
	if err != nil {
		return PageBox{}, d.check(err)
	}
	r := bounds.Rect
	box := PageBox{
		Crop:     [4]float64{float64(r.Left), float64(r.Bottom), float64(r.Right), float64(r.Top)},
		Rotation: int(rotation.PageRotation),
	}
	box.Width, box.Height = box.Crop[2]-box.Crop[0], box.Crop[3]-box.Crop[1]
	if box.Rotation%2 == 1 {
		box.Width, box.Height = box.Height, box.Width
	}
	return box, nil
}

// PDFium asks in between whether to stop. Without these visits a slow page would freeze the whole app: Go stops every
// goroutine for a garbage collection, and it can't stop one inside WebAssembly.
func (d *pdfiumDoc) draw(r RenderRequest, stop func() bool) ([]byte, int, error) {
	page, err := d.dressed(r, stop)
	if err != nil {
		return nil, 0, err
	}
	d.drawn[r.Page] = true
	// PDFium rounds glyph positions left of the bitmap differently, so letters cut by the left edge would
	// not meet the neighboring tile. They are drawn whole and cropped. Larger glyphs are paths, which fit.
	margin := min(leftMargin, max(r.X, 0))
	width := r.Width + margin
	bitmap, err := d.canvas(width, r.Height)
	if err != nil {
		return nil, 0, err
	}
	if _, err := d.in.FPDFBitmap_FillRect(&requests.FPDFBitmap_FillRect{
		Bitmap: bitmap, Width: width, Height: r.Height, Color: 0xffffffff,
	}); err != nil {
		return nil, 0, d.check(err)
	}
	flags := enums.FPDF_RENDER_FLAG_ANNOT
	if r.Bare {
		flags = 0
	}
	drawn, err := d.in.FPDF_RenderPageBitmap_Start(&requests.FPDF_RenderPageBitmap_Start{
		Bitmap: bitmap, Page: page,
		StartX: margin - r.X, StartY: -r.Y, SizeX: r.W, SizeY: r.H,
		Rotate:                 enums.FPDF_PAGE_ROTATION(((r.Rotation % 4) + 4) % 4),
		Flags:                  flags,
		NeedToPauseNowCallback: stop,
	})
	if err != nil {
		return nil, 0, d.check(err)
	}
	// This also frees what the visits needed.
	if _, err := d.in.FPDF_RenderPage_Close(&requests.FPDF_RenderPage_Close{Page: page}); err != nil {
		return nil, 0, d.check(err)
	}
	if drawn.RenderStatus == enums.FPDF_RENDER_STATUS_TOBECONTINUED {
		return nil, 0, errTimeout
	}
	stride, err := d.in.FPDFBitmap_GetStride(&requests.FPDFBitmap_GetStride{Bitmap: bitmap})
	if err != nil {
		return nil, 0, d.check(err)
	}
	if stride.Stride == 0 {
		d.failed = true
		return nil, 0, newError(CodeTooLarge, "no memory for a picture of %dx%d", r.Width, r.Height)
	}
	pixels, err := d.in.FPDFBitmap_GetBuffer(&requests.FPDFBitmap_GetBuffer{Bitmap: bitmap})
	if err != nil {
		return nil, 0, d.check(err)
	}
	return pixels.Buffer[margin*4:], stride.Stride, nil
}

// Most tiles have the same size, so one bitmap is kept.
func (i *pdfiumInstance) canvas(width, height int) (references.FPDF_BITMAP, error) {
	if i.bitmap != "" && i.bitmapWidth == width && i.bitmapHeight == height {
		return i.bitmap, nil
	}
	if i.bitmap != "" {
		_, _ = i.in.FPDFBitmap_Destroy(&requests.FPDFBitmap_Destroy{Bitmap: i.bitmap})
		i.bitmap = ""
	}
	created, err := i.in.FPDFBitmap_Create(&requests.FPDFBitmap_Create{Width: width, Height: height})
	if err != nil {
		return "", i.check(err)
	}
	i.bitmap, i.bitmapWidth, i.bitmapHeight = created.Bitmap, width, height
	return i.bitmap, nil
}
