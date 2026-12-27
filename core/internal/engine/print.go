package engine

import (
	"context"
	"errors"
	"io"
	"slices"

	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/responses"
	"github.com/klippa-app/go-pdfium/structs"
)

// The places of a sheet, in columns and rows on paper that may have to be turned.
var sheetGrids = map[int]struct {
	cols, rows int
	turned     bool
}{2: {2, 1, true}, 4: {2, 2, false}, 6: {3, 2, true}, 9: {3, 3, false}, 16: {4, 4, false}}

type printer interface {
	print(src *Source, sheet Sheet, w io.Writer, stop func() bool) error
}

func (p *pool) Print(ctx context.Context, src *Source, sheet Sheet, w io.Writer) error {
	if err := sheet.check(); err != nil {
		return err
	}
	return p.build(ctx, src, w, func(d document, out io.Writer, stop func() bool) error {
		printing, ok := d.(printer)
		if !ok {
			return errors.ErrUnsupported
		}
		return printing.print(src, sheet, out, stop)
	})
}

func (s Sheet) check() error {
	_, several := sheetGrids[s.PerSheet]
	switch {
	case len(s.Pages) == 0:
		return newError(CodeDamaged, "no page to print")
	case len(s.Pages) > maxPages:
		return newError(CodeTooMany, "%d pages to print, the limit is %d", len(s.Pages), maxPages)
	case s.PerSheet > 1 && !several:
		return newError(CodeDamaged, "%d pages don't go on one sheet", s.PerSheet)
	case s.PerSheet > 1 && s.Paper != [2]float64{} && !(usable(float32(s.Paper[0])) && usable(float32(s.Paper[1]))):
		return newError(CodeDamaged, "paper of %g by %g points", s.Paper[0], s.Paper[1])
	}
	return nil
}

// The documents are its own, as in assemble: flattening and scaling change their pages for good.
func (i *pdfiumInstance) print(src *Source, sheet Sheet, w io.Writer, stop func() bool) error {
	opened, err := i.open(src)
	if err != nil {
		return err
	}
	from := opened.(*pdfiumDoc)
	defer from.close()
	order, err := from.prepare(sheet, stop)
	if err != nil {
		return err
	}
	pages, err := i.newDocument()
	if err != nil {
		return err
	}
	defer i.closeDocument(pages)
	_, err = i.in.FPDF_ImportPagesByIndex(&requests.FPDF_ImportPagesByIndex{Source: from.ref, Destination: pages, PageIndices: order})
	if err != nil {
		return i.check(err)
	}
	if grid, several := sheetGrids[sheet.PerSheet]; several {
		width, height := sheet.Paper[0], sheet.Paper[1]
		if width == 0 {
			size, err := i.in.FPDF_GetPageSizeByIndexF(&requests.FPDF_GetPageSizeByIndexF{Document: pages, Index: 0})
			if err != nil {
				return i.check(err)
			}
			width, height = float64(size.Size.Width), float64(size.Size.Height)
		}
		if grid.turned {
			width, height = height, width
		}
		sheets, err := i.in.FPDF_ImportNPagesToOne(&requests.FPDF_ImportNPagesToOne{
			Source: pages, OutputWidth: float32(width), OutputHeight: float32(height),
			NumPagesOnXAxis: grid.cols, NumPagesOnYAxis: grid.rows,
		})
		if err != nil {
			return i.check(err)
		}
		defer i.closeDocument(sheets.Document)
		pages = sheets.Document
	}
	_, err = i.in.FPDF_SaveWithVersion(&requests.FPDF_SaveWithVersion{
		Document: pages, Flags: requests.SaveFlagRemoveSecurity, FileVersion: oldestWritten, FileWriter: w,
	})
	return i.check(err)
}

func (i *pdfiumInstance) newDocument() (references.FPDF_DOCUMENT, error) {
	made, err := i.in.FPDF_CreateNewDocument(&requests.FPDF_CreateNewDocument{})
	if err != nil {
		return "", i.check(err)
	}
	return made.Document, nil
}

func (i *pdfiumInstance) closeDocument(ref references.FPDF_DOCUMENT) {
	_, err := i.in.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: ref})
	i.closed(err)
}

