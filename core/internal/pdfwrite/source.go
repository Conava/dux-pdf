package pdfwrite

import (
	"context"
	"io"

	"github.com/Conava/dux-pdf/core/internal/engine"
)

// A file from outside becomes a source here, so PDFium never gets one that CheckEntries refuses.

// OpenSource is engine.OpenSource for such a file.
func OpenSource(ctx context.Context, path, password string) (*engine.Source, error) {
	file, err := engine.OpenSource(path, password)
	if err != nil {
		return nil, err
	}
	if err := CheckEntries(ctx, file.Reader()); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// NewSource is engine.NewSource for such a file. A refused reader stays the caller's to close.
func NewSource(ctx context.Context, reader io.ReaderAt, size int64, password string) (*engine.Source, error) {
	file, err := engine.NewSource(reader, size, password)
	if err != nil {
		return nil, err
	}
	if err := CheckEntries(ctx, file.Reader()); err != nil {
		return nil, err
	}
	return file, nil
}
