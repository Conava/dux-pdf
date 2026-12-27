package appearance

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/structs"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/stretchr/testify/require"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

const pixelsPerPoint = 2

var viewer pdfium.Pdfium

func TestMain(m *testing.M) {
	pool, err := webassembly.Init(webassembly.Config{
		Context:  context.Background(),
		MaxTotal: 1,
		FSConfig: wazero.NewFSConfig(),
		RuntimeConfig: wazero.NewRuntimeConfig().
			WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling),
		Stdout: io.Discard,
		Stderr: io.Discard,
	})
	if err == nil {
		viewer, err = pool.GetInstance(time.Minute)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "start PDFium:", err)
		os.Exit(1)
	}
	code := m.Run()
	pool.Close()
	os.Exit(code)
}

type page struct {
	doc.Geometry
}

const bar = "0 g 250 -100 10 2000 re f 0 340 2000 10 re f\n"

func (p page) size() (w, h float64) {
	r := p.RectToPage(p.Crop)
	return r[2], r[3]
}

// file is a page with each form as the appearance of an annotation, put together from what a Form says it needs.
func (p page) file(forms ...Form) []byte {
	objects := []string{"<</Type/Catalog/Pages 2 0 R>>", "", ""}
	add := func(object string) int {
		objects = append(objects, object)
		return len(objects)
	}
	stream := func(entries string, data []byte) int {
		return add(fmt.Sprintf("<<%s/Length %d>>\nstream\n%s\nendstream", entries, len(data), data))
	}
	rect := func(r [4]float64) string { return fmt.Sprintf("[%f %f %f %f]", r[0], r[1], r[2], r[3]) }
	var annots strings.Builder
	for _, form := range forms {
		var resources strings.Builder
		if form.Blend != "" {
			fmt.Fprintf(&resources, "/ExtGState<</%s<</BM/%[1]s/ca %f>>>>", form.Blend, form.Opacity)
		}
		resources.WriteString("/XObject<<")
		for i, picture := range form.Pictures {
			image := fmt.Sprintf("/Type/XObject/Subtype/Image/Width %d/Height %d/BitsPerComponent 8", picture.Width, picture.Height)
			mask := stream(image+"/ColorSpace/DeviceGray", picture.Alpha)
			fmt.Fprintf(&resources, "/%s %d 0 R", PictureName(i), stream(fmt.Sprintf("%s/ColorSpace/DeviceRGB/SMask %d 0 R", image, mask), picture.RGB))
		}
		resources.WriteString(">>")
		appearance := stream(fmt.Sprintf("/Type/XObject/Subtype/Form/BBox%s/Resources<<%s>>", rect(form.BBox), resources.String()), form.Content)
		fmt.Fprintf(&annots, "%d 0 R ", add(fmt.Sprintf("<</Type/Annot/Subtype/Stamp/F 4/Rect%s/AP<</N %d 0 R>>>>", rect(form.BBox), appearance)))
	}
	objects[1] = "<</Type/Pages/Count 1/Kids[3 0 R]>>"
	objects[2] = fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 -100 700 900]/CropBox%s/Rotate %d/Resources<<>>/Contents %d 0 R/Annots[%s]>>",
		rect(p.Crop), p.Rotation*90, stream("", []byte(bar)), annots.String())

	var out, table bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	for i, object := range objects {
		fmt.Fprintf(&table, "%010d 00000 n \n", out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n%strailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, table.String(), len(objects)+1, start)
	return out.Bytes()
}

func openPDF(t testing.TB, data []byte) references.FPDF_DOCUMENT {
	t.Helper()
	opened, err := viewer.OpenDocument(&requests.OpenDocument{File: &data})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = viewer.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: opened.Document})
	})
	return opened.Document
}

