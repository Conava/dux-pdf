package backend

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/duxlabs-dev/dux-go/ipc/params"
	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/desktop"
	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/windows"
)

const OpenEnv = "DPDF_OPEN"

type desktopModule struct {
	desk      *desktop.Module
	unsaved   func() []map[string]any
	socket    func() string
	file      func(path string) string // the path of the open document that has this file, or empty
	forget    func(discard []string)   // deletes what is kept for recovery
	look      func()                   // compares the open files with those on disk, without waiting for it
	terminate func()

	mu     sync.Mutex
	asking []chan error
	// The window quits only when it has seen the last request, so both are under one lock.
	sent    int // number of the last request to show the window
	leaving bool
}

var errLeaving = codedError{"CLOSING", "the window is closing"}

// tell numbers a request for the window, which has to show itself for it.
func (m *desktopModule) tell(event map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leaving {
		return errLeaving
	}
	m.sent++
	event["n"] = m.sent
	m.desk.UI(event)
	return nil
}

// leave agrees to quit unless a request came after the one numbered seen.
func (m *desktopModule) leave(seen int) (last int, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.leaving = seen >= m.sent
	return m.sent, m.leaving
}

func (m *desktopModule) Routes(mux *ipc.Mux) {
	mux.Handle("ui.show", m.show)
	mux.Handle("ui.open", m.open)
	mux.Handle("ui.reveal", m.reveal)
	mux.Handle("ui.focused", m.focused)
	mux.Handle("ui.quit", m.quit)
	mux.Handle("ui.stay", m.stay)
	mux.Handle("dialog.open", m.openDialog)
	mux.Handle("dialog.save", m.saveDialog)
	mux.Handle("recent.list", m.recentList)
	mux.Handle("recent.remove", m.recentRemove)
	mux.Handle("position.set", m.setPosition)
}

func (m *desktopModule) Subscribed(topics []string) { m.desk.Subscribed(topics) }

func (m *desktopModule) Close() { m.desk.Close() }

func (m *desktopModule) show(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	if err := m.tell(map[string]any{"action": "show"}); err != nil {
		respondError(w, req, err)
		return
	}
	respond(w, req, nil)
}

func (m *desktopModule) open(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	if err := m.request(req.Params); err != nil {
		respondError(w, req, err)
		return
	}
	respond(w, req, nil)
}

func (m *desktopModule) request(p map[string]any) error {
	paths, err := pathList(p, "paths")
	if err != nil {
		return err
	}
	newDocument := params.BoolOpt(p, "new", false)
	if len(paths) == 0 && !newDocument {
		return codedError{"INVALID", "ui.open needs paths or new"}
	}
	return m.tell(map[string]any{"action": "open", "paths": pathTexts(paths), "new": newDocument})
}

// takeOpenEnv unsets the variable, or the UI and what it starts would inherit it.
func (m *desktopModule) takeOpenEnv() {
	raw := os.Getenv(OpenEnv)
	if raw == "" {
		return
	}
	_ = os.Unsetenv(OpenEnv)
	var p map[string]any
	err := json.Unmarshal([]byte(raw), &p)
	if err == nil {
		err = m.request(p)
	}
	if err != nil {
		log.Warnf("%s: %v", OpenEnv, err)
	}
}

func (m *desktopModule) reveal(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	// The answer has the paths as they were asked for, since the caller compares them.
	asked := params.StringSlice(req.Params, "paths")
	paths, err := pathList(req.Params, "paths")
	if err != nil {
		respondError(w, req, err)
		return
	}
	m.mu.Lock()
	leaving := m.leaving
	m.mu.Unlock()
	if leaving {
		respondError(w, req, errLeaving)
		return
	}
	revealed := []string{}
	if params.BoolOpt(req.Params, "others", false) {
		others := slices.DeleteFunc(windows.Sockets(), func(socket string) bool { return socket == m.socket() })
		left, _ := windows.Reveal(asked, others)
		revealed = append(revealed, slices.DeleteFunc(asked, func(path string) bool { return slices.Contains(left, path) })...)
	} else if open := m.openFiles(paths); len(open) > 0 {
		var files []string
		for i, path := range paths {
			if file, isOpen := open[path]; isOpen {
				revealed, files = append(revealed, asked[i]), append(files, file)
			}
		}
		// the lookup takes time, and the window may have agreed to quit by now
		if err := m.tell(map[string]any{"action": "open", "paths": pathTexts(files), "new": false}); err != nil {
			respondError(w, req, err)
			return
		}
	}
	respond(w, req, map[string]any{"revealed": revealed})
}

