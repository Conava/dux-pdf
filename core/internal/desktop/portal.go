package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/Conava/dux-pdf/core/internal/appname"
)

const (
	portalName    = "org.freedesktop.portal.Desktop"
	portalPath    = "/org/freedesktop/portal/desktop"
	requestIface  = "org.freedesktop.portal.Request"
	portalTimeout = 30 * time.Second // for the portal to take the call, not for the user
)

// Only tests change them.
var (
	closeLimit     = time.Second
	requestPending = func() {} // the portal took the request and the user has not answered
)

var errNoPortal = &codedError{"NOPORTAL", "no file chooser portal is available"}

// portalConn is a connection of its own, so that closing it cleans up whatever happens. Requests on one connection
// come from the same caller, which some tokens of the portal belong to.
type portalConn struct {
	conn    *dbus.Conn
	signals chan *dbus.Signal
}

func dialPortal() (*portalConn, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errNoPortal, err)
	}
	p := &portalConn{conn: conn, signals: make(chan *dbus.Signal, 4)}
	conn.Signal(p.signals)
	return p, nil
}

func (p *portalConn) close() { p.conn.Close() }

func matchResponse(path dbus.ObjectPath) []dbus.MatchOption {
	return []dbus.MatchOption{dbus.WithMatchInterface(requestIface), dbus.WithMatchMember("Response"), dbus.WithMatchObjectPath(path)}
}

// request calls a portal method that answers with a Response signal, and waits for it. args come before the options.
func (p *portalConn) request(ctx context.Context, method string, options map[string]dbus.Variant, args ...any) (uint32, map[string]dbus.Variant, error) {
	token := appname.Name + rand.Text()
	options["handle_token"] = dbus.MakeVariant(token)
	// Subscribing to the predicted request path before the call closes the race with a fast answer.
	sender := strings.ReplaceAll(strings.TrimPrefix(p.conn.Names()[0], ":"), ".", "_")
	handle := dbus.ObjectPath(portalPath + "/request/" + sender + "/" + token)
	if err := p.conn.AddMatchSignal(matchResponse(handle)...); err != nil {
		return 0, nil, fmt.Errorf("portal: %w", err)
	}

	callCtx, cancel := context.WithTimeout(ctx, portalTimeout)
	defer cancel()
	var returned dbus.ObjectPath
	call := p.conn.Object(portalName, portalPath).CallWithContext(callCtx, method, 0, append(args, options)...)
	if err := call.Store(&returned); err != nil {
		if callCtx.Err() != nil {
			closeRequest(p.conn, handle)
		}
		return 0, nil, callFailure(ctx, err)
	}
	// Portals older than 0.9 choose the path themselves.
	if returned != handle {
		if err := p.conn.AddMatchSignal(matchResponse(returned)...); err != nil {
			return 0, nil, fmt.Errorf("portal: %w", err)
		}
		handle = returned
	}

	requestPending()
	for {
		select {
		case <-ctx.Done():
			closeRequest(p.conn, handle)
			return 0, nil, ctx.Err()
		case sig, ok := <-p.signals:
			if !ok {
				return 0, nil, fmt.Errorf("portal: %w", dbus.ErrClosed)
			}
			if sig.Path != handle || sig.Name != requestIface+".Response" || len(sig.Body) < 2 {
				continue
			}
			code, ok := sig.Body[0].(uint32)
			if !ok {
				code = 2
			}
			results, _ := sig.Body[1].(map[string]dbus.Variant)
			return code, results, nil
		}
	}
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
