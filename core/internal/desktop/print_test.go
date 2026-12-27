package desktop

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

const printPath = "/org/freedesktop/portal/desktop"

type prepared struct {
	title   string
	options map[string]dbus.Variant
}

// sent is what Print got: the content read from the descriptor, and what could be done with the descriptor.
type sent struct {
	content         string
	options         map[string]dbus.Variant
	write, truncate error
	seals           int
}

type printPortal struct {
	conn *dbus.Conn

	settings, setup          map[string]any
	prepareCode, printCode   uint32
	prepareFails, printFails string // the name of a D-Bus error
	prepareWaits, printWaits bool
	prepares                 chan prepared
	prints                   chan sent
	closed                   chan struct{}
}

type printRequest struct{ closed chan struct{} }

func (r printRequest) Close() *dbus.Error {
	r.closed <- struct{}{}
	return nil
}

func (p *printPortal) PreparePrint(sender dbus.Sender, parent, title string, settings, setup, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	asked := func() { p.prepares <- prepared{title, options} }
	if p.prepareFails != "" {
		asked()
		return "", dbus.NewError(p.prepareFails, nil)
	}
	variants := func(values map[string]any) map[string]dbus.Variant {
		out := map[string]dbus.Variant{}
		for key, value := range values {
			out[key] = dbus.MakeVariant(value)
		}
		return out
	}
	return p.respond(sender, options, asked, p.prepareWaits, p.prepareCode, map[string]dbus.Variant{
		"settings":   dbus.MakeVariant(variants(p.settings)),
		"page-setup": dbus.MakeVariant(variants(p.setup)),
		"token":      dbus.MakeVariant(uint32(4711)),
	})
}

func (p *printPortal) Print(sender dbus.Sender, parent, title string, fd dbus.UnixFD, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	file := os.NewFile(uintptr(fd), "sent")
	got := sent{options: options}
	// The position is the one the sender left it at.
	content, err := io.ReadAll(file)
	if err != nil {
		file.Close()
		return "", dbus.MakeFailedError(err)
	}
	got.content = string(content)
	_, got.write = file.WriteAt([]byte("x"), 0)
	got.truncate = file.Truncate(0)
	got.seals, _ = unix.FcntlInt(file.Fd(), unix.F_GET_SEALS, 0)
	// Closed before the test hears of the call, since it counts the files that are open.
	if err := file.Close(); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	received := func() { p.prints <- got }
	if p.printFails != "" {
		received()
		return "", dbus.NewError(p.printFails, nil)
	}
	return p.respond(sender, options, received, p.printWaits, p.printCode, map[string]dbus.Variant{})
}

