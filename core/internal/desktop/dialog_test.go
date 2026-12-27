package desktop

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

// Without a service directory the bus cannot start a real portal on demand.
const busConfig = `<busconfig>
  <type>session</type>
  <listen>unix:dir=%s</listen>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>`

func privateBus(t *testing.T) string {
	t.Helper()
	daemon := pdftest.Program(t, "dbus-daemon")
	dir := pdftest.SocketDir(t)
	config := filepath.Join(dir, "bus.conf")
	require.NoError(t, os.WriteFile(config, fmt.Appendf(nil, busConfig, dir), 0o600))
	cmd := exec.Command(daemon, "--config-file="+config, "--nofork", "--print-address=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	var messages bytes.Buffer
	cmd.Stderr = &messages
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	stop := sync.OnceFunc(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	t.Cleanup(stop)
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		stop()
		t.Fatalf("the bus didn't start: %v\n%s", err, messages.String())
	}
	address = strings.TrimSpace(address)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)
	return address
}

type chooserCall struct {
	method, title string
	options       map[string]dbus.Variant
}

type fakePortal struct {
	conn   *dbus.Conn
	code   uint32
	uris   []string
	silent bool
	calls  chan chooserCall
	closed chan struct{}
	hold   chan struct{} // the answer to the call waits for it
}

func (p *fakePortal) OpenFile(sender dbus.Sender, parent, title string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	return p.answer("OpenFile", sender, title, options)
}

func (p *fakePortal) SaveFile(sender dbus.Sender, parent, title string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	return p.answer("SaveFile", sender, title, options)
}

func (p *fakePortal) Close() *dbus.Error {
	p.closed <- struct{}{}
	return nil
}

func (p *fakePortal) answer(method string, sender dbus.Sender, title string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	token := options["handle_token"].Value().(string)
	handle := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" +
		strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_") + "/" + token)
	if err := p.conn.Export(p, handle, "org.freedesktop.portal.Request"); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	p.calls <- chooserCall{method, title, options}
	if p.hold != nil {
		<-p.hold
	}
	if !p.silent {
		results := map[string]dbus.Variant{"uris": dbus.MakeVariant(p.uris)}
		if err := p.conn.Emit(handle, "org.freedesktop.portal.Request.Response", p.code, results); err != nil {
			return "", dbus.MakeFailedError(err)
		}
	}
	return handle, nil
}

func startPortal(t *testing.T, p *fakePortal) *fakePortal {
	t.Helper()
	conn, err := dbus.Connect(privateBus(t))
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	p.conn, p.calls, p.closed = conn, make(chan chooserCall, 1), make(chan struct{}, 1)
	require.NoError(t, conn.Export(p, "/org/freedesktop/portal/desktop", "org.freedesktop.portal.FileChooser"))
	reply, err := conn.RequestName("org.freedesktop.portal.Desktop", dbus.NameFlagDoNotQueue)
	require.NoError(t, err)
	require.Equal(t, dbus.RequestNameReplyPrimaryOwner, reply)
	return p
}

func uriOf(path string) string { return (&url.URL{Scheme: "file", Path: path}).String() }

func code(err error) string {
	var coded interface{ Code() string }
	if !errors.As(err, &coded) {
		return ""
	}
	return coded.Code()
}

func TestOpenDialogOffersWhatItsKindTakesAndReturnsTheChosenFiles(t *testing.T) {
	images := []string{"image/png", "image/jpeg", "image/webp", "image/tiff"}
	for kind, offered := range map[string]struct{ with, without []string }{
		KindPDF:        {[]string{"application/pdf"}, images},
		KindImage:      {images, []string{"application/pdf"}},
		KindPDFOrImage: {append([]string{"application/pdf"}, images...), nil},
	} {
		t.Run(kind, func(t *testing.T) {
			sandbox(t)
			p := startPortal(t, &fakePortal{uris: []string{uriOf("/d/a b ü.pdf"), uriOf("/d/c.pdf")}})

			paths, err := newModule(t).OpenDialog(t.Context(), "Open", kind, true)

			require.NoError(t, err)
			assert.Equal(t, []string{"/d/a b ü.pdf", "/d/c.pdf"}, paths)
			call := <-p.calls
			assert.Equal(t, "Open", call.title)
			assert.Equal(t, true, call.options["multiple"].Value())
			filters := call.options["filters"].String()
			assert.Contains(t, call.options["current_filter"].String(), offered.with[0])
			for _, mime := range offered.with {
				assert.Contains(t, filters, mime)
			}
			for _, mime := range offered.without {
				assert.NotContains(t, filters, mime)
			}
		})
	}
}

func TestSaveDialogSuggestsNameAndFolder(t *testing.T) {
	sandbox(t)
	p := startPortal(t, &fakePortal{uris: []string{uriOf("/d/out.pdf")}})

	path, err := newModule(t).SaveDialog(t.Context(), "Save as", "out.pdf", "/d")

	require.NoError(t, err)
	assert.Equal(t, "/d/out.pdf", path)
	call := <-p.calls
	assert.Equal(t, "SaveFile", call.method)
	assert.Equal(t, "out.pdf", call.options["current_name"].Value())
	assert.Equal(t, []byte("/d\x00"), call.options["current_folder"].Value())
	assert.Contains(t, call.options["filters"].String(), "application/pdf")
}

func TestDialogOutcomes(t *testing.T) {
	cases := []struct {
		name   string
		portal *fakePortal
		code   string
	}{
		{"canceled", &fakePortal{code: 1}, "CANCELED"},
		{"portal failed", &fakePortal{code: 2}, "EIO"},
		{"nothing local", &fakePortal{uris: []string{"sftp://host/a.pdf"}}, "EIO"},
		{"no portal", nil, "NOPORTAL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sandbox(t)
			if tc.portal == nil {
				privateBus(t)
			} else {
				startPortal(t, tc.portal)
			}

			_, err := newModule(t).OpenDialog(t.Context(), "Open", KindPDF, false)

			require.Error(t, err)
			got := code(err)
			if got == "" {
				got = "EIO"
			}
			assert.Equal(t, tc.code, got, err.Error())
		})
	}
}

func TestGivingUpClosesTheDialog(t *testing.T) {
	// The portal's answer to the call may or may not have arrived yet; both ways must close the dialog.
	for name, answered := range map[string]bool{"during the call": false, "while the user decides": true} {
		t.Run(name, func(t *testing.T) {
			sandbox(t)
			p := &fakePortal{silent: true}
			if !answered {
				p.hold = make(chan struct{})
				defer close(p.hold)
			}
			startPortal(t, p)
			pending := make(chan struct{}, 1)
			usual := requestPending
			requestPending = func() { pending <- struct{}{} }
			t.Cleanup(func() { requestPending = usual })
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			m := newModule(t)
			go func() {
				_, err := m.OpenDialog(ctx, "Open", KindPDF, false)
				done <- err
			}()
			await.Next(t, p.calls, "the call to the portal")
			if answered {
				await.Next(t, pending, "the answer of the portal")
			}

			cancel()

			assert.ErrorIs(t, await.Next(t, done, "the dialog to give up"), context.Canceled)
			assert.Empty(t, pending, "the portal had not answered yet")
			await.Next(t, p.closed, "the dialog to be closed")
		})
	}
}
