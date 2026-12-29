package session

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/hhrutter/tiff"
	"golang.org/x/image/webp"

	"github.com/Conava/dux-pdf/core/internal/engine"
)

const (
	maxImageFile   = 256 << 20
	maxImagePixels = 100_000_000
	maxImageBytes  = 512 << 20 // decoded
	maxFrames      = 20_000
	maxAllPixels   = 4_000_000_000 // of all pages of a TIFF
	maxImagePDF    = 1 << 30
	minPageSide    = 3
	maxPageSide    = 14400
	maxProgressive = 800_000_000 // bytes for one that builds up in steps
	quickPixels    = 16_000_000  // larger pictures are compressed less, but several times faster
)

// ReasonPixels comes with CodeTooLarge when a picture has too many pixels, however small its file is.
const ReasonPixels = "pixels"

func tooManyPixels(format string, args ...any) *Error {
	err := newError(engine.CodeTooLarge, format, args...)
	err.Reason = ReasonPixels
	return err
}

type imageFormat int

const (
	noImage imageFormat = iota
	pngImage
	jpegImage
	webpImage
	tiffImage
)

type picture struct {
	data   []byte
	format imageFormat
	frames []frame // more than one only in a TIFF
}

type frame struct {
	offset        int64 // of the TIFF directory
	width, height int
	// orientation is the EXIF value from 1 to 8.
	orientation int
	negative    bool // the decoder swaps black and white
	jpeg        bool // a TIFF page made of JPEGs
}

// readPicture returns nil for a file that is no image by its first bytes, whatever its name says.
func readPicture(path string) (*picture, error) {
	if !filepath.IsAbs(path) {
		return nil, newError(CodeInvalid, "path %q is not absolute", path)
	}
	// Without O_NONBLOCK opening a named pipe would wait for a writer.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, err
	}
	head := make([]byte, 12)
	if _, err := io.ReadFull(file, head); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, nil
		}
		return nil, err
	}
	p := &picture{format: formatOf(head)}
	if p.format == noImage {
		return nil, nil
	}
	if info.Size() > maxImageFile {
		return nil, newError(engine.CodeTooLarge, "image file has %d bytes", info.Size())
	}
	p.data = make([]byte, info.Size())
	n, err := file.ReadAt(p.data, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	p.data = p.data[:n]
	return p, p.findFrames()
}

func formatOf(head []byte) imageFormat {
	for magic, format := range map[string]imageFormat{
		"\x89PNG\r\n\x1a\n": pngImage, "\xff\xd8\xff": jpegImage, "II*\x00": tiffImage, "MM\x00*": tiffImage,
	} {
		if bytes.HasPrefix(head, []byte(magic)) {
			return format
		}
	}
	if bytes.HasPrefix(head, []byte("RIFF")) && bytes.HasPrefix(head[8:], []byte("WEBP")) {
		return webpImage
	}
	return noImage
}

func damaged(err error) error { return newError(engine.CodeDamaged, "image: %v", err) }

func (p *picture) findFrames() (err error) {
	// A decoder may panic on a hostile file.
	defer func() {
		if r := recover(); r != nil {
			err = damaged(fmt.Errorf("%v", r))
		}
	}()
	if len(p.data) < 12 {
		return damaged(io.ErrUnexpectedEOF)
	}
	if p.format != tiffImage {
		p.frames = []frame{{orientation: orientation(p.format, p.data)}}
	} else if p.frames, err = tiffFrames(p.data); err != nil {
		return err
	}
	all := int64(0)
	for i := range p.frames {
		config, err := p.config(p.frames[i])
		if err != nil {
			return damaged(err)
		}
		if err := checkSize(config); err != nil {
			return err
		}
		if p.format == jpegImage {
			if err := checkJPEG(p.data); err != nil {
				return err
			}
		}
		if p.frames[i].jpeg && int64(config.Width)*int64(config.Height) > maxProgressive/20 && bytes.Contains(p.data, []byte{0xff, 0xc2, 0}) {
			return tooManyPixels("progressive JPEG of %dx%d pixels in a TIFF", config.Width, config.Height)
		}
		p.frames[i].width, p.frames[i].height = config.Width, config.Height
		all += int64(config.Width) * int64(config.Height)
	}
	if all > maxAllPixels {
		return tooManyPixels("the pages of the image have %d pixels", all)
	}
	return nil
}