// respond tells the test of the call once the request can be closed.
func (p *printPortal) respond(sender dbus.Sender, options map[string]dbus.Variant, heard func(), waits bool, code uint32, results map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	token := options["handle_token"].Value().(string)
	handle := dbus.ObjectPath(printPath + "/request/" + strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_") + "/" + token)
	if err := p.conn.Export(printRequest{p.closed}, handle, "org.freedesktop.portal.Request"); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	heard()
	if !waits {
		if err := p.conn.Emit(handle, "org.freedesktop.portal.Request.Response", code, results); err != nil {
			return "", dbus.MakeFailedError(err)
		}
	}
	return handle, nil
}

func startPrintPortal(t *testing.T, p *printPortal) *printPortal {
	t.Helper()
	sandbox(t)
	conn, err := dbus.Connect(privateBus(t))
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	p.conn = conn
	p.prepares, p.prints, p.closed = make(chan prepared, 4), make(chan sent, 4), make(chan struct{}, 4)
	require.NoError(t, conn.Export(p, printPath, "org.freedesktop.portal.Print"))
	reply, err := conn.RequestName("org.freedesktop.portal.Desktop", dbus.NameFlagDoNotQueue)
	require.NoError(t, err)
	require.Equal(t, dbus.RequestNameReplyPrimaryOwner, reply)
	return p
}

// openMemory counts the files in memory that this process has open for printing.
func openMemory(t *testing.T) (count int) {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	require.NoError(t, err)
	for _, entry := range entries {
		if target, err := os.Readlink("/proc/self/fd/" + entry.Name()); err == nil && strings.HasPrefix(target, "/memfd:print") {
			count++
		}
	}
	return count
}

type makes = func(context.Context, PrintChoice) ([]byte, error)

func bytesOf(content string) makes {
	return func(context.Context, PrintChoice) ([]byte, error) { return []byte(content), nil }
}

// document is one that doesn't change while the dialog is open.
func document(current, pages int, build makes) func() (Printable, error) {
	return func() (Printable, error) { return Printable{Current: current, Pages: pages, Make: build}, nil }
}

func TestPrintSendsWhatWasMadeForTheChoice(t *testing.T) {
	p := startPrintPortal(t, &printPortal{})

	err := newModule(t).Print(context.Background(), "letter.pdf", document(1, 3, bytesOf("%PDF-1.7 printed")))

	require.NoError(t, err)
	asked := await.Next(t, p.prepares, "PreparePrint")
	assert.Equal(t, "letter.pdf", asked.title)
	assert.Equal(t, true, asked.options["modal"].Value())
	assert.Equal(t, true, asked.options["has_current_page"].Value())
	assert.Equal(t, []string{"pdf"}, asked.options["supported_output_file_formats"].Value())
	got := await.Next(t, p.prints, "Print")
	assert.Equal(t, "%PDF-1.7 printed", got.content)
	assert.Equal(t, uint32(4711), got.options["token"].Value())
	assert.Error(t, got.write, "written to")
	assert.Error(t, got.truncate, "cut off")
	const sealed = unix.F_SEAL_WRITE | unix.F_SEAL_GROW | unix.F_SEAL_SHRINK
	assert.Equal(t, sealed, got.seals&sealed)
	assert.Zero(t, openMemory(t))
}

func TestPrintChoiceSaysWhatIsLeftToDo(t *testing.T) {
	a4 := map[string]any{"Width": 210.0, "Height": 297.0, "Orientation": "portrait"}
	wide := map[string]any{"Width": 210.0, "Height": 297.0, "Orientation": "reverse_landscape"}
	a4Points := [2]float64{210 * 72 / 25.4, 297 * 72 / 25.4}
	all := func(extra ...map[string]any) map[string]any {
		settings := map[string]any{}
		for _, more := range extra {
			for key, value := range more {
				settings[key] = value
			}
		}
		return settings
	}
	gtk := map[string]any{"printer": "Office"}
	file := map[string]any{"output-uri": "file:///tmp/out.pdf"}
	// Settings that CUPS applies for a real printer and nobody for a file.
	stacked := map[string]any{"page-set": "even", "reverse": "true", "n-copies": "2", "collate": "true"}

	cases := []struct {
		name     string
		settings map[string]any
		setup    map[string]any
		current  int
		pages    int
		want     PrintChoice
	}{
		{"nothing set", nil, nil, 0, 3, PrintChoice{Pages: []int{0, 1, 2}, Scale: 1, PerSheet: 1}},
		{"all pages", all(gtk, map[string]any{"print-pages": "all"}), a4, 0, 2, PrintChoice{Pages: []int{0, 1}, Scale: 1, PerSheet: 1}},
		{"current page", all(gtk, map[string]any{"print-pages": "current"}), nil, 3, 5, PrintChoice{Pages: []int{3}, Scale: 1, PerSheet: 1}},
		{
			"ranges as GTK writes them",
			all(gtk, map[string]any{"print-pages": "ranges", "page-ranges": "0-2,4,6-"}), nil, 0, 9,
			PrintChoice{Pages: []int{0, 1, 2, 4, 6, 7, 8}, Scale: 1, PerSheet: 1},
		},
		{
			"a range as KDE writes it, past the end",
			all(map[string]any{"print-pages": "ranges", "page-ranges": "1-99"}), nil, 0, 3,
			PrintChoice{Pages: []int{1, 2}, Scale: 1, PerSheet: 1},
		},
		{
			"ranges nobody can read count as not set",
			all(map[string]any{"print-pages": "ranges", "page-ranges": "x,5-2,-1"}), nil, 0, 2,
			PrintChoice{Pages: []int{0, 1}, Scale: 1, PerSheet: 1},
		},
		{"scale", all(gtk, map[string]any{"scale": "50"}), nil, 0, 1, PrintChoice{Pages: []int{0}, Scale: 0.5, PerSheet: 1}},
		{"unreadable scale", all(map[string]any{"scale": "NaN"}), nil, 0, 1, PrintChoice{Pages: []int{0}, Scale: 1, PerSheet: 1}},
		{
			"CUPS does the rest for GTK's printers",
			all(gtk, stacked, map[string]any{"number-up": "4"}), a4, 0, 3,
			PrintChoice{Pages: []int{0, 1, 2}, Scale: 1, PerSheet: 1},
		},
		{
			"KDE's printers leave pages per sheet to us, the rest to CUPS",
			all(map[string]any{"reverse": "yes", "n-copies": "3", "page-set": "odd", "number-up": "2", "number-up-layout": "rltb"}), a4, 0, 3,
			PrintChoice{Pages: []int{0, 1, 2}, Scale: 1, PerSheet: 2, Layout: "rltb", Paper: a4Points},
		},
		{
			"a file from GTK gets everything done here",
			all(gtk, file, map[string]any{"reverse": "true", "n-copies": "2", "collate": "true"}), nil, 0, 3,
			PrintChoice{Pages: []int{2, 1, 0, 2, 1, 0}, Scale: 1, PerSheet: 1},
		},
		{
			"copies that aren't collated",
			all(file, map[string]any{"n-copies": "2", "collate": "no"}), nil, 0, 2,
			PrintChoice{Pages: []int{0, 0, 1, 1}, Scale: 1, PerSheet: 1},
		},
		{"even pages", all(file, map[string]any{"page-set": "even"}), nil, 0, 5, PrintChoice{Pages: []int{1, 3}, Scale: 1, PerSheet: 1}},
		{"odd pages", all(file, map[string]any{"page-set": "odd"}), nil, 0, 5, PrintChoice{Pages: []int{0, 2, 4}, Scale: 1, PerSheet: 1}},
		{
			"whole sheets are reversed and copied",
			all(file, map[string]any{"number-up": "2", "reverse": "yes", "n-copies": "2", "collate": "yes"}), wide, 0, 3,
			PrintChoice{Pages: []int{2, -1, 0, 1, 2, -1, 0, 1}, Scale: 1, PerSheet: 2, Layout: "lrtb", Paper: [2]float64{a4Points[1], a4Points[0]}},
		},
		{
			"even sheets",
			all(file, map[string]any{"number-up": "2", "page-set": "even"}), nil, 0, 5,
			PrintChoice{Pages: []int{2, 3}, Scale: 1, PerSheet: 2, Layout: "lrtb"},
		},
		{
			"unreadable values count as not set",
			all(file, map[string]any{"number-up": "7", "number-up-layout": "diagonal", "n-copies": "-3", "reverse": "maybe", "page-set": "some", "print-pages": "half"}),
			map[string]any{"Width": -1.0, "Height": 297.0}, 0, 2,
			PrintChoice{Pages: []int{0, 1}, Scale: 1, PerSheet: 1},
		},
		{"values of the wrong type", all(file, map[string]any{"scale": 50.0, "n-copies": int32(2)}), nil, 0, 1, PrintChoice{Pages: []int{0}, Scale: 1, PerSheet: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			startPrintPortal(t, &printPortal{settings: tc.settings, setup: tc.setup})
			var got PrintChoice

			err := newModule(t).Print(context.Background(), "x", document(tc.current, tc.pages,
				func(_ context.Context, choice PrintChoice) ([]byte, error) {
					got = choice
					return []byte("x"), nil
				}))

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestPrintOutcomes(t *testing.T) {
	const notAllowed = "org.freedesktop.portal.Error.NotAllowed"
	const failed = "org.freedesktop.DBus.Error.Failed"
	failure := errors.New("the file can't be made")
	cases := []struct {
		name   string
		portal *printPortal
		build  func(context.Context, PrintChoice) ([]byte, error)
		code   string
		sends  bool
	}{
		{name: "canceled", portal: &printPortal{prepareCode: 1}, code: "CANCELED"},
		{name: "the dialog failed", portal: &printPortal{prepareCode: 2}, code: ""},
		{name: "printing disabled", portal: &printPortal{prepareFails: notAllowed}, code: "PRINTDISABLED"},
		{name: "disabled at the second call", portal: &printPortal{printFails: notAllowed}, code: "PRINTDISABLED", sends: true},
		{name: "no pages chosen", portal: &printPortal{settings: map[string]any{"print-pages": "ranges", "page-ranges": "7-9"}}, code: "INVALID"},
		{
			name:   "no even sheet",
			portal: &printPortal{settings: map[string]any{"output-uri": "file:///x", "print-pages": "current", "page-set": "even"}},
			code:   "INVALID",
		},
		{
			name:   "too many copies",
			portal: &printPortal{settings: map[string]any{"output-uri": "file:///x", "n-copies": "1000000000000"}},
			code:   "TOOMANY",
		},
		{name: "the file can't be made", portal: &printPortal{}, build: func(context.Context, PrintChoice) ([]byte, error) { return nil, failure }},
		{name: "not confirmed", portal: &printPortal{printCode: 2}, code: "PRINT", sends: true},
		{name: "KDE's failure looks like a cancel", portal: &printPortal{printCode: 1}, code: "PRINT", sends: true},
		{name: "the second call fails", portal: &printPortal{printFails: failed}, code: "PRINT", sends: true},
		{name: "no print interface", portal: nil, code: "NOPORTAL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.portal == nil {
				// A portal that has other interfaces only.
				startPortal(t, &fakePortal{})
			} else {
				startPrintPortal(t, tc.portal)
			}
			build := tc.build
			if build == nil {
				build = bytesOf("x")
			}

			err := newModule(t).Print(context.Background(), "x", document(0, 3, build))

			require.Error(t, err)
			if tc.build != nil {
				assert.ErrorIs(t, err, failure)
			}
			assert.Equal(t, tc.code, code(err), err.Error())
			if tc.portal != nil {
				assert.Equal(t, tc.sends, len(tc.portal.prints) == 1)
			}
			assert.Zero(t, openMemory(t))
		})
	}
}

func TestPrintWithoutAPortal(t *testing.T) {
	for name, bus := range map[string]func(t *testing.T){
		"no bus":    func(t *testing.T) { sandbox(t) },
		"empty bus": func(t *testing.T) { sandbox(t); privateBus(t) },
	} {
		t.Run(name, func(t *testing.T) {
			bus(t)

			err := newModule(t).Print(context.Background(), "x", document(0, 1, bytesOf("x")))

			assert.Equal(t, "NOPORTAL", code(err), "%v", err)
		})
	}
}

func TestGivingUpClosesThePrintRequest(t *testing.T) {
	for name, portal := range map[string]*printPortal{
		"while the user decides": {prepareWaits: true},
		"while it prints":        {printWaits: true},
	} {
		t.Run(name, func(t *testing.T) {
			p := startPrintPortal(t, portal)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			m := newModule(t)
			go func() { done <- m.Print(ctx, "x", document(0, 1, bytesOf("x"))) }()
			if p.prepareWaits {
				await.Next(t, p.prepares, "PreparePrint")
			} else {
				await.Next(t, p.prints, "Print")
			}

			cancel()

			assert.ErrorIs(t, await.Next(t, done, "the end of Print"), context.Canceled)
			await.Next(t, p.closed, "the request to be closed")
			assert.Zero(t, openMemory(t))
		})
	}
}

func TestPrintNeverLeavesPagesOutSilently(t *testing.T) {
	p := startPrintPortal(t, &printPortal{})

	err := newModule(t).Print(context.Background(), "x", document(0, maxPrinted+1, bytesOf("x")))

	assert.Equal(t, "TOOMANY", code(err), "%v", err)
	assert.Empty(t, p.prints)
}

func TestPrintLooksAtTheDocumentOnceTheDialogIsClosed(t *testing.T) {
	p := startPrintPortal(t, &printPortal{})
	gone := errors.New("the document is gone")

	err := newModule(t).Print(context.Background(), "x", func() (Printable, error) {
		assert.Len(t, p.prepares, 1, "asked before the dialog")
		return Printable{}, gone
	})

	assert.ErrorIs(t, err, gone)
	assert.Empty(t, p.prints)
}