// prepare flattens and scales every page that is printed, once, and gives the indexes to print. An empty place
// becomes a blank page at the end. A sheet's places are filled row by row by PDFium, so for another layout the
// pages of each sheet are put in that order.
func (d *pdfiumDoc) prepare(sheet Sheet, stop func() bool) ([]int, error) {
	count, err := d.in.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: d.ref})
	if err != nil {
		return nil, d.check(err)
	}
	total := count.PageCount
	var printed []int
	seen := map[int]bool{}
	for _, index := range sheet.Pages {
		if index < -1 || index >= total {
			return nil, newError(CodeDamaged, "page %d is missing", index+1)
		}
		if index >= 0 && !seen[index] {
			seen[index] = true
			printed = append(printed, index)
		}
	}
	if err := d.omit(sheet.Omit, printed, stop); err != nil {
		return nil, err
	}
	if err := d.flattenAll(printed, stop); err != nil {
		return nil, err
	}
	if sheet.Scale > 0 && sheet.Scale != 1 {
		if err := d.scaleAll(printed, float32(sheet.Scale), stop); err != nil {
			return nil, err
		}
	}
	order := slices.Clone(sheet.Pages)
	if grid, several := sheetGrids[sheet.PerSheet]; several {
		order = inPlaces(order, grid.cols, grid.rows, sheet.Layout)
	}
	if !slices.Contains(order, -1) {
		return order, nil
	}
	// With one page per sheet the blank one is a sheet of its own, so it gets a page's size.
	size, err := d.in.FPDF_GetPageSizeByIndexF(&requests.FPDF_GetPageSizeByIndexF{Document: d.ref, Index: total - 1})
	if err != nil {
		return nil, d.check(err)
	}
	blank := requests.FPDFPage_New{Document: d.ref, PageIndex: total, Width: float64(size.Size.Width), Height: float64(size.Size.Height)}
	if _, err := d.in.FPDFPage_New(&blank); err != nil {
		return nil, d.check(err)
	}
	for at, index := range order {
		if index < 0 {
			order[at] = total
		}
	}
	return order, nil
}

func inPlaces(pages []int, cols, rows int, layout string) []int {
	switch layout {
	case "lrbt", "rltb", "rlbt", "tblr", "tbrl", "btlr", "btrl":
	default:
		return pages
	}
	var order []int
	for start := 0; start < len(pages); start += cols * rows {
		places := slices.Repeat([]int{-1}, cols*rows)
		used := 0
		for n, page := range pages[start:min(start+cols*rows, len(pages))] {
			col, row := n%cols, n/cols
			if layout[0] == 't' || layout[0] == 'b' {
				col, row = n/rows, n%rows
			}
			if layout[0] == 'r' || layout[2] == 'r' {
				col = cols - 1 - col
			}
			if layout[0] == 'b' || layout[2] == 'b' {
				row = rows - 1 - row
			}
			places[row*cols+col] = page
			used = max(used, row*cols+col+1)
		}
		if start+cols*rows >= len(pages) {
			places = places[:used] // nothing comes after it
		}
		order = append(order, places...)
	}
	return order
}

// onPage loads a page for fn alone, since a flattened or scaled page has to be loaded again.
func (d *pdfiumDoc) onPage(index int, stop func() bool, fn func(page requests.Page) error) error {
	if stop() {
		return errTimeout
	}
	opened, err := d.in.FPDF_LoadPage(&requests.FPDF_LoadPage{Document: d.ref, Index: index})
	if err != nil {
		return d.check(err)
	}
	err = fn(requests.Page{ByReference: &opened.Page})
	_, closeErr := d.in.FPDF_ClosePage(&requests.FPDF_ClosePage{Page: opened.Page})
	d.closed(closeErr)
	return err
}

