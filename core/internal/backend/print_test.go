package backend

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

const portalRoot = "/org/freedesktop/portal/desktop"

// printer stands in for the print portal. held, when not nil, is what the dialog waits for.
type printer struct {
	conn        *dbus.Conn
	code, after uint32
	disabled    bool
	settings    map[string]string
	held        chan struct{}
	asked       chan string // the title of each dialog
	closed      chan struct{}
	printed     chan []byte
}

type heldRequest struct{ closed chan struct{} }

func (r heldRequest) Close() *dbus.Error {
	r.closed <- struct{}{}
	return nil
}

func (p *printer) PreparePrint(sender dbus.Sender, _, title string, _, _, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	if p.disabled {
		return "", dbus.NewError("org.freedesktop.portal.Error.NotAllowed", nil)
	}
	handle := p.handle(sender, options)
	if err := p.conn.Export(heldRequest{p.closed}, handle, "org.freedesktop.portal.Request"); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	p.asked <- title
	settings := map[string]dbus.Variant{}
	for key, value := range p.settings {
		settings[key] = dbus.MakeVariant(value)
	}
	answer := func() {
		_ = p.conn.Emit(handle, "org.freedesktop.portal.Request.Response", p.code,
			map[string]dbus.Variant{"settings": dbus.MakeVariant(settings), "token": dbus.MakeVariant(uint32(7))})
	}
	if p.held == nil {
		answer()
		return handle, nil
	}
	go func() {
		<-p.held
		answer()
	}()
	return handle, nil
}

func (p *printer) Print(sender dbus.Sender, _, _ string, fd dbus.UnixFD, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	file := os.NewFile(uintptr(fd), "printed")
	data, err := io.ReadAll(file)
	file.Close()
	if err != nil {
		return "", dbus.MakeFailedError(err)
	}
	p.printed <- data
	handle := p.handle(sender, options)
	if err := p.conn.Emit(handle, "org.freedesktop.portal.Request.Response", p.after, map[string]dbus.Variant{}); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	return handle, nil
}

func (p *printer) handle(sender dbus.Sender, options map[string]dbus.Variant) dbus.ObjectPath {
	return dbus.ObjectPath(fmt.Sprintf("%s/request/%s/%s", portalRoot,
		strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_"), options["handle_token"].Value()))
}

// startPrinter has to run after startBackend, which hides the session bus.
func startPrinter(t *testing.T, p *printer) *printer {
	t.Helper()
	dir := pdftest.SocketDir(t)
	config := filepath.Join(dir, "bus.conf")
	// Without a service directory the bus can't start the real portal.
	require.NoError(t, os.WriteFile(config, fmt.Appendf(nil, `<busconfig><type>session</type><listen>unix:dir=%s</listen>
		<policy context="default"><allow send_destination="*"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`, dir), 0o600))
	bus := exec.Command(pdftest.Program(t, "dbus-daemon"), "--config-file="+config, "--nofork", "--print-address=1")
	bus.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	out, err := bus.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, bus.Start())
	t.Cleanup(func() {
		_ = bus.Process.Kill()
		_ = bus.Wait()
	})
	address, err := bufio.NewReader(out).ReadString('\n')
	require.NoError(t, err)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
	conn, err := dbus.ConnectSessionBus()
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	p.conn, p.asked, p.closed, p.printed = conn, make(chan string, 4), make(chan struct{}, 4), make(chan []byte, 4)
	require.NoError(t, conn.Export(p, portalRoot, "org.freedesktop.portal.Print"))
	_, err = conn.RequestName("org.freedesktop.portal.Desktop", dbus.NameFlagDoNotQueue)
	require.NoError(t, err)
	return p
}

// waiting calls doc.print for the document's first page and returns at once.
func waiting(t *testing.T, b *Backend, document map[string]any) <-chan map[string]any {
	t.Helper()
	done := make(chan map[string]any, 1)
	params := map[string]any{"docId": document["docId"], "page": pageID(document, 0), "title": "Print"}
	go func() { done <- call(t, b, "doc.print", params) }()
	return done
}

func printPage(t *testing.T, b *Backend, document map[string]any, page int) map[string]any {
	t.Helper()
	return call(t, b, "doc.print", map[string]any{"docId": document["docId"], "page": pageID(document, page), "title": "Print"})
}

// pagesOf opens a printed file without a password and gives each page's size and annotation count, and its text.
func pagesOf(t *testing.T, b *Backend, data []byte) (boxes []engine.PageBox, texts []string) {
	t.Helper()
	src, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), "")
	require.NoError(t, err)
	defer b.engine.Forget(src)
	require.NoError(t, b.engine.With(context.Background(), src, engine.Interactive, func(d engine.Doc) error {
		boxes, err = d.Pages()
		if err != nil {
			return err
		}
		for i := range boxes {
			text, err := d.Text(i)
			if err != nil {
				return err
			}
			texts = append(texts, string(text.Runes))
			annots, err := d.Annots(i)
			if err != nil {
				return err
			}
			assert.Empty(t, annots, "page %d", i+1)
		}
		return nil
	}))
	return boxes, texts
}

