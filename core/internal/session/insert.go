package session

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"runtime/debug"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/pdfwrite"
)

type Inspection struct {
	Kind       string
	Pages      int
	Restricted bool // the file forbids changes
	Protected  bool // it needs the password to open
}

func (st *Store) Inspect(ctx context.Context, path, password string) (Inspection, error) {
	img, err := readPicture(path)
	if err != nil {
		return Inspection{}, err
	}
	if img != nil {
		return Inspection{Kind: "image", Pages: len(img.frames)}, nil
	}
	file, err := openSource(ctx, path, password)
	if err != nil {
		return Inspection{}, err
	}
	defer st.dropFile(file)
	read := make(chan Inspection, 1)
	err = st.Engine.With(ctx, file, engine.Interactive, func(d engine.Doc) error {
		pages, err := d.Pages()
		if err != nil {
			return err
		}
		info, err := d.Info()
		read <- Inspection{Kind: "pdf", Pages: len(pages), Restricted: info.Restricted(), Protected: info.Encrypted}
		return err
	})
	if err != nil {
		return Inspection{}, err
	}
	found := <-read
	found.Protected = found.Protected && password != "" && st.needsPassword(ctx, file)
	return found, nil
}

// openSource refuses a file that PDFium would take too much memory for, before PDFium gets it.
func openSource(ctx context.Context, path, password string) (*engine.Source, error) {
	file, err := engine.OpenSource(path, password)
	if err != nil {
		return nil, err
	}
	if err := pdfwrite.CheckEntries(ctx, file.Reader()); err != nil {
		file.Close()
		if errors.Is(err, pdfwrite.ErrTooLarge) {
			err = tooLarge(err)
		}
		return nil, err
	}
	return file, nil
}

// The password may only be for the restrictions of the file.
func (st *Store) needsPassword(ctx context.Context, file *engine.Source) bool {
	bare, err := engine.NewSource(file.Reader(), file.Size(), "")
	if err != nil {
		return false
	}
	defer st.Engine.Forget(bare)
	err = st.Engine.With(ctx, bare, engine.Interactive, func(engine.Doc) error { return nil })
	return engine.CodeOf(err) == engine.CodePassword
}

func (st *Store) dropFile(file *engine.Source) {
	st.Engine.Forget(file)
	file.Close()
}

// inserting is held while a file is read. A large picture takes hundreds of megabytes for a moment.
var inserting = make(chan struct{}, 1)

func (s *Session) insert(ctx context.Context, from doc.InsertFrom) (doc.Insertion, error) {
	select {
	case inserting <- struct{}{}:
		defer func() { <-inserting }()
	case <-ctx.Done():
		return doc.Insertion{}, ctx.Err()
	}
	file, origin, err := s.store.openInsertion(ctx, from)
	if err != nil {
		return doc.Insertion{}, err
	}
	file = s.sharingBytes(file)
	pages, err := s.store.pagesToInsert(ctx, file, from.Range)
	if err != nil {
		s.store.dropFile(file)
		return doc.Insertion{}, err
	}
	return doc.Insertion{Source: s.AddSource(file), Origin: origin, Pages: pages}, nil
}

const maxInMemory = 256 << 20 // engine.OpenSource reads larger files from disk

// When the document already holds the same bytes, they are shared. The source stays one of its own: in a saved file,
// pages of one source share their annotations.
func (s *Session) sharingBytes(file *engine.Source) *engine.Source {
	if file.Size() > maxInMemory {
		return file
	}
	for _, id := range s.sourceIDs() {
		known := s.Source(id)
		if known == nil || known.Size() != file.Size() || !sameBytes(known.Reader(), file.Reader()) {
			continue
		}
		if shared, err := engine.NewSource(known.Reader(), known.Size(), file.Password()); err == nil {
			return shared
		}
	}
	return file
}

func sameBytes(a, b io.Reader) bool {
	const size = 256 << 10
	left, right := make([]byte, size), make([]byte, size)
	for {
		n, errA := io.ReadFull(a, left)
		m, errB := io.ReadFull(b, right)
		if !bytes.Equal(left[:n], right[:m]) {
			return false
		}
		if errA != nil || errB != nil {
			atEnd := func(err error) bool { return err == io.EOF || err == io.ErrUnexpectedEOF }
			return atEnd(errA) && atEnd(errB)
		}
	}
}

func (st *Store) pagesToInsert(ctx context.Context, file *engine.Source, pageRange string) ([]doc.SourcePage, error) {
	read := make(chan []engine.PageBox, 1)
	err := st.Engine.With(ctx, file, engine.Interactive, func(d engine.Doc) error {
		boxes, err := d.Pages()
		read <- boxes
		return err
	})
	if err != nil {
		return nil, err
	}
	boxes := <-read
	indexes, err := doc.ParseRange(pageRange, len(boxes))
	if err != nil {
		return nil, err
	}
	pages := make([]doc.SourcePage, len(indexes))
	for i, index := range indexes {
		pages[i] = doc.SourcePage{Index: index, Box: doc.Box{Width: boxes[index].Width, Height: boxes[index].Height}}
	}
	return pages, nil
}

func (st *Store) openInsertion(ctx context.Context, from doc.InsertFrom) (*engine.Source, doc.Origin, error) {
	if from.Kind == doc.KindBlank {
		data := blankPDF(from.Size)
		file, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), "")
		return file, doc.Origin{Kind: doc.KindBlank}, err
	}
	origin := doc.Origin{Kind: doc.KindFile, Path: pathname.Path(from.Path), Range: from.Range}
	img, err := readPicture(from.Path)
	if err != nil {
		return nil, origin, err
	}
	if img != nil {
		hash := sha256.Sum256(img.data)
		origin.SHA256 = hex.EncodeToString(hash[:])
		// The decoded picture is garbage now, up to 512 MB of it.
		defer st.running.Go(debug.FreeOSMemory)
		made, err := img.pdf(ctx, from.Size.Width)
		if err != nil {
			return nil, origin, err
		}
		file, err := engine.NewSource(made, made.size, "")
		return file, origin, err
	}
	file, err := openSource(ctx, from.Path, from.Password)
	if err != nil {
		return nil, origin, err
	}
	if origin.SHA256, err = file.SHA256(); err != nil {
		file.Close()
		return nil, origin, err
	}
	return file, origin, nil
}