func checkSize(config image.Config) error {
	if config.Width < 1 || config.Height < 1 {
		return damaged(fmt.Errorf("%dx%d pixels", config.Width, config.Height))
	}
	perPixel := int64(4)
	if config.ColorModel == color.RGBA64Model || config.ColorModel == color.NRGBA64Model {
		perPixel = 8
	}
	pixels := int64(config.Width) * int64(config.Height)
	if max(config.Width, config.Height) > maxImagePixels || pixels > maxImagePixels || pixels*perPixel > maxImageBytes {
		return tooManyPixels("image of %dx%d pixels", config.Width, config.Height)
	}
	return nil
}

func (p *picture) config(f frame) (image.Config, error) {
	in := bytes.NewReader(p.data)
	switch p.format {
	case pngImage:
		return png.DecodeConfig(in)
	case jpegImage:
		return jpeg.DecodeConfig(in)
	case webpImage:
		return webp.DecodeConfig(in)
	}
	return tiff.DecodeConfigAt(in, f.offset)
}

func (p *picture) decode(f frame) (image.Image, error) {
	in := bytes.NewReader(p.data)
	switch p.format {
	case pngImage:
		return png.Decode(in)
	case jpegImage:
		return jpeg.Decode(in)
	case webpImage:
		return webp.Decode(in)
	}
	decoded, err := tiff.DecodeAt(in, f.offset)
	if gray, ok := decoded.(*image.Gray); ok && f.negative && err == nil {
		for i := range gray.Pix {
			gray.Pix[i] = ^gray.Pix[i]
		}
	}
	return decoded, err
}

// Every page is as wide as asked for.
func (p *picture) pdf(ctx context.Context, width float64) (out *memory, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = damaged(fmt.Errorf("%v", r))
		}
	}()
	out = &memory{limit: maxImagePDF}
	w := &pdfWriter{out: out, offsets: make([]int64, 2)}
	w.write("%%PDF-1.7\n%%\xe2\xe3\xcf\xd3\n")
	kids := make([]string, len(p.frames))
	for i, f := range p.frames {
		page, err := p.page(ctx, w, f, width)
		if err != nil {
			return nil, err
		}
		kids[i] = fmt.Sprintf("%d 0 R", page)
	}
	w.object(1, "<</Type/Catalog/Pages 2 0 R>>")
	w.object(2, "<</Type/Pages/Count %d/Kids[%s]>>", len(kids), strings.Join(kids, " "))
	start := out.size
	w.write("xref\n0 %d\n0000000000 65535 f \n", len(w.offsets)+1)
	for _, offset := range w.offsets {
		w.write("%010d 00000 n \n", offset)
	}
	w.write("trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(w.offsets)+1, start)
	return out, w.err
}

func (p *picture) page(ctx context.Context, w *pdfWriter, f frame, width float64) (number int, err error) {
	decoded, err := p.decode(f)
	if err != nil {
		return 0, damaged(err)
	}
	if size := decoded.Bounds().Size(); size != image.Pt(f.width, f.height) {
		return 0, damaged(fmt.Errorf("%v pixels instead of %dx%d", size, f.width, f.height))
	}
	var drawn int
	if p.format == jpegImage {
		drawn = w.jpeg(p.data, decoded, f)
	} else if drawn, err = w.pixels(ctx, decoded, f); err != nil {
		return 0, err
	}
	ratio := float64(f.height) / float64(f.width)
	if f.orientation > 4 {
		ratio = 1 / ratio
	}
	width = min(width, maxPageSide/ratio)
	width, height := max(width, minPageSide), max(width*ratio, minPageSide)
	content := fmt.Sprintf("q %s cm /Im0 Do Q", placement(f.orientation, width, height))
	number = w.reserve()
	contents := w.reserve()
	w.object(contents, "<</Length %d>>\nstream\n%s\nendstream", len(content), content)
	w.object(number, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 %.4f %.4f]/Contents %d 0 R/Resources<</XObject<</Im0 %d 0 R>>>>>>",
		width, height, contents, drawn)
	return number, w.err
}

// The first error stays in err.
type pdfWriter struct {
	out     *memory
	offsets []int64
	err     error
}

