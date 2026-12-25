package engine

import (
	"crypto/sha256"
	"fmt"
	"io"

	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
)

// undress has to run before the page is used for anything else. ready belongs to the document.
func (d *pdfiumDoc) dress(ready *layers, page requests.Page, r RenderRequest) (undress func(), err error) {
	shown, err := d.hide(page, r.Hide)
	if err != nil {
		return nil, err
	}
	removeLayer, err := ready.put(d, page, r.Layer)
	if err != nil {
		shown()
		return nil, err
	}
	return func() {
		removeLayer()
		shown()
	}, nil
}

type hiddenAnnot struct {
	ref   references.FPDF_ANNOTATION
	flags enums.FPDF_ANNOT_FLAG
}

func (d *pdfiumDoc) hide(page requests.Page, indexes []int) (show func(), err error) {
	var hidden []hiddenAnnot
	show = func() {
		for _, annot := range hidden {
			if _, err := d.in.FPDFAnnot_SetFlags(&requests.FPDFAnnot_SetFlags{Annotation: annot.ref, Flags: annot.flags}); err != nil {
				d.failed = true
			}
			_, _ = d.in.FPDFPage_CloseAnnot(&requests.FPDFPage_CloseAnnot{Annotation: annot.ref})
		}
	}
	for _, index := range indexes {
		opened, err := d.in.FPDFPage_GetAnnot(&requests.FPDFPage_GetAnnot{Page: page, Index: index})
		if err != nil {
			if trapped(err) {
				show()
				return nil, d.check(err)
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
			show()
			return nil, d.check(err)
		}
		hidden = append(hidden, hiddenAnnot{opened.Annotation, flags.Flags})
	}
	return show, nil
}

func (s *Source) SHA256() (string, error) {
	hash := sha256.New()
	if _, err := io.Copy(hash, io.NewSectionReader(s.reader, 0, s.size)); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}
