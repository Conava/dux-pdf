package engine

import (
	"cmp"
	"slices"

	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
)

// PDFium leaves widgets, which show the fields of a form, out of a page's picture. While a page is drawn they are
// therefore called stamps, which it draws with the look the file gives them.

// A field listed further down a page than this stays out of the picture.
const maxWidgetEntries = 20_000

// widgets are the places of the page's widgets in its list of annotations. They are looked up once, since that takes
// every annotation of the page.
func (d *pdfiumDoc) widgets(index int, page requests.Page, stop func() bool) ([]int, error) {
	if found, ok := d.fields[index]; ok {
		return found, nil
	}
	count, err := d.in.FPDFPage_GetAnnotCount(&requests.FPDFPage_GetAnnotCount{Page: page})
	if err != nil {
		return nil, d.check(err)
	}
	var found []int
	bare := false
	for i := range min(count.Count, maxWidgetEntries) {
		opened, err := d.in.FPDFPage_GetAnnot(&requests.FPDFPage_GetAnnot{Page: page, Index: i})
		if err != nil {
			if trapped(err) {
				return nil, d.check(err)
			}
			continue // an entry that is no annotation
		}
		// Not FPDFAnnot_GetSubtype, which only knows the name that the file has, and not the text put back after drawing.
		subtype, err := d.in.FPDFAnnot_GetStringValue(&requests.FPDFAnnot_GetStringValue{Annotation: opened.Annotation, Key: "Subtype"})
		err = d.lenient(err)
		if err == nil && subtype != nil && subtype.Value == "Widget" {
			found = append(found, i)
			look, lookErr := d.in.FPDFAnnot_HasKey(&requests.FPDFAnnot_HasKey{Annotation: opened.Annotation, Key: "AP"})
			err = d.lenient(lookErr)
			bare = bare || lookErr == nil && !look.HasKey
		}
		_, _ = d.in.FPDFPage_CloseAnnot(&requests.FPDFPage_CloseAnnot{Annotation: opened.Annotation})
		if err != nil {
			return nil, err
		}
	}
	// PDFium makes a missing look, where the file asks for it, only for what is called a widget.
	if bare {
		if err := d.prime(page, stop); err != nil {
			return nil, err
		}
	}
	d.fields[index] = found
	return found, nil
}

// prime draws the page at one pixel.
func (d *pdfiumDoc) prime(page requests.Page, stop func() bool) error {
	bitmap, err := d.canvas(1, 1)
	if err != nil {
		return err
	}
	drawn, err := d.in.FPDF_RenderPageBitmap_Start(&requests.FPDF_RenderPageBitmap_Start{
		Bitmap: bitmap, Page: page, SizeX: 1, SizeY: 1,
		Flags: enums.FPDF_RENDER_FLAG_ANNOT, NeedToPauseNowCallback: stop,
	})
	if err != nil {
		return d.check(err)
	}
	if _, err := d.in.FPDF_RenderPage_Close(&requests.FPDF_RenderPage_Close{Page: page}); err != nil {
		return d.check(err)
	}
	if drawn.RenderStatus == enums.FPDF_RENDER_STATUS_TOBECONTINUED {
		return errTimeout
	}
	return nil
}

// dressWidgets leaves their flags, so what is hidden or only for print stays off the screen.
func (d *pdfiumDoc) dressWidgets(w *worn, places []int) error {
	for _, index := range places {
		opened, err := d.in.FPDFPage_GetAnnot(&requests.FPDFPage_GetAnnot{Page: w.page, Index: index})
		if err != nil {
			return d.check(err)
		}
		w.widgets = append(w.widgets, opened.Annotation)
		d.retyped = true
		if err := d.setSubtype(opened.Annotation, "Stamp"); err != nil {
			return d.check(err)
		}
	}
	return nil
}

func (d *pdfiumDoc) undressWidgets(w *worn) (failed error) {
	for _, annot := range w.widgets {
		if err := d.setSubtype(annot, "Widget"); err != nil {
			failed = err
		}
		_, _ = d.in.FPDFPage_CloseAnnot(&requests.FPDFPage_CloseAnnot{Annotation: annot})
	}
	return failed
}

func (d *pdfiumDoc) setSubtype(annot references.FPDF_ANNOTATION, subtype string) error {
	return d.setText(annot, "Subtype", subtype)
}

func (d *pdfiumDoc) setText(annot references.FPDF_ANNOTATION, key, value string) error {
	_, err := d.in.FPDFAnnot_SetStringValue(&requests.FPDFAnnot_SetStringValue{Annotation: annot, Key: key, Value: value})
	return err
}

type pressedButton struct {
	ref   references.FPDF_ANNOTATION
	state string
}

// press shows the buttons in other states than those of the file.
func (d *pdfiumDoc) press(w *worn) error {
	for _, button := range w.states {
		opened, err := d.in.FPDFPage_GetAnnot(&requests.FPDFPage_GetAnnot{Page: w.page, Index: button.Index})
		if err != nil {
			if trapped(err) {
				return d.check(err)
			}
			continue
		}
		state := ""
		before, err := d.in.FPDFAnnot_GetStringValue(&requests.FPDFAnnot_GetStringValue{Annotation: opened.Annotation, Key: "AS"})
		if err := d.lenient(err); err != nil {
			return err
		}
		if err == nil && before != nil {
			state = before.Value
		}
		w.pressed = append(w.pressed, pressedButton{opened.Annotation, state})
		if err := d.setText(opened.Annotation, "AS", cmp.Or(button.State, "Off")); err != nil {
			return d.check(err)
		}
	}
	return nil
}

// An empty state is for PDFium the same as none.
func (d *pdfiumDoc) release(w *worn) (failed error) {
	for _, button := range slices.Backward(w.pressed) {
		if err := d.setText(button.ref, "AS", button.state); err != nil {
			failed = err
		}
		_, _ = d.in.FPDFPage_CloseAnnot(&requests.FPDFPage_CloseAnnot{Annotation: button.ref})
	}
	return failed
}