// pdfsIn lists the files below the folders that hold a PDF. Files that come and go meanwhile don't count.
func pdfsIn(folders ...string) (files []string) {
	for _, folder := range folders {
		_ = filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.Type().IsRegular() {
				if data, err := os.ReadFile(path); err == nil && bytes.Contains(data, []byte("%PDF-")) {
					files = append(files, path)
				}
			}
			return nil
		})
	}
	return files
}

func TestPrintingWhatIsOnScreenChangesNothing(t *testing.T) {
	b := startBackend(t)
	p := startPrinter(t, &printer{})
	topic := events(t, b, "print")
	opened := openFixture(t, b, pdftest.Text(3))
	id, path := opened["docId"], opened["path"].(string)
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	ok(t, b, "doc.setMode", map[string]any{"docId": id, "mode": "edit"})
	rev := 1
	edit := func(op map[string]any) {
		ok(t, b, "doc.edit", map[string]any{"docId": id, "baseRev": rev, "op": op})
		rev++
	}
	edit(map[string]any{"type": "annot.add", "annots": []any{map[string]any{
		"page": pageID(opened, 0), "kind": "textbox", "rect": []any{100, 300, 400, 340}, "text": "not saved yet", "fontSize": 12, "color": "#000000",
	}}})
	edit(map[string]any{"type": "pages.rotate", "pages": []any{pageID(opened, 1)}, "by": 90})
	edit(map[string]any{"type": "pages.move", "pages": []any{pageID(opened, 2)}, "before": pageID(opened, 0)})
	edit(map[string]any{"type": "pages.insert", "after": pageID(opened, 1), "from": map[string]any{
		"kind": "file", "path": writeFixture(t, "other.pdf", pdftest.Links()), "range": "2",
	}})

	answer := printPage(t, b, opened, 0)

	require.Equal(t, true, answer["ok"], answer)
	assert.Equal(t, "Print", await.Next(t, p.asked, "the dialog"))
	assert.Equal(t, map[string]any{"docId": id, "state": "preparing"}, await.Next(t, topic, "the event"))
	boxes, texts := pagesOf(t, b, await.Next(t, p.printed, "the file"))
	require.Len(t, boxes, 4)
	assert.Contains(t, texts[0], "Chapter 3")
	assert.Contains(t, texts[1], "Chapter 1")
	assert.Contains(t, texts[2], "Chapter 2")
	assert.Contains(t, texts[3], "Section 2", "inserted")
	assert.Greater(t, boxes[2].Width, boxes[2].Height, "turned")
	assert.Less(t, boxes[1].Width, boxes[1].Height)

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, before, after, "the file")
	// The next change is based on the same revision, and undoes like before: printing did nothing to the document.
	edit(map[string]any{"type": "meta.set", "title": "After"})
}

func TestPrintingTheCurrentPageFollowsItsNewPlace(t *testing.T) {
	b := startBackend(t)
	p := startPrinter(t, &printer{settings: map[string]string{"print-pages": "current"}, held: make(chan struct{})})
	opened := openFixture(t, b, pdftest.Text(3))
	id := opened["docId"]
	ok(t, b, "doc.setMode", map[string]any{"docId": id, "mode": "edit"})
	done := waiting(t, b, opened) // page 1 is looked at
	await.Next(t, p.asked, "the dialog")
	assert.Equal(t, "BUSY", printPage(t, b, opened, 0)["code"])

	ok(t, b, "doc.edit", map[string]any{"docId": id, "baseRev": 1, "op": map[string]any{
		"type": "pages.move", "pages": []any{pageID(opened, 0)}, "before": nil,
	}})
	close(p.held)

	require.Equal(t, true, await.Next(t, done, "the answer")["ok"])
	_, texts := pagesOf(t, b, await.Next(t, p.printed, "the file"))
	require.Len(t, texts, 1)
	assert.Contains(t, texts[0], "Chapter 1")
}

