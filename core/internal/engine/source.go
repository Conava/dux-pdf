package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/duxlabs-dev/dux-go/atomicfile"
)

// MaxInMemory is the size up to which a file is read into memory when it is opened. Tests lower it.
var MaxInMemory int64 = 256 << 20

const (
	maxFileSize  = 2 << 30
	headerSearch = 1024 // PDFium accepts a header that starts this far into the file
)

// Restate gives a file as PDFium is to load it, where PDFium would read it wrong. The package that can parse files
// sets it. What it gives is only for PDFium, and never gets into a saved file.
var Restate = func(data io.ReaderAt, size int64) (io.ReaderAt, int64) { return data, size }

// Source is an opened file that never changes.
type Source struct {
	reader     io.ReaderAt
	size       int64
	password   string
	hung       atomic.Int32
	restated   sync.Once
	loaded     io.ReaderAt // what PDFium reads, once asked for
	loadedSize int64
	// Workers holding a forgotten source are closed instead of kept.
	forgotten atomic.Bool

	// For a file that stays on disk. Whoever has sent to reading may use the fields below it.
	reading  chan struct{}
	identity string
	contents *contents
}

// What one pass through the file finds.
type contents struct {
	sum      Checksum
	mentions []int64
	changed  bool // another program wrote to the file before the pass was over
}

type Checksum struct {
	Size   int64
	SHA256 [sha256.Size]byte
}

func NewSource(reader io.ReaderAt, size int64, password string) (*Source, error) {
	if size > maxFileSize {
		return nil, newError(CodeTooLarge, "file has %d bytes, the limit is %d", size, int64(maxFileSize))
	}
	head := make([]byte, min(size, headerSearch))
	if _, err := reader.ReadAt(head, 0); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if !bytes.Contains(head, []byte("%PDF-")) {
		return nil, newError(CodeNotPDF, "file has no PDF header")
	}
	src := &Source{reader: reader, size: size, password: password, reading: make(chan struct{}, 1)}
	if file, ok := reader.(*os.File); ok {
		src.identity = identityOf(file)
	}
	return src, nil
}

// Up to MaxInMemory a file is read at once, so changes on disk can't reach an open document. A larger file stays open
// and is read from there.
func OpenSource(path, password string) (*Source, error) {
	// Without O_NONBLOCK opening a named pipe would wait for a writer.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	src, err := sourceFromFile(file, password)
	if err != nil {
		file.Close()
		return nil, err
	}
	return src, nil
}

func sourceFromFile(file *os.File, password string) (*Source, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, newError(CodeNotPDF, "not a regular file")
	}
	if info.Size() > MaxInMemory {
		return NewSource(file, info.Size(), password)
	}
	data := make([]byte, info.Size())
	n, err := io.ReadFull(file, data)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	src, err := NewSource(bytes.NewReader(data[:n]), int64(n), password)
	if err != nil {
		return nil, err
	}
	file.Close()
	return src, nil
}

func (s *Source) Size() int64 { return s.size }

func (s *Source) forPDFium() (io.ReaderAt, int64) {
	s.restated.Do(func() { s.loaded, s.loadedSize = Restate(s.reader, s.size) })
	return s.loaded, s.loadedSize
}

// ReaderAt is an *os.File for a file that is too large for memory, so it can be copied without reading it.
func (s *Source) ReaderAt() io.ReaderAt { return s.reader }

// Call Engine.Forget first.
func (s *Source) Close() error {
	if c, ok := s.reader.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

func (s *Source) OnDisk() bool {
	_, ok := s.reader.(*os.File)
	return ok
}

// It is empty when the file can't be asked.
func identityOf(file *os.File) string {
	info, err := file.Stat()
	if err != nil {
		return ""
	}
	return atomicfile.Identity(info)
}

var errChanged = errors.New("another program wrote into the opened file")

// Checksum is that of the bytes the document was opened from. For a file on disk it is made once, which can take long.
func (s *Source) Checksum(ctx context.Context) (Checksum, error) {
	if !s.OnDisk() {
		return ChecksumOf(ctx, s.Reader())
	}
	found, err := s.readThrough(ctx)
	switch {
	case err != nil:
		return Checksum{}, err
	case found.changed:
		return Checksum{}, errChanged
	}
	return found.sum, nil
}

// ChecksumOf reads r to its end.
func ChecksumOf(ctx context.Context, r io.Reader) (Checksum, error) {
	hash := sha256.New()
	size, err := io.Copy(hash, &untilDone{ctx, r})
	return Checksum{size, [sha256.Size]byte(hash.Sum(nil))}, err
}

type untilDone struct {
	ctx context.Context
	io.Reader
}

func (r *untilDone) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func (s *Source) lockContents(ctx context.Context) error {
	select {
	case s.reading <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Only one pass runs at a time, and the others wait for what it finds. When it is given up, the next one starts again.
func (s *Source) readThrough(ctx context.Context) (*contents, error) {
	if err := s.lockContents(ctx); err != nil {
		return nil, err
	}
	defer func() { <-s.reading }()
	if s.contents != nil {
		return s.contents, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	hash := sha256.New()
	mentions, err := findByteRanges(ctx, io.TeeReader(s.Reader(), hash), s.size)
	changed := s.identity == "" || identityOf(s.reader.(*os.File)) != s.identity
	if err != nil && !changed {
		return nil, err
	}
	s.contents = &contents{Checksum{s.size, [sha256.Size]byte(hash.Sum(nil))}, mentions, changed}
	return s.contents, ctx.Err()
}

// Intact says whether a file on disk still has the bytes it was opened with. With another date its content decides,
// so only then it is read again.
func (s *Source) Intact(ctx context.Context) (bool, error) {
	file, ok := s.reader.(*os.File)
	if !ok {
		return true, nil
	}
	if err := s.lockContents(ctx); err != nil {
		return false, err
	}
	same := s.identity != "" && identityOf(file) == s.identity && (s.contents == nil || !s.contents.changed)
	<-s.reading
	if same {
		return true, nil
	}
	found, err := s.readThrough(ctx)
	if err != nil || found.changed {
		return false, err
	}
	now := identityOf(file)
	info, err := file.Stat()
	if now == "" || err != nil || info.Size() != s.size {
		return false, err
	}
	sum, err := ChecksumOf(ctx, s.Reader())
	if err != nil || sum != found.sum || identityOf(file) != now {
		return false, err
	}
	if err := s.lockContents(ctx); err != nil {
		return false, err
	}
	s.identity = now
	<-s.reading
	return true, nil
}