func inPDFium(t testing.TB, p page, data, layer []byte) image.Image {
	t.Helper()
	document := openPDF(t, data)
	loaded, err := viewer.FPDF_LoadPage(&requests.FPDF_LoadPage{Document: document})
	require.NoError(t, err)
	// The viewer lives as long as the tests, so what stays open adds up until it has no memory left.
	defer func() { _, _ = viewer.FPDF_ClosePage(&requests.FPDF_ClosePage{Page: loaded.Page}) }()
	sheet := requests.Page{ByReference: &loaded.Page}
	if layer != nil {
		made, err := viewer.FPDF_NewXObjectFromPage(&requests.FPDF_NewXObjectFromPage{Destination: document, Source: openPDF(t, layer)})
		require.NoError(t, err)
		object, err := viewer.FPDF_NewFormObjectFromXObject(&requests.FPDF_NewFormObjectFromXObject{XObject: made.XObject})
		require.NoError(t, err)
		_, err = viewer.FPDFPageObj_Transform(&requests.FPDFPageObj_Transform{PageObject: object.PageObject, Transform: structs.FPDF_FS_MATRIX{
			A: 1, D: 1, E: float32(p.Crop[0]), F: float32(p.Crop[1]),
		}})
		require.NoError(t, err)
		_, err = viewer.FPDFPage_InsertObject(&requests.FPDFPage_InsertObject{Page: sheet, PageObject: object.PageObject})
		require.NoError(t, err)
	}
	width, height := p.size()
	w, h := int(width*pixelsPerPoint), int(height*pixelsPerPoint)
	bitmap, err := viewer.FPDFBitmap_Create(&requests.FPDFBitmap_Create{Width: w, Height: h})
	require.NoError(t, err)
	defer func() { _, _ = viewer.FPDFBitmap_Destroy(&requests.FPDFBitmap_Destroy{Bitmap: bitmap.Bitmap}) }()
	_, err = viewer.FPDFBitmap_FillRect(&requests.FPDFBitmap_FillRect{Bitmap: bitmap.Bitmap, Width: w, Height: h, Color: 0xffffffff})
	require.NoError(t, err)
	_, err = viewer.FPDF_RenderPageBitmap(&requests.FPDF_RenderPageBitmap{
		Bitmap: bitmap.Bitmap, Page: sheet, SizeX: w, SizeY: h, Flags: enums.FPDF_RENDER_FLAG_ANNOT,
	})
	require.NoError(t, err)
	pixels, err := viewer.FPDFBitmap_GetBuffer(&requests.FPDFBitmap_GetBuffer{Bitmap: bitmap.Bitmap})
	require.NoError(t, err)
	// PDFium out of memory reports no error and gives no bitmap.
	require.Len(t, pixels.Buffer, 4*w*h)
	picture := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(picture.Pix); i += 4 {
		picture.Pix[i], picture.Pix[i+1], picture.Pix[i+2], picture.Pix[i+3] = pixels.Buffer[i+2], pixels.Buffer[i+1], pixels.Buffer[i], 0xff
	}
	return picture
}

func inPoppler(t testing.TB, data []byte) image.Image {
	t.Helper()
	program := pdftest.Program(t, "pdftoppm")
	path := filepath.Join(t.TempDir(), "in.pdf")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	command := exec.CommandContext(t.Context(), program, "-cropbox", "-png", "-r", fmt.Sprint(72*pixelsPerPoint), path)
	var out, messages bytes.Buffer
	command.Stdout, command.Stderr = &out, &messages
	require.NoError(t, command.Run())
	require.Empty(t, messages.String())
	picture, err := png.Decode(&out)
	require.NoError(t, err)
	return picture
}

func at(picture image.Image, x, y float64) [3]int {
	c := color.NRGBAModel.Convert(picture.At(int(x*pixelsPerPoint), int(y*pixelsPerPoint))).(color.NRGBA)
	return [3]int{int(c.R), int(c.G), int(c.B)}
}

func inked(picture image.Image, x, y, w, h float64) int {
	count := 0
	for row := y; row < y+h; row += 1. / pixelsPerPoint {
		for column := x; column < x+w; column += 1. / pixelsPerPoint {
			if c := at(picture, column, row); c[0]+c[1]+c[2] < 3*200 {
				count++
			}
		}
	}
	return count
}