func TestPrintingAProtectedFileWritesNothingOpenToDisk(t *testing.T) {
	b := startBackend(t)
	p := startPrinter(t, &printer{})
	temporary := t.TempDir()
	t.Setenv("TMPDIR", temporary)
	answer := call(t, b, "doc.open", map[string]any{"path": writeFixture(t, "secret.pdf", pdftest.Password()), "password": pdftest.UserPassword})
	require.Equal(t, true, answer["ok"], answer)
	require.Equal(t, true, printPage(t, b, answer, 0)["ok"])

	data := await.Next(t, p.printed, "the file")
	assert.NotContains(t, string(data), "/Encrypt")
	_, texts := pagesOf(t, b, data)
	assert.Len(t, texts, 3)
	// only the protected file itself
	source := answer["path"].(string)
	assert.Equal(t, []string{source}, pdfsIn(temporary, filepath.Dir(source), filepath.Join(os.Getenv("XDG_CACHE_HOME"), "dpdf"),
		os.Getenv("XDG_STATE_HOME"), os.Getenv("XDG_DATA_HOME"), os.Getenv("XDG_RUNTIME_DIR")))
}

func TestPrintingAFileThatForbidsIt(t *testing.T) {
	b := startBackend(t)
	p := startPrinter(t, &printer{})
	opened := openFixture(t, b, pdftest.Unprintable())

	assert.Equal(t, "NOPERM", printPage(t, b, opened, 0)["code"])
	assert.Empty(t, p.asked, "no dialog for what can't be printed")

	unlocked := ok(t, b, "doc.unlock", map[string]any{"docId": opened["docId"], "as": "same"})
	assert.Equal(t, true, printPage(t, b, unlocked, 0)["ok"])
}

func TestPrintErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		printer *printer
		code    string
	}{
		"canceled":      {&printer{code: 1}, "CANCELED"},
		"disabled":      {&printer{disabled: true}, "PRINTDISABLED"},
		"not confirmed": {&printer{after: 2}, "PRINT"},
		"no page":       {&printer{settings: map[string]string{"print-pages": "ranges", "page-ranges": "9-"}}, "INVALID"},
		"no portal":     {nil, "NOPORTAL"},
	} {
		t.Run(name, func(t *testing.T) {
			b := startBackend(t)
			if tc.printer != nil {
				startPrinter(t, tc.printer)
			}
			opened := openFixture(t, b, pdftest.Text(2))

			assert.Equal(t, tc.code, printPage(t, b, opened, 0)["code"])
			// A print that failed leaves nothing in the way of the next one.
			assert.Equal(t, tc.code, printPage(t, b, opened, 0)["code"])
		})
	}
}

func TestClosingWhileTheDialogIsOpenClosesTheDialog(t *testing.T) {
	for name, closing := range map[string]func(t *testing.T, b *Backend, document map[string]any){
		"the tab": func(t *testing.T, b *Backend, document map[string]any) {
			ok(t, b, "doc.close", map[string]any{"docId": document["docId"]})
		},
		"the window": func(t *testing.T, b *Backend, _ map[string]any) { b.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			b := startBackend(t)
			p := startPrinter(t, &printer{held: make(chan struct{})})
			defer close(p.held)
			opened := openFixture(t, b, pdftest.Text(1))
			var answered <-chan map[string]any
			if name == "the tab" {
				answered = waiting(t, b, opened)
			} else {
				conn := send(t, b, "doc.print", map[string]any{"docId": opened["docId"], "page": pageID(opened, 0), "title": "Print"})
				defer conn.Close()
			}
			await.Next(t, p.asked, "the dialog")

			closing(t, b, opened)

			await.Next(t, p.closed, "the dialog to be closed")
			assert.Empty(t, p.printed)
			if name == "the tab" {
				assert.Equal(t, "CANCELED", await.Next(t, answered, "the answer")["code"])
			}
		})
	}
}

// send makes a request and doesn't wait for its answer, which a backend that closes never gives.
func send(t *testing.T, b *Backend, method string, params map[string]any) net.Conn {
	t.Helper()
	conn, err := net.Dial("unix", b.SocketPath())
	require.NoError(t, err)
	line, err := json.Marshal(map[string]any{"id": 1, "method": method, "params": params})
	require.NoError(t, err)
	_, err = conn.Write(append(line, '\n'))
	require.NoError(t, err)
	return conn
}
