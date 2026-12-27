package engine

import (
	"crypto/sha256"
	"fmt"
	"io"
	"slices"

	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
)

// worn is what a page has on while it is drawn. It stays on for the next tile.
type worn struct {
	index   int
	page    requests.Page
	hide    []int
	states  []ButtonState
	layer   *byte // as in layers
	hidden  []hiddenAnnot
	widgets []references.FPDF_ANNOTATION
	pressed []pressedButton
	stamp   references.FPDF_ANNOTATION // holds the layer
}

type hiddenAnnot struct {
	ref   references.FPDF_ANNOTATION
	flags enums.FPDF_ANNOT_FLAG
}

// dressed is the page as r wants it drawn. Only one page of a document is dressed at a time, because pages can share
// their annotations.
func (d *pdfiumDoc) dressed(r RenderRequest, stop func() bool) (requests.Page, error) {
	var layer *byte
	if len(r.Layer) > 0 {
		layer = &r.Layer[0]
	}
	if d.worn != nil && d.worn.index == r.Page && d.worn.layer == layer && slices.Equal(d.worn.hide, r.Hide) &&
		slices.Equal(d.worn.states, r.States) {
		return d.worn.page, nil
	}
	page, err := d.page(r.Page)
	if err != nil {
		return page, err
	}
	widgets, err := d.widgets(r.Page, page, stop)
	if err != nil || layer == nil && len(r.Hide) == 0 && len(widgets) == 0 {
		return page, err
	}
	d.worn = &worn{index: r.Page, page: page, hide: slices.Clone(r.Hide), states: slices.Clone(r.States), layer: layer}
	err = d.dressWidgets(d.worn, widgets)
	if err == nil {
		err = d.press(d.worn)
	}
	if err == nil {
		err = d.hide(d.worn)
	}
	if err == nil && layer != nil {
		err = d.layers.put(d, d.worn, r.Layer)
	}
	if err != nil {
		d.undress()
	}
	return page, err
}

// undress has to run before the page is used for anything else, and before it is closed.
func (d *pdfiumDoc) undress() {
	w := d.worn
	if w == nil {
		return
	}
	d.worn = nil
	var failed error
	if w.stamp != "" {
		failed = d.removeLast(w.page, w.stamp)
	}
	if err := d.release(w); err != nil {
		failed = err
	}
	if err := d.undressWidgets(w); err != nil {
		failed = err
	}
	// Backwards, because a page can list an annotation twice, and only the first time its flags were its own.
	for _, annot := range slices.Backward(w.hidden) {
		if _, err := d.in.FPDFAnnot_SetFlags(&requests.FPDFAnnot_SetFlags{Annotation: annot.ref, Flags: annot.flags}); err != nil {
			failed = err
		}
		_, _ = d.in.FPDFPage_CloseAnnot(&requests.FPDFPage_CloseAnnot{Annotation: annot.ref})
	}
	if failed != nil {
		d.failed, d.crashed = true, true
	}
}

func (d *pdfiumDoc) hide(w *worn) error {
	for _, index := range w.hide {
		opened, err := d.in.FPDFPage_GetAnnot(&requests.FPDFPage_GetAnnot{Page: w.page, Index: index})
		if err != nil {
			if trapped(err) {
				return d.check(err)
			}
			// PDFium doesn't draw what it can't open.
			continue
		}
		flags, err := d.in.FPDFAnnot_GetFlags(&requests.FPDFAnnot_GetFlags{Annotation: opened.Annotation})
		if err == nil {
			_, err = d.in.FPDFAnnot_SetFlags(&requests.FPDFAnnot_SetFlags{
				Annotation: opened.Annotation, Flags: flags.Flags | enums.FPDF_ANNOT_FLAG_HIDDEN,
			})
		}
		if err != nil {
			_, _ = d.in.FPDFPage_CloseAnnot(&requests.FPDFPage_CloseAnnot{Annotation: opened.Annotation})
			return d.check(err)
		}
		w.hidden = append(w.hidden, hiddenAnnot{opened.Annotation, flags.Flags})
	}
	return nil
}

func (s *Source) SHA256() (string, error) {
	hash := sha256.New()
	if _, err := io.Copy(hash, io.NewSectionReader(s.reader, 0, s.size)); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}
