package desktop

import (
	"context"
	"errors"
	"fmt"

	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/godbus/dbus/v5"
)

// dux-go's portal package has no way to pass file filters.

const chooserIface = "org.freedesktop.portal.FileChooser"

const (
	KindPDF        = "pdf"
	KindPDFOrImage = "pdfOrImage"
	KindImage      = "image"
)

type codedError struct{ code, message string }

func (e *codedError) Error() string { return e.message }
func (e *codedError) Code() string  { return e.code }

var errCanceled = &codedError{"CANCELED", "the dialog was canceled"}

// The portal's filter types are a(sa(us)); 1 in a rule means a MIME type.
type filterRule struct {
	Type    uint32
	Pattern string
}

type fileFilter struct {
	Name  string
	Rules []filterRule
}

func mimeFilter(name string, types ...string) fileFilter {
	rules := make([]filterRule, len(types))
	for i, t := range types {
		rules[i] = filterRule{1, t}
	}
	return fileFilter{name, rules}
}

func filtersFor(kind string) ([]fileFilter, error) {
	images := []string{"image/png", "image/jpeg", "image/webp", "image/tiff"}
	pdf, image := mimeFilter("PDF documents", pdfMime), mimeFilter("Images", images...)
	switch kind {
	case KindPDF:
		return []fileFilter{pdf}, nil
	case KindImage:
		return []fileFilter{image}, nil
	case KindPDFOrImage:
		return []fileFilter{mimeFilter("PDF documents and images", append([]string{pdfMime}, images...)...), pdf, image}, nil
	}
	return nil, &codedError{"INVALID", fmt.Sprintf("unknown dialog kind %q", kind)}
}

func filterOptions(filters []fileFilter) map[string]dbus.Variant {
	return map[string]dbus.Variant{
		"filters":        dbus.MakeVariant(filters),
		"current_filter": dbus.MakeVariant(filters[0]),
	}
}

func (m *Module) OpenDialog(ctx context.Context, title, kind string, multiple bool) ([]string, error) {
	filters, err := filtersFor(kind)
	if err != nil {
		return nil, err
	}
	options := filterOptions(filters)
	options["multiple"] = dbus.MakeVariant(multiple)
	return chooseFiles(ctx, "OpenFile", title, options)
}

func (m *Module) SaveDialog(ctx context.Context, title, name, folder string) (string, error) {
	filters, err := filtersFor(KindPDF)
	if err != nil {
		return "", err
	}
	options := filterOptions(filters)
	if name != "" {
		options["current_name"] = dbus.MakeVariant(name)
	}
	if folder != "" {
		// A NUL-terminated byte string, not a D-Bus string.
		options["current_folder"] = dbus.MakeVariant(append([]byte(folder), 0))
	}
	chosen, err := chooseFiles(ctx, "SaveFile", title, options)
	if err != nil {
		return "", err
	}
	return chosen[0], nil
}

func chooseFiles(ctx context.Context, method, title string, options map[string]dbus.Variant) ([]string, error) {
	portal, err := dialPortal()
	if err != nil {
		return nil, err
	}
	defer portal.close()
	code, results, err := portal.request(ctx, chooserIface+"."+method, options, "", title)
	if err != nil {
		return nil, err
	}
	return chosenFiles(code, results)
}

func chosenFiles(code uint32, results map[string]dbus.Variant) ([]string, error) {
	switch code {
	case 0:
	case 1:
		return nil, errCanceled
	default:
		return nil, fmt.Errorf("portal: the file chooser failed (%v)", code)
	}
	uris, _ := results["uris"].Value().([]string)
	var chosen []string
	for _, uri := range uris {
		if path, err := pathname.FromAddress(uri); err == nil {
			chosen = append(chosen, path)
		}
	}
	if len(chosen) == 0 {
		return nil, errors.New("portal: the file chooser returned no local file")
	}
	return chosen, nil
}