func (w *pdfWriter) Write(data []byte) (int, error) {
	if w.err == nil {
		_, w.err = w.out.Write(data)
	}
	return len(data), w.err
}

func (w *pdfWriter) write(format string, args ...any) { fmt.Fprintf(w, format, args...) }

func (w *pdfWriter) reserve() int {
	w.offsets = append(w.offsets, 0)
	return len(w.offsets)
}

func (w *pdfWriter) object(number int, format string, args ...any) {
	w.offsets[number-1] = w.out.size
	w.write("%d 0 obj\n"+format+"\nendobj\n", append([]any{number}, args...)...)
}

// The length of the data is known only afterwards.
func (w *pdfWriter) stream(entries string, fill func()) int {
	number, length := w.reserve(), w.reserve()
	w.offsets[number-1] = w.out.size
	w.write("%d 0 obj\n<<%s/Length %d 0 R>>\nstream\n", number, entries, length)
	start := w.out.size
	fill()
	size := w.out.size - start
	w.write("\nendstream\nendobj\n")
	w.object(length, "%d", size)
	return number
}

func imageEntries(f frame, space string) string {
	return fmt.Sprintf("/Type/XObject/Subtype/Image/Width %d/Height %d/BitsPerComponent 8/ColorSpace/%s", f.width, f.height, space)
}

func (w *pdfWriter) jpeg(data []byte, decoded image.Image, f frame) int {
	entries := imageEntries(f, "DeviceRGB")
	switch decoded.(type) {
	case *image.Gray:
		entries = imageEntries(f, "DeviceGray")
	case *image.CMYK:
		// Go only reads CMYK with Adobe's marker, and Adobe stores it inverted.
		entries = imageEntries(f, "DeviceCMYK") + "/Decode[1 0 1 0 1 0 1 0]"
	case *image.RGBA:
		// Without this, viewers may take the colors for YCbCr.
		entries += "/DecodeParms<</ColorTransform 0>>"
	}
	return w.stream(entries+"/Filter/DCTDecode", func() { _, _ = w.Write(data) })
}

// It goes row by row, so only the compressed copy of the picture is made.
func (w *pdfWriter) pixels(ctx context.Context, decoded image.Image, f frame) (int, error) {
	bounds := decoded.Bounds()
	level := zlib.DefaultCompression
	if f.width*f.height > quickPixels {
		level = zlib.BestSpeed
	}
	stream := func(entries string, perPixel int, fill func(row []byte, y int)) (int, error) {
		number := w.stream(entries+"/Filter/FlateDecode", func() {
			packed, err := zlib.NewWriterLevel(w, level)
			if err != nil {
				w.err = err
				return
			}
			row := make([]byte, f.width*perPixel)
			for y := bounds.Min.Y; y < bounds.Max.Y && w.err == nil; y++ {
				if w.err = ctx.Err(); w.err == nil {
					fill(row, y)
					_, _ = packed.Write(row)
				}
			}
			_ = packed.Close()
		})
		return number, w.err
	}

	switch gray := decoded.(type) {
	case *image.Gray:
		return stream(imageEntries(f, "DeviceGray"), 1, func(row []byte, y int) {
			copy(row, gray.Pix[gray.PixOffset(bounds.Min.X, y):])
		})
	case *image.Gray16:
		return stream(imageEntries(f, "DeviceGray"), 1, func(row []byte, y int) {
			for x, from := 0, gray.PixOffset(bounds.Min.X, y); x < len(row); x++ {
				row[x] = gray.Pix[from+2*x]
			}
		})
	}
	read := pixelReader(decoded)
	pixels := make([]byte, f.width*4)
	entries := imageEntries(f, "DeviceRGB")
	if o, ok := decoded.(interface{ Opaque() bool }); ok && !o.Opaque() {
		mask, err := stream(imageEntries(f, "DeviceGray"), 1, func(row []byte, y int) {
			read(pixels, y)
			for x := range row {
				row[x] = pixels[4*x+3]
			}
		})
		if err != nil {
			return 0, err
		}
		entries += fmt.Sprintf("/SMask %d 0 R", mask)
	}
	return stream(entries, 3, func(row []byte, y int) {
		read(pixels, y)
		for from, to := 0, 0; to < len(row); from, to = from+4, to+3 {
			row[to], row[to+1], row[to+2] = pixels[from], pixels[from+1], pixels[from+2]
		}
	})
}

