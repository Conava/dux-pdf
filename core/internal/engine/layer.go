package engine

import (
	"slices"

	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/structs"
)

const (
	maxLayers = 8
	// PDFium keeps a copy of every layer until the document is closed, so a worker that took this much is replaced.
	maxLayerBytes = 64 << 20
)

type layers struct {
	ready []layer // most recently used last
	taken int
}

type layer struct {
	data   *byte // a layer is recognized by its first byte's address, since its bytes never change
	object references.FPDF_XOBJECT
}

// The layer goes in as the last annotation, because PDFium draws annotations over whatever is added to the page itself.
func (l *layers) put(d *pdfiumDoc, page requests.Page, data []byte) (remove func(), err error) {
	if len(data) == 0 {
		return func() {}, nil
	}
	object, err := l.object(d, data)
	if err != nil {
		return nil, err
	}
	made, err := d.in.FPDFPage_CreateAnnot(&requests.FPDFPage_CreateAnnot{Page: page, Subtype: enums.FPDF_ANNOT_SUBTYPE_STAMP})
	if err != nil {
		return nil, d.check(err)
	}
	remove = func() {
		if err := d.removeLast(page, made.Annotation); err != nil {
			d.failed = true
		}
	}
	if err := d.fill(page, made.Annotation, object); err != nil {
		remove()
		return nil, d.check(err)
	}
	return remove, nil
}

func (d *pdfiumDoc) removeLast(page requests.Page, annot references.FPDF_ANNOTATION) error {
	if _, err := d.in.FPDFPage_CloseAnnot(&requests.FPDFPage_CloseAnnot{Annotation: annot}); err != nil {
		return err
	}
	count, err := d.in.FPDFPage_GetAnnotCount(&requests.FPDFPage_GetAnnotCount{Page: page})
	if err != nil {
		return err
	}
	_, err = d.in.FPDFPage_RemoveAnnot(&requests.FPDFPage_RemoveAnnot{Page: page, Index: count.Count - 1})
	return err
}

func (d *pdfiumDoc) fill(page requests.Page, annot references.FPDF_ANNOTATION, object references.FPDF_XOBJECT) error {
	bounds, err := d.in.FPDF_GetPageBoundingBox(&requests.FPDF_GetPageBoundingBox{Page: page})
	if err != nil {
		return err
	}
	// PDFium takes the picture's box from the annotation when the first object comes in.
	if _, err := d.in.FPDFAnnot_SetRect(&requests.FPDFAnnot_SetRect{Annotation: annot, Rect: bounds.Rect}); err != nil {
		return err
	}
	form, err := d.in.FPDF_NewFormObjectFromXObject(&requests.FPDF_NewFormObjectFromXObject{XObject: object})
	if err != nil {
		return err
	}
	// The object starts at 0, 0 instead of the corner of the crop box.
	_, err = d.in.FPDFPageObj_Transform(&requests.FPDFPageObj_Transform{
		PageObject: form.PageObject,
		Transform:  structs.FPDF_FS_MATRIX{A: 1, D: 1, E: bounds.Rect.Left, F: bounds.Rect.Bottom},
	})
	if err == nil {
		// The annotation owns the object from here on.
		_, err = d.in.FPDFAnnot_AppendObject(&requests.FPDFAnnot_AppendObject{Annotation: annot, PageObject: form.PageObject})
	}
	if err != nil {
		_, _ = d.in.FPDFPageObj_Destroy(&requests.FPDFPageObj_Destroy{PageObject: form.PageObject})
	}
	return err
}

func (l *layers) object(d *pdfiumDoc, data []byte) (references.FPDF_XOBJECT, error) {
	if i := slices.IndexFunc(l.ready, func(known layer) bool { return known.data == &data[0] }); i >= 0 {
		found := l.ready[i]
		l.ready = append(slices.Delete(l.ready, i, i+1), found)
		return found.object, nil
	}
	if len(l.ready) >= maxLayers {
		d.closeXObject(l.ready[0].object)
		l.ready = slices.Delete(l.ready, 0, 1)
	}
	l.taken += len(data)
	if l.taken > maxLayerBytes {
		d.failed = true
	}
	object, err := d.importLayer(data)
	if err != nil {
		return "", d.check(err)
	}
	l.ready = append(l.ready, layer{&data[0], object})
	return object, nil
}

// It has to run before the document is closed, because the objects refer to it.
func (l *layers) close(d *pdfiumDoc) {
	for _, known := range l.ready {
		d.closeXObject(known.object)
	}
	*l = layers{}
}

func (d *pdfiumDoc) importLayer(data []byte) (references.FPDF_XOBJECT, error) {
	opened, err := d.in.OpenDocument(&requests.OpenDocument{File: &data})
	if err != nil {
		return "", err
	}
	defer func() { _, _ = d.in.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: opened.Document}) }()
	made, err := d.in.FPDF_NewXObjectFromPage(&requests.FPDF_NewXObjectFromPage{Destination: d.ref, Source: opened.Document})
	if err != nil {
		return "", err
	}
	return made.XObject, nil
}

func (d *pdfiumDoc) closeXObject(object references.FPDF_XOBJECT) {
	_, _ = d.in.FPDF_CloseXObject(&requests.FPDF_CloseXObject{XObject: object})
}
