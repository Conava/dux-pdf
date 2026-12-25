package engine

import (
	"bytes"
	"context"
	"errors"
	"hash/maphash"
	"io"
	"os"
	"slices"

	"github.com/duxlabs-dev/dux-go/atomicfile"
	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
)

// A file is raised to this version, since highlights need transparency.
const oldestWritten = 17

type assembler interface {
	assemble(plan Assembly, w io.Writer) error
}

func (p *pool) Assemble(ctx context.Context, plan Assembly, w io.Writer) error {
	if err := p.takeSlot(ctx, Background); err != nil {
		return err
	}
	worker, err := p.worker(plan.Base)
	if err != nil {
		p.freeSlot(Background)
		return err
	}
	// Its memory has held a whole file and never shrinks, so the worker isn't kept.
	worker.renders = maxRenders
	built := make(chan []byte, 1)
	err = p.run(worker, plan.Base, Background, func(d Doc) error {
		g, ok := d.(guarded)
		if !ok {
			return errors.ErrUnsupported
		}
		data, err := ask(g, assembleLimit, func(d document) ([]byte, error) {
			builder, ok := d.(assembler)
			if !ok {
				return nil, errors.ErrUnsupported
			}
			var out bytes.Buffer
			err := builder.assemble(plan, &out)
			return out.Bytes(), err
		})
		if err != nil {
			return err
		}
		built <- data
		return nil
	})
	if err != nil {
		return err
	}
	_, err = w.Write(<-built)
	return err
}

// The documents are opened for it alone. In those that pages are drawn from, PDFium leaves appearances it made up for
// annotations without one, and they would end up in the file.
func (i *pdfiumInstance) assemble(plan Assembly, w io.Writer) error {
	opened := map[*Source]*pdfiumDoc{}
	defer func() {
		for _, d := range opened {
			d.close()
		}
	}()
	open := func(src *Source) (*pdfiumDoc, error) {
		if d := opened[src]; d != nil {
			return d, nil
		}
		d, err := i.open(src)
		if err != nil {
			return nil, err
		}
		opened[src] = d.(*pdfiumDoc)
		return opened[src], nil
	}
	base, err := open(plan.Base)
	if err != nil {
		return err
	}
	order, err := base.collect(plan, open)
	if err != nil {
		return err
	}
	if !slices.IsSorted(order) {
		if _, err := i.in.FPDF_MovePages(&requests.FPDF_MovePages{Document: base.ref, PageIndices: order}); err != nil {
			return i.check(err)
		}
	}
	for at, page := range plan.Pages {
		if page.Rotation%4 != 0 {
			if err := base.turn(at, page.Rotation); err != nil {
				return err
			}
		}
	}
	flags := requests.SaveFlagNoIncremental
	if plan.RemoveSecurity {
		flags = requests.SaveFlagRemoveSecurity
	}
	_, err = i.in.FPDF_SaveWithVersion(&requests.FPDF_SaveWithVersion{
		Document: base.ref, Flags: flags, FileVersion: oldestWritten, FileWriter: w,
	})
	return i.check(err)
}

func (d *pdfiumDoc) collect(plan Assembly, open func(*Source) (*pdfiumDoc, error)) ([]int, error) {
	count, err := d.in.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: d.ref})
	if err != nil {
		return nil, d.check(err)
	}
	total := count.PageCount
	order := make([]int, len(plan.Pages))
	kept := make([]bool, total)
	foreign := map[*Source][]int{}
	var sources []*Source
	for at, page := range plan.Pages {
		switch {
		case page.Source != plan.Base:
			if foreign[page.Source] == nil {
				sources = append(sources, page.Source)
			}
			foreign[page.Source] = append(foreign[page.Source], at)
		case page.Index < 0 || page.Index >= total || kept[page.Index]:
			return nil, newError(CodeDamaged, "page %d is missing or used twice", page.Index+1)
		default:
			kept[page.Index] = true
			order[at] = page.Index
		}
	}
	next := total
	for _, src := range sources {
		from, err := open(src)
		if err != nil {
			return nil, err
		}
		indexes := make([]int, len(foreign[src]))
		for i, at := range foreign[src] {
			indexes[i] = plan.Pages[at].Index
			order[at] = next
			next++
		}
		if err := d.importPages(from.ref, indexes, next-len(indexes)); err != nil {
			return nil, err
		}
	}
	// From the end, so the pages still to delete keep their index.
	for index := total - 1; index >= 0; index-- {
		if kept[index] {
			continue
		}
		if _, err := d.in.FPDFPage_Delete(&requests.FPDFPage_Delete{Document: d.ref, PageIndex: index}); err != nil {
			return nil, d.check(err)
		}
	}
	deletedBefore := make([]int, next)
	deleted := 0
	for index := range next {
		deletedBefore[index] = deleted
		if index < total && !kept[index] {
			deleted++
		}
	}
	for at := range order {
		order[at] -= deletedBefore[order[at]]
	}
	return order, nil
}

func (d *pdfiumDoc) importPages(from references.FPDF_DOCUMENT, indexes []int, at int) error {
	_, err := d.in.FPDF_ImportPagesByIndex(&requests.FPDF_ImportPagesByIndex{
		Source: from, Destination: d.ref, PageIndices: indexes, Index: at,
	})
	return d.check(err)
}

func (d *pdfiumDoc) turn(index, turns int) error {
	page, err := d.page(index)
	if err != nil {
		return err
	}
	now, err := d.in.FPDFPage_GetRotation(&requests.FPDFPage_GetRotation{Page: page})
	if err != nil {
		return d.check(err)
	}
	_, err = d.in.FPDFPage_SetRotation(&requests.FPDFPage_SetRotation{
		Page: page, Rotate: enums.FPDF_PAGE_ROTATION(((int(now.PageRotation)+turns)%4 + 4) % 4),
	})
	return d.check(err)
}

func (s *Source) Reader() *io.SectionReader { return io.NewSectionReader(s.reader, 0, s.size) }

func (s *Source) Password() string { return s.password }

const MaxAnnots = maxAnnots

// stamp is empty for anything held in memory, which can't change.
type stamp struct {
	identity string
	size     int64
	ends     uint64 // hash of the first and last bytes
}

const (
	stampedBytes = 64 << 10
	unknown      = "unknown"
)

var stampSeed = maphash.MakeSeed()

func newStamp(reader io.ReaderAt) stamp {
	file, ok := reader.(*os.File)
	if !ok {
		return stamp{}
	}
	info, err := file.Stat()
	if err != nil {
		return stamp{identity: unknown}
	}
	size := info.Size()
	head, tail := make([]byte, min(stampedBytes, size)), make([]byte, min(stampedBytes, size))
	_, headErr := file.ReadAt(head, 0)
	_, tailErr := file.ReadAt(tail, size-int64(len(tail)))
	if headErr != nil || tailErr != nil {
		return stamp{identity: unknown}
	}
	return stamp{atomicfile.Identity(info), size, maphash.Bytes(stampSeed, append(head, tail...))}
}

// A large source is read from disk, where another program may have written into it. A new date alone is no change: a
// PDF saved by another program has a different size or end.
func (s *Source) Intact() bool {
	now := newStamp(s.reader)
	return now.identity != unknown && (now.identity == s.stamp.identity || now.size == s.stamp.size && now.ends == s.stamp.ends)
}

func (s *Source) ReadsFrom(info os.FileInfo) bool {
	file, ok := s.reader.(*os.File)
	if !ok {
		return false
	}
	own, err := file.Stat()
	return err != nil || os.SameFile(own, info)
}