// The colors aren't premultiplied.
func pixelReader(decoded image.Image) func(into []byte, y int) {
	bounds := decoded.Bounds()
	left := bounds.Min.X
	switch p := decoded.(type) {
	case *image.NRGBA:
		return func(into []byte, y int) { copy(into, p.Pix[p.PixOffset(left, y):]) }
	case *image.NRGBA64:
		return func(into []byte, y int) {
			for i, from := 0, p.PixOffset(left, y); i < len(into); i++ {
				into[i] = p.Pix[from+2*i]
			}
		}
	case *image.Paletted:
		palette := make([]color.NRGBA, 256)
		for i, c := range p.Palette {
			palette[i] = color.NRGBAModel.Convert(c).(color.NRGBA)
		}
		return func(into []byte, y int) {
			for x, from := 0, p.PixOffset(left, y); 4*x < len(into); x++ {
				c := palette[p.Pix[from+x]]
				into[4*x], into[4*x+1], into[4*x+2], into[4*x+3] = c.R, c.G, c.B, c.A
			}
		}
	// Only WebP comes as YCbCr here.
	case *image.NYCbCrA:
		return func(into []byte, y int) {
			webpRow(into, &p.YCbCr, left, y)
			for x, from := 0, p.AOffset(left, y); 4*x < len(into); x++ {
				into[4*x+3] = p.A[from+x]
			}
		}
	case *image.YCbCr:
		return func(into []byte, y int) { webpRow(into, p, left, y) }
	}
	row := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), 1))
	return func(into []byte, y int) {
		draw.Draw(row, row.Rect, decoded, image.Pt(left, y), draw.Src)
		copy(into, row.Pix)
		for i := 0; i < len(into); i += 4 {
			if alpha := int(into[i+3]); alpha != 0 && alpha != 0xff {
				for c := range 3 {
					into[i+c] = byte(min(int(into[i+c])*0xff/alpha, 0xff))
				}
			}
		}
	}
}

// In WebP brightness goes from 16 to 235, while Go assumes 0 to 255.
func webpRow(into []byte, p *image.YCbCr, left, y int) {
	clamp := func(v int) byte { return byte(min(max((v+1<<15)>>16, 0), 0xff)) }
	for x := 0; 4*x < len(into); x++ {
		at := p.COffset(left+x, y)
		luma := 76309 * (int(p.Y[p.YOffset(left+x, y)]) - 16)
		blue, red := int(p.Cb[at])-128, int(p.Cr[at])-128
		into[4*x] = clamp(luma + 104597*red)
		into[4*x+1] = clamp(luma - 25675*blue - 53279*red)
		into[4*x+2] = clamp(luma + 132201*blue)
		into[4*x+3] = 0xff
	}
}

// memory grows without ever being copied.
type memory struct {
	chunks [][]byte
	starts []int64
	size   int64
	limit  int64
}

const (
	minChunk = 64 << 10
	maxChunk = 4 << 20
)

func (m *memory) Write(data []byte) (int, error) {
	if m.size+int64(len(data)) > m.limit {
		return 0, newError(engine.CodeTooLarge, "the image takes more than %d bytes", m.limit)
	}
	written := len(data)
	for len(data) > 0 {
		last := len(m.chunks) - 1
		if last < 0 || len(m.chunks[last]) == cap(m.chunks[last]) {
			m.starts = append(m.starts, m.size)
			m.chunks = append(m.chunks, make([]byte, 0, min(max(m.size, minChunk), maxChunk)))
			last++
		}
		chunk := m.chunks[last]
		n := min(len(data), cap(chunk)-len(chunk))
		m.chunks[last] = append(chunk, data[:n]...)
		m.size += int64(n)
		data = data[n:]
	}
	return written, nil
}

func (m *memory) ReadAt(into []byte, at int64) (int, error) {
	if at < 0 || at >= m.size {
		return 0, io.EOF
	}
	i, exact := slices.BinarySearch(m.starts, at)
	if !exact {
		i--
	}
	n := 0
	for ; i < len(m.chunks) && n < len(into); i++ {
		n += copy(into[n:], m.chunks[i][at+int64(n)-m.starts[i]:])
	}
	if n < len(into) {
		return n, io.EOF
	}
	return n, nil
}

