package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Conava/dux-pdf/core/internal/appname"
	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/godbus/dbus/v5"
)

// dux-go's portal package has no way to pass file filters.

const (
	portalName    = "org.freedesktop.portal.Desktop"
	portalPath    = "/org/freedesktop/portal/desktop"
	chooserIface  = "org.freedesktop.portal.FileChooser"
	requestIface  = "org.freedesktop.portal.Request"
	portalTimeout = 30 * time.Second // for the portal to take the call, not for the user
)

// Only tests change them.
var (
	closeLimit     = time.Second
	requestPending = func() {} // the portal took the request and the user has not answered
)

const (
	KindPDF        = "pdf"
	KindPDFOrImage = "pdfOrImage"
	KindImage      = "image"
)

type codedError struct{ code, message string }

func (e *codedError) Error() string { return e.message }
func (e *codedError) Code() string  { return e.code }

var (
	errCanceled = &codedError{"CANCELED", "the dialog was canceled"}
	errNoPortal = &codedError{"NOPORTAL", "no file chooser portal is available"}
)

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

func matchResponse(path dbus.ObjectPath) []dbus.MatchOption {
	return []dbus.MatchOption{dbus.WithMatchInterface(requestIface), dbus.WithMatchMember("Response"), dbus.WithMatchObjectPath(path)}
}

// A connection of its own, so that closing it cleans up whatever happens.
func chooseFiles(ctx context.Context, method, title string, options map[string]dbus.Variant) ([]string, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errNoPortal, err)
	}
	defer conn.Close()

	token := appname.Name + rand.Text()
	options["handle_token"] = dbus.MakeVariant(token)
	// Subscribing to the predicted request path before the call closes the race with a fast answer.
	sender := strings.ReplaceAll(strings.TrimPrefix(conn.Names()[0], ":"), ".", "_")
	handle := dbus.ObjectPath(portalPath + "/request/" + sender + "/" + token)
	signals := make(chan *dbus.Signal, 4)
	conn.Signal(signals)
	if err := conn.AddMatchSignal(matchResponse(handle)...); err != nil {
		return nil, fmt.Errorf("portal: %w", err)
	}

	callCtx, cancel := context.WithTimeout(ctx, portalTimeout)
	defer cancel()
	var returned dbus.ObjectPath
	call := conn.Object(portalName, portalPath).CallWithContext(callCtx, chooserIface+"."+method, 0, "", title, options)
	if err := call.Store(&returned); err != nil {
		if callCtx.Err() != nil {
			closeRequest(conn, handle)
		}
		return nil, callFailure(ctx, err)
	}
	// Portals older than 0.9 choose the path themselves.
	if returned != handle {
		if err := conn.AddMatchSignal(matchResponse(returned)...); err != nil {
			return nil, fmt.Errorf("portal: %w", err)
		}
		handle = returned
	}

	requestPending()
	for {
		select {
		case <-ctx.Done():
			closeRequest(conn, handle)
			return nil, ctx.Err()
		case sig, ok := <-signals:
			if !ok {
				return nil, fmt.Errorf("portal: %w", dbus.ErrClosed)
			}
			if sig.Path != handle || sig.Name != requestIface+".Response" || len(sig.Body) < 2 {
				continue
			}
			return chosenFiles(sig.Body)
		}
	}
}

func chosenFiles(body []any) ([]string, error) {
	switch body[0] {
	case uint32(0):
	case uint32(1):
		return nil, errCanceled
	default:
		return nil, fmt.Errorf("portal: the file chooser failed (%v)", body[0])
	}
	results, _ := body[1].(map[string]dbus.Variant)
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

func closeRequest(conn *dbus.Conn, handle dbus.ObjectPath) {
	ctx, cancel := context.WithTimeout(context.Background(), closeLimit)
	defer cancel()
	_ = conn.Object(portalName, handle).CallWithContext(ctx, requestIface+".Close", 0).Err
}

func callFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var failure dbus.Error
	if errors.As(err, &failure) {
		switch failure.Name {
		case "org.freedesktop.DBus.Error.ServiceUnknown",
			"org.freedesktop.DBus.Error.NameHasNoOwner",
			"org.freedesktop.DBus.Error.UnknownMethod",
			"org.freedesktop.DBus.Error.UnknownInterface",
			"org.freedesktop.DBus.Error.UnknownObject":
			return errNoPortal
		}
	}
	return fmt.Errorf("portal: %w", err)
}
