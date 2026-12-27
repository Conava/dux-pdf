// Package pdfwrite adds changes to a PDF file without touching the bytes it already has, so signatures stay valid and
// annotations of other apps stay as they are.
package pdfwrite

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"golang.org/x/text/encoding/charmap"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

// ErrDraw has nothing to do with the file.
var ErrDraw = errors.New("annotation can't be drawn")

const maxDepth = 100

// Originals are needed only when some of them changed.
type Page struct {
	*doc.Page
	Originals []doc.FileAnnot
	Origin    *Origin // where the page was copied from, nil for one that was in the file before
}

func (p Page) touched() bool { return len(p.Added)+len(p.Changed)+len(p.Deleted) > 0 }

type Changes struct {
	Pages []Page // all of them, in the file's order
	Info  Info
	// Encrypted says what another reader found. An addition to an encrypted file that isn't encrypted itself would make
	// the whole file unreadable.
	Encrypted bool
	Metadata  Metadata
}

type Origin struct {
	File     *io.SectionReader
	Password string
}

type Info struct {
	Old, New          doc.Meta
	Creator, Producer string
	Created           time.Time
	// A zero Modified leaves the description alone unless it was edited.
	Modified time.Time
}

// Every use of a file is inside alone.
type file struct {
	*model.Context
	ctx     context.Context
	data    source
	pages   []types.IndirectRef
	weighed map[int]bool
	left    int // elements of objects still to follow
	// unusable says that settings of layers were there but damaged.
	unusable bool
}

func configuration(cmd model.CommandMode, password string) (*model.Configuration, error) {
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	if err != nil {
		return nil, err
	}
	conf.Cmd = cmd
	conf.UserPW, conf.OwnerPW = password, password
	conf.Offline = true
	conf.PreserveInfoDict = true
	return conf, nil
}

func read(ctx context.Context, data source, password string, cmd model.CommandMode) (*file, error) {
	try := func(password string) (*model.Context, error) {
		conf, err := configuration(cmd, password)
		if err != nil {
			return nil, err
		}
		return parse(ctx, data, conf)
	}
	parsed, err := try(password)
	if errors.Is(err, pdfcpu.ErrWrongPassword) {
		// Files older than PDF 2.0 don't say how a password was encoded.
		if latin, latinErr := charmap.Windows1252.NewEncoder().String(password); latinErr == nil && latin != password {
			parsed, err = try(latin)
		}
	}
	if err != nil {
		return nil, err
	}
	f := &file{Context: parsed, ctx: ctx, data: data, weighed: map[int]bool{}, left: fewElements + int(data.Size()/4)}
	root, err := f.Pages()
	if err != nil {
		return nil, err
	}
	return f, f.collectPages(*root, map[int]bool{}, 0)
}