// A path can be on a drive that doesn't answer, so each is looked up on its own and for a short time.
func (m *desktopModule) openFiles(paths []string) map[string]string {
	type found struct{ path, file string }
	answers := make(chan found, len(paths))
	for _, path := range paths {
		go func() { answers <- found{path, m.file(path)} }()
	}
	open := map[string]string{}
	late := time.After(windows.Patience(m.socket()) / 2) // the caller still waits for the answer
	for range paths {
		select {
		case f := <-answers:
			if f.file != "" {
				open[f.path] = f.file
			}
		case <-late:
			return open
		}
	}
	return open
}

// The socket's date tells a launch which window was used last.
func (m *desktopModule) focused(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	_ = os.Chtimes(m.socket(), time.Time{}, time.Now())
	m.look()
	respond(w, req, nil)
}

// The UI answers with confirmed, names in discard the documents whose changes the user gives up, and in seen the
// number of the last request it got.
func (m *desktopModule) quit(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	if !params.BoolOpt(req.Params, "confirmed", false) {
		m.ask(ctx, w, req)
		return
	}
	discard := params.StringSlice(req.Params, "discard")
	left := slices.DeleteFunc(m.unsaved(), func(document map[string]any) bool {
		return slices.Contains(discard, document["docId"].(string))
	})
	if len(left) > 0 {
		w.Respond(req.ID, map[string]any{
			"ok": false, "code": "UNSAVED", "message": "a document has unsaved changes", "documents": left,
		})
		return
	}
	if last, ok := m.leave(params.IntOpt(req.Params, "seen", math.MaxInt)); !ok {
		m.decide(codedError{"CANCELED", "the window stays open"})
		w.Respond(req.ID, map[string]any{
			"ok": false, "code": "OPENED", "message": "something was opened meanwhile", "n": last,
		})
		return
	}
	// A launch from now on starts another window.
	_ = os.Remove(m.socket())
	m.decide(nil)
	m.forget(discard)
	respond(w, req, nil)
	m.desk.Close()
	m.terminate()
}

func (m *desktopModule) ask(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
	decided := make(chan error, 1)
	m.mu.Lock()
	m.asking = append(m.asking, decided)
	m.mu.Unlock()
	m.desk.UI(map[string]any{"action": "quit"})
	select {
	case err := <-decided:
		if err != nil {
			respondError(w, req, err)
			return
		}
		respond(w, req, nil)
	case <-ctx.Done():
	}
}

func (m *desktopModule) decide(result error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, decided := range m.asking {
		decided <- result
	}
	m.asking = nil
}

func (m *desktopModule) stay(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	m.decide(codedError{"CANCELED", "the window stays open"})
	respond(w, req, nil)
}

func (m *desktopModule) openDialog(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	chosen, err := m.desk.OpenDialog(ctx,
		params.StringOpt(req.Params, "title", ""),
		params.StringOpt(req.Params, "kind", desktop.KindPDF),
		params.BoolOpt(req.Params, "multiple", false))
	if err != nil {
		respondError(w, req, err)
		return
	}
	respond(w, req, map[string]any{"paths": pathTexts(chosen)})
}

func (m *desktopModule) saveDialog(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	folder, err := pathParam(req.Params, "folder")
	if err != nil {
		respondError(w, req, err)
		return
	}
	chosen, err := m.desk.SaveDialog(ctx,
		params.StringOpt(req.Params, "title", ""),
		params.StringOpt(req.Params, "name", ""),
		folder)
	if err != nil {
		respondError(w, req, err)
		return
	}
	respond(w, req, map[string]any{"path": pathname.Text(chosen)})
}

func (m *desktopModule) recentList(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	items, err := m.desk.Recent()
	if err != nil {
		respondError(w, req, err)
		return
	}
	for i := range items {
		items[i].Path = pathname.Text(items[i].Path)
	}
	respond(w, req, map[string]any{"items": items})
}

func (m *desktopModule) recentRemove(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	path, err := pathParam(req.Params, "path")
	if err != nil {
		respondError(w, req, err)
		return
	}
	if !filepath.IsAbs(path) {
		respondError(w, req, codedError{"INVALID", "recent.remove needs an absolute path"})
		return
	}
	if err := m.desk.RemoveRecent(path); err != nil {
		respondError(w, req, err)
		return
	}
	respond(w, req, nil)
}

func (m *desktopModule) setPosition(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	stored := m.desk.SetPagePosition(
		params.StringOpt(req.Params, "docId", ""),
		params.StringOpt(req.Params, "page", ""),
		params.FloatOpt(req.Params, "y", 0),
		params.FloatOpt(req.Params, "zoom", 0))
	if !stored {
		if req.ID != 0 {
			respondError(w, req, codedError{"NOTFOUND", "no such page in an open document"})
		}
		return
	}
	respond(w, req, nil)
}
