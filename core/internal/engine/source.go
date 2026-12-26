package engine

import (
	"bytes"
	"errors"
	"io"
	"os"
	"sync/atomic"
	"syscall"
)

const (
	maxFileSize  = 2 << 30
	maxInMemory  = 256 << 20
	headerSearch = 1024 // PDFium accepts a header that starts this far into the file
)

// Source is an opened file that never changes.
type Source struct {
	reader   io.ReaderAt
	size     int64
	password string
	stamp    stamp
	hung     atomic.Int32
	// Workers holding a forgotten source are closed instead of kept.
	forgotten atomic.Bool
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
	return &Source{reader: reader, size: size, password: password, stamp: newStamp(reader)}, nil
}

// Up to 256 MB are read into memory, so changes on disk can't reach an open document. A larger file stays open and is
// read from there.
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
	if info.Size() > maxInMemory {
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

// ReaderAt is an *os.File for a file that is too large for memory, so it can be copied without reading it.
func (s *Source) ReaderAt() io.ReaderAt { return s.reader }

// Call Engine.Forget first.
func (s *Source) Close() error {
	if c, ok := s.reader.(io.Closer); ok {
		return c.Close()
	}
	return nil
}