func (f *file) collectPages(node types.IndirectRef, seen map[int]bool, depth int) error {
	number := node.ObjectNumber.Value()
	if depth > maxDepth || seen[number] {
		return errors.New("page tree has a loop")
	}
	seen[number] = true
	d, err := f.DereferenceDict(node)
	if err != nil {
		return err
	}
	if d["Kids"] == nil {
		delete(seen, number) // the same page may be listed twice
		f.pages = append(f.pages, node)
		return f.spend(1)
	}
	kids, err := f.DereferenceArray(d["Kids"])
	if err != nil {
		return err
	}
	for _, kid := range kids {
		ref, ok := kid.(types.IndirectRef)
		if !ok {
			return errors.New("page tree has an entry that is no page")
		}
		if err := f.collectPages(ref, seen, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (f *file) annots(page int) (types.Dict, types.Array, error) {
	d, err := f.DereferenceDict(f.pages[page])
	if err != nil {
		return nil, nil, err
	}
	list, err := f.DereferenceArray(d["Annots"])
	if err != nil {
		return nil, nil, err
	}
	// Pages may share a list.
	return d, slices.Clone(list), f.spend(len(list))
}

func (w *writer) relist(page int, d types.Dict, list types.Array) error {
	d["Annots"] = list
	w.rewrite(w.pages[page])
	return w.spend(elements(list, 0))
}

// before is what Inspect says about the file without the changes.
func Append(ctx context.Context, data *io.SectionReader, password string, changes Changes) (out []byte, before Report, err error) {
	out, err = sharing(ctx, shareOf(data.Size()), func(ctx context.Context) ([]byte, error) {
		w, err := open(ctx, data, password, changes.Encrypted)
		if err != nil {
			return nil, err
		}
		if before, err = w.report(); err != nil {
			return nil, err
		}
		return w.append(ctx, data, changes)
	})
	return out, before, err
}

func (w *writer) append(ctx context.Context, data *io.SectionReader, changes Changes) ([]byte, error) {
	if err := w.putMetadata(changes.Metadata); err != nil {
		return nil, err
	}
	if len(w.pages) != len(changes.Pages) {
		return nil, fmt.Errorf("file has %d pages instead of %d", len(w.pages), len(changes.Pages))
	}
	if err := w.imported(ctx, changes); err != nil {
		return nil, fmt.Errorf("inserted pages: %w", err)
	}
	if err := w.fill(changes.Pages); err != nil {
		return nil, fmt.Errorf("form: %w", err)
	}
	for i, page := range changes.Pages {
		if page.touched() {
			if err := w.page(i, page); err != nil {
				return nil, fmt.Errorf("page %d: %w", i+1, err)
			}
		}
		if page.Rotation%4 != 0 {
			if err := w.keepUpright(i, page.Rotation); errors.Is(err, ErrTooLarge) {
				return nil, err
			}
		}
		if page.Origin != nil {
			if err := w.dropEmpty(i); err != nil {
				return nil, fmt.Errorf("page %d: %w", i+1, err)
			}
		}
	}
	if err := w.ownNames(changes); err != nil {
		return nil, fmt.Errorf("copied pages: %w", err)
	}
	if err := w.info(changes.Info); err != nil {
		return nil, fmt.Errorf("document information: %w", err)
	}
	tail, err := w.tail(ctx, data)
	if err != nil {
		return nil, err
	}
	out := make([]byte, data.Size()+int64(len(tail)))
	if _, err := io.ReadFull(io.NewSectionReader(data, 0, data.Size()), out[:data.Size()]); err != nil {
		return nil, err
	}
	copy(out[data.Size():], tail)
	return out, nil
}

func open(ctx context.Context, data *io.SectionReader, password string, encrypted bool) (*writer, error) {
	// What a protected file allows was checked before, and pdfcpu doesn't know that fields may be allowed alone.
	f, err := read(ctx, data, password, model.LISTINFO)
	if err != nil {
		return nil, err
	}
	if encrypted != (f.EncKey != nil) {
		return nil, errors.New("pdfcpu doesn't see how the file is encrypted")
	}
	return &writer{file: f, pictures: map[[32]byte]types.IndirectRef{}}, f.prepareIncrement(data)
}

func (w *writer) tail(ctx context.Context, data *io.SectionReader) ([]byte, error) {
	if len(w.Write.ObjNrs) == 0 {
		return nil, nil
	}
	slices.Sort(w.Write.ObjNrs)
	w.Write.ObjNrs = slices.Compact(w.Write.ObjNrs)
	var b bytes.Buffer
	last := make([]byte, 1)
	if _, err := data.ReadAt(last, data.Size()-1); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if last[0] != '\n' && last[0] != '\r' {
		b.WriteByte('\n')
	}
	w.Write.Offset = data.Size() + int64(b.Len())
	err := api.WriteIncrement(ctx, w.Context, &b)
	return b.Bytes(), err
}

// The addition has the style of the file's own last one.
func (f *file) prepareIncrement(data io.ReaderAt) error {
	start := make([]byte, 5)
	if _, err := data.ReadAt(start, 0); err != nil || string(start) != "%PDF-" {
		return errors.New("something stands in front of the header, which shifts all offsets")
	}
	at := make([]byte, 4096)
	n, err := data.ReadAt(at, *f.Write.OffsetPrevXRef)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	// pdfcpu repairs a wrong table on its own, but the addition would point other apps back to it.
	at = bytes.TrimLeft(at[:n], "\x00\t\n\f\r ")
	switch {
	case bytes.HasPrefix(at, []byte("xref")):
		f.WriteXRefStream = false
	case isXRefStream(at):
		f.WriteXRefStream = true
	default:
		return errors.New("cross-reference table is not where the file says")
	}
	f.WriteObjectStream = false
	f.Write.Increment = true
	// pdfcpu reuses the numbers of deleted objects with the wrong generation. An empty list of them makes it take new
	// numbers. The list isn't written.
	if head := f.Table[0]; head != nil {
		none := int64(0)
		head.Offset = &none
	}
	// It refuses to add to a PDF 2.0 file with an annotation that lacks an appearance, whoever made it. Nothing in an
	// addition states the version.
	if f.PDF20() {
		older := model.V17
		f.HeaderVersion, f.RootVersion = &older, nil
	}
	if len(f.ID) == 2 {
		// The second half names this version of the file.
		f.ID = types.Array{f.ID[0], newFileID()}
	}
	return nil
}

var (
	objectStart = regexp.MustCompile(`^\d+\s+\d+\s+obj\b`)
	reference   = regexp.MustCompile(`^\d+\s+\d+\s+R\b`)
)

func isXRefStream(at []byte) bool {
	dict, _, ok := bytes.Cut(at, []byte("stream"))
	return ok && objectStart.Match(dict) && bytes.Contains(dict, []byte("/XRef"))
}

// The password also allows every change.
func Encrypt(ctx context.Context, data []byte, password string) ([]byte, error) {
	return alone(ctx, func(ctx context.Context) ([]byte, error) {
		conf, err := configuration(model.ENCRYPT, password)
		if err != nil {
			return nil, err
		}
		conf.EncryptUsingAES, conf.EncryptKeyLength = true, 256
		conf.Permissions = model.PermissionsAll
		parsed, err := parse(ctx, bytes.NewReader(data), conf)
		if err != nil {
			return nil, err
		}
		if parsed.PDF20() {
			older := model.V17
			parsed.HeaderVersion, parsed.RootVersion = &older, nil
		}
		var b bytes.Buffer
		if err := api.WriteContext(ctx, parsed, &b); err != nil {
			return nil, err
		}
		return b.Bytes(), nil
	})
}