// omit marks annotations as hidden, so that flattening leaves them out.
func (d *pdfiumDoc) omit(annots map[int][]int, pages []int, stop func() bool) error {
	for _, index := range pages {
		if len(annots[index]) == 0 {
			continue
		}
		if err := d.onPage(index, stop, func(page requests.Page) error {
			w := &worn{page: page, hide: annots[index]}
			err := d.hide(w)
			for _, hidden := range w.hidden {
				_, closeErr := d.in.FPDFPage_CloseAnnot(&requests.FPDFPage_CloseAnnot{Annotation: hidden.ref})
				d.closed(closeErr)
			}
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// flattenAll makes what is printed of the pages' annotations and fields part of the pages.
func (d *pdfiumDoc) flattenAll(pages []int, stop func() bool) error {
	for _, index := range pages {
		if err := d.onPage(index, stop, func(page requests.Page) error { return d.flattenLoaded(page, stop) }); err != nil {
			return err
		}
	}
	return nil
}

// Pages can share their content, and scaling one then scales the others with it. A page whose first object has moved
// since before anything was scaled is left as it is.
func (d *pdfiumDoc) scaleAll(pages []int, by float32, stop func() bool) error {
	before := make([]structs.FPDF_FS_RECTF, len(pages))
	for i, index := range pages {
		if err := d.onPage(index, stop, func(page requests.Page) (err error) {
			before[i], err = d.firstBounds(page)
			return err
		}); err != nil {
			return err
		}
	}
	for i, index := range pages {
		if err := d.onPage(index, stop, func(page requests.Page) error {
			now, err := d.firstBounds(page)
			if err != nil || now != before[i] {
				return err
			}
			return d.scale(page, by)
		}); err != nil {
			return err
		}
	}
	return nil
}

// firstBounds is where the first object of a page lies, all zeros on an empty page.
func (d *pdfiumDoc) firstBounds(page requests.Page) (structs.FPDF_FS_RECTF, error) {
	var none structs.FPDF_FS_RECTF
	count, err := d.in.FPDFPage_CountObjects(&requests.FPDFPage_CountObjects{Page: page})
	if err != nil || count.Count == 0 {
		return none, d.check(err)
	}
	object, err := d.in.FPDFPage_GetObject(&requests.FPDFPage_GetObject{Page: page, Index: 0})
	if err != nil {
		return none, d.check(err)
	}
	bounds, err := d.in.FPDFPageObj_GetBounds(&requests.FPDFPageObj_GetBounds{PageObject: object.PageObject})
	if err != nil {
		return none, d.check(err)
	}
	return structs.FPDF_FS_RECTF{Left: bounds.Left, Bottom: bounds.Bottom, Right: bounds.Right, Top: bounds.Top}, nil
}

func (d *pdfiumDoc) flattenLoaded(page requests.Page, stop func() bool) error {
	count, err := d.in.FPDFPage_GetAnnotCount(&requests.FPDFPage_GetAnnotCount{Page: page})
	if err != nil {
		return d.check(err)
	}
	if count.Count == 0 {
		return nil
	}
	// PDFium makes missing looks, of highlights and of form fields, only when it draws the page.
	if err := d.prime(page, stop); err != nil {
		return err
	}
	flattened, err := d.in.FPDFPage_Flatten(&requests.FPDFPage_Flatten{Page: page, Usage: requests.FPDFPage_FlattenUsagePrint})
	if err != nil {
		return d.check(err)
	}
	if flattened.Result == responses.FPDFPage_FlattenResultFail {
		return newError(CodeDamaged, "PDFium can't flatten a page")
	}
	// What is left isn't printed, but a printer might draw it anyway.
	left, err := d.in.FPDFPage_GetAnnotCount(&requests.FPDFPage_GetAnnotCount{Page: page})
	if err != nil {
		return d.check(err)
	}
	for at := left.Count - 1; at >= 0; at-- {
		if _, err := d.in.FPDFPage_RemoveAnnot(&requests.FPDFPage_RemoveAnnot{Page: page, Index: at}); err != nil {
			return d.check(err)
		}
	}
	return nil
}

// The clip keeps what lies outside of a shrunk page from showing.
func (d *pdfiumDoc) scale(page requests.Page, by float32) error {
	bounds, err := d.in.FPDF_GetPageBoundingBox(&requests.FPDF_GetPageBoundingBox{Page: page})
	if err != nil {
		return d.check(err)
	}
	r := bounds.Rect
	e, f := (r.Left+r.Right)/2*(1-by), (r.Bottom+r.Top)/2*(1-by)
	clip := structs.FPDF_FS_RECTF{
		Left: max(r.Left, r.Left*by+e), Right: min(r.Right, r.Right*by+e),
		Bottom: max(r.Bottom, r.Bottom*by+f), Top: min(r.Top, r.Top*by+f),
	}
	_, err = d.in.FPDFPage_TransFormWithClip(&requests.FPDFPage_TransFormWithClip{
		Page: page, Matrix: &structs.FPDF_FS_MATRIX{A: by, D: by, E: e, F: f}, ClipRect: &clip,
	})
	return d.check(err)
}