// placement is the matrix that puts a picture on a page of this size, as PDF operands.
func placement(orientation int, w, h float64) string {
	m := [6]float64{w, 0, 0, h, 0, 0}
	switch orientation {
	case 2:
		m = [6]float64{-w, 0, 0, h, w, 0}
	case 3:
		m = [6]float64{-w, 0, 0, -h, w, h}
	case 4:
		m = [6]float64{w, 0, 0, -h, 0, h}
	case 5:
		m = [6]float64{0, -h, -w, 0, w, h}
	case 6:
		m = [6]float64{0, -h, w, 0, 0, h}
	case 7:
		m = [6]float64{0, h, w, 0, 0, 0}
	case 8:
		m = [6]float64{0, h, -w, 0, w, 0}
	}
	return fmt.Sprintf("%.4f %.4f %.4f %.4f %.4f %.4f", m[0], m[1], m[2], m[3], m[4], m[5])
}

// It is 1 for a file that has none.
func orientation(format imageFormat, data []byte) int {
	switch format {
	case jpegImage:
		return exifOrientation(jpegExif(data))
	case pngImage:
		return exifOrientation(chunk(data[8:], "eXIf", true))
	case webpImage:
		return exifOrientation(bytes.TrimPrefix(chunk(data[12:], "EXIF", false), []byte("Exif\x00\x00")))
	}
	return 1
}

func jpegExif(data []byte) []byte {
	for marker, segment := range jpegSegments(data) {
		if exif, ok := bytes.CutPrefix(segment, []byte("Exif\x00\x00")); marker == 0xe1 && ok {
			return exif
		}
	}
	return nil
}

// It skips junk like Go's decoder does, or a file could show one frame here and another one there.
func jpegSegments(data []byte) iter.Seq2[byte, []byte] {
	const startOfScan, endOfImage = 0xda, 0xd9
	return func(yield func(byte, []byte) bool) {
		for data = data[2:]; len(data) >= 4; {
			marker := data[1]
			switch {
			case data[0] != 0xff:
				data = data[1:]
				continue
			case marker == 0xff:
				data = data[1:]
				continue
			case marker == 0, marker >= 0xd0 && marker <= 0xd7:
				data = data[2:]
				continue
			}
			size := int(binary.BigEndian.Uint16(data[2:]))
			if marker == startOfScan || marker == endOfImage || size < 2 || len(data) < 2+size {
				return
			}
			if !yield(marker, data[4:2+size]) {
				return
			}
			data = data[2+size:]
		}
	}
}

// The decoder reserves memory before it reads the picture, and a progressive one takes five bytes per sample instead of
// one.
func checkJPEG(data []byte) error {
	const progressive, adobe = 0xc2, 0xee
	var frame []byte
	steps, noYCbCr := false, false
	for marker, segment := range jpegSegments(data) {
		switch marker {
		case 0xc0, 0xc1, progressive:
			frame, steps = segment, marker == progressive
		case adobe:
			noYCbCr = len(segment) >= 12 && bytes.HasPrefix(segment, []byte("Adobe")) && segment[11] == 0
		}
	}
	if len(frame) < 6 || len(frame) < 6+3*int(frame[5]) || frame[5] == 0 {
		return damaged(errors.New("the JPEG has no frame"))
	}
	height, width := int64(binary.BigEndian.Uint16(frame[1:])), int64(binary.BigEndian.Uint16(frame[3:]))
	count := int(frame[5])
	var across, down [256]int64
	widest, highest := int64(1), int64(1)
	for i := range count {
		across[i], down[i] = int64(frame[7+3*i]>>4), int64(frame[7+3*i]&15)
		if count == 1 {
			across[i], down[i] = 1, 1
		}
		widest, highest = max(widest, across[i]), max(highest, down[i])
	}
	units := ((width + 8*widest - 1) / (8 * widest)) * ((height + 8*highest - 1) / (8 * highest))
	blocks := int64(0)
	for i := range count {
		blocks += units * across[i] * down[i]
	}
	// Each block takes at least one bit, however plain the picture is.
	if int64(len(data)) < blocks/8 {
		return damaged(fmt.Errorf("%d bytes are too few for %dx%d pixels", len(data), width, height))
	}
	if !steps {
		return nil
	}
	const samples = 64 // of a block
	memory := blocks * samples * 4
	plain := count == 3 && across[0] == widest && down[0] == highest && across[1] == across[2] && down[1] == down[2]
	if plain || count == 1 {
		memory += blocks * samples
	} else {
		memory += units * widest * highest * samples * int64(count) // chroma is kept in full size
	}
	if noYCbCr || count == 4 || count == 3 && frame[6] == 'R' && frame[9] == 'G' && frame[12] == 'B' {
		memory += width * height * 4 // converted into a second picture
	}
	if memory > maxProgressive {
		return newError(engine.CodeTooLarge, "decoding %dx%d pixels takes %d MB", width, height, memory>>20)
	}
	return nil
}

func chunk(data []byte, name string, isPNG bool) []byte {
	for len(data) >= 8 {
		id, size := data[:4], uint64(binary.LittleEndian.Uint32(data[4:]))
		tail := size % 2
		if isPNG {
			id, size, tail = data[4:8], uint64(binary.BigEndian.Uint32(data)), 4
		}
		data = data[8:]
		if uint64(len(data)) < size {
			return nil
		}
		if string(id) == name {
			return data[:size]
		}
		data = data[min(size+tail, uint64(len(data))):]
	}
	return nil
}

func exifOrientation(data []byte) int {
	order, at, ok := tiffStart(data)
	if !ok {
		return 1
	}
	d, _, _ := readDirectory(data, order, at)
	return d.orientation
}

func tiffStart(data []byte) (order binary.ByteOrder, first int64, ok bool) {
	if len(data) < 8 {
		return nil, 0, false
	}
	order = binary.LittleEndian
	if data[0] == 'M' {
		order = binary.BigEndian
	}
	return order, int64(order.Uint32(data[4:])), true
}

// EXIF data is a TIFF directory as well.
type imageDir struct {
	orientation int
	preview     bool // a smaller copy of another page
	compression int
	photometric int // 1 means that 0 is black
}

// In fax data the decoder takes 0 for white in both cases.
func (d imageDir) negative() bool {
	return d.compression >= 2 && d.compression <= 4 && d.photometric == 1
}

// next is 0 when there is no other directory.
func readDirectory(data []byte, order binary.ByteOrder, at int64) (d imageDir, next int64, ok bool) {
	const subfile, compression, photometric, turned = 0x00fe, 0x0103, 0x0106, 0x0112
	d.orientation = 1
	if at < 8 || at+2 > int64(len(data)) {
		return d, 0, false
	}
	count := int(order.Uint16(data[at:]))
	entries := data[at+2:]
	value := func() int {
		const long = 4
		if order.Uint16(entries[2:]) == long {
			return int(order.Uint32(entries[8:]))
		}
		return int(order.Uint16(entries[8:]))
	}
	for ; count > 0 && len(entries) >= 12; count-- {
		switch order.Uint16(entries) {
		case subfile:
			d.preview = value()&1 != 0
		case compression:
			d.compression = value()
		case photometric:
			d.photometric = value()
		case turned:
			if turn := value(); turn >= 1 && turn <= 8 {
				d.orientation = turn
			}
		}
		entries = entries[12:]
	}
	if count > 0 || len(entries) < 4 {
		return d, 0, false
	}
	return d, int64(order.Uint32(entries)), true
}

// Some programs add previews, which are left out.
func tiffFrames(data []byte) ([]frame, error) {
	order, at, _ := tiffStart(data)
	var frames, previews []frame
	seen := map[int64]bool{}
	for at != 0 {
		d, next, ok := readDirectory(data, order, at)
		page := frame{offset: at, orientation: d.orientation, negative: d.negative(), jpeg: d.compression == 6 || d.compression == 7}
		switch {
		case !ok || seen[at]:
			return nil, damaged(errors.New("a page of the TIFF can't be found"))
		case len(seen) >= maxFrames:
			return nil, newError(engine.CodeTooMany, "the TIFF has more than %d pages", maxFrames)
		case d.preview:
			previews = append(previews, page)
		default:
			frames = append(frames, page)
		}
		seen[at] = true
		at = next
	}
	if len(frames) == 0 {
		frames = previews
	}
	if len(frames) == 0 {
		return nil, damaged(errors.New("the TIFF has no page"))
	}
	return frames, nil
}
