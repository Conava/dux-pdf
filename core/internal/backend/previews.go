package backend

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/duxlabs-dev/dux-go/ipc/params"
	"github.com/duxlabs-dev/dux-go/paths"

	"github.com/Conava/dux-pdf/core/internal/appname"
	"github.com/Conava/dux-pdf/core/internal/desktop"
	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/preview"
	"github.com/Conava/dux-pdf/core/internal/windows"
)

const (
	previewTopic = "previews"
	// Some hundred pictures of the start page.
	maxPreviewBytes = 64 << 20
)

type previewModule struct {
	desk  *desktop.Module
	disk  *preview.Disk
	maker *preview.Maker
	bus   *ipc.EventBus
}

func newPreviewModule(b *Backend, desk *desktop.Module) *previewModule {
	disk := preview.NewDisk(filepath.Join(paths.XDGCacheHome(), appname.Name, "previews"), desk.RecentPaths)
	desk.Sweep = disk.Sweep
	return &previewModule{desk: desk, disk: disk, bus: b.bus, maker: preview.New(preview.Config{
		Disk:   disk,
		Engine: b.engine,
		Cache:  preview.NewFolderCache(b.tileFolder, maxPreviewBytes),
		ReadPage: func(path string) int {
			at, _ := desk.Position(path)
			return at.Page
		},
		Learned: func(path string, info os.FileInfo, facts preview.Facts) {
			desk.SetFacts(path, info, desktop.Facts{Pages: facts.Pages, Shape: facts.Shape, Locked: facts.Locked})
		},
		Publish: func(r preview.Result) {
			event := map[string]any{"path": pathname.Text(r.Path)}
			if r.Read {
				event["read"] = true
			}
			if r.Error != "" {
				event["error"] = r.Error
			} else {
				event["file"], event["w"], event["h"] = r.File, r.W, r.H
			}
			b.bus.Publish(previewTopic, event)
		},
	})}
}

func (m *previewModule) Routes(mux *ipc.Mux) {
	mux.Handle("preview.set", m.set)
	mux.Handle("preview.forget", m.forgetAsked)
	mux.Handle("recent.remove", m.remove)
	mux.Handle("recent.show", m.show)
}

func (m *previewModule) Close() { m.maker.Close() }

// forget drops all previews and tells the window to drop what it shows of them.
func (m *previewModule) forget() {
	m.maker.ForgetAll()
	m.bus.Publish(previewTopic, map[string]any{"forgotten": true})
}

// forgetEverywhere also tells the other windows, and waits for them, so none still has the old content when it returns.
func (m *previewModule) forgetEverywhere(own string) {
	// The stored ones are dropped here only: the other windows may store new ones by the time they are asked.
	m.disk.Clear()
	m.forget()
	var asked sync.WaitGroup
	for _, socket := range windows.Sockets() {
		if socket != own {
			asked.Go(func() { _, _ = windows.Ask(socket, "preview.forget", nil) })
		}
	}
	asked.Wait()
}

func (m *previewModule) forgetAsked(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	m.forget()
	respond(w, req, nil)
}

func (m *previewModule) set(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	var view struct {
		Files []struct {
			Path string `json:"path"`
			Read bool   `json:"read"`
		} `json:"files"`
	}
	raw, err := json.Marshal(req.Params)
	if err == nil {
		err = json.Unmarshal(raw, &view)
	}
	if err != nil {
		respondError(w, req, codedError{"INVALID", err.Error()})
		return
	}
	wants := make([]preview.Want, 0, len(view.Files))
	for _, f := range view.Files {
		path, err := parsePath("files", f.Path)
		if err == nil && !filepath.IsAbs(path) {
			err = codedError{"INVALID", "preview.set needs absolute paths"}
		}
		if err != nil {
			respondError(w, req, err)
			return
		}
		wants = append(wants, preview.Want{Path: filepath.Clean(path), Read: f.Read})
	}
	m.maker.Set(params.IntOpt(req.Params, "seq", 0), params.IntOpt(req.Params, "height", 0), wants)
	respond(w, req, nil)
}

func (m *previewModule) remove(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	path, err := pathParam(req.Params, "path")
	if err == nil && !filepath.IsAbs(path) {
		err = codedError{"INVALID", "recent.remove needs an absolute path"}
	}
	if err == nil {
		err = m.desk.RemoveRecent(path)
	}
	if err != nil {
		respondError(w, req, err)
		return
	}
	m.maker.Forget(filepath.Clean(path))
	respond(w, req, nil)
}

// Only for files on the list: nothing else is shown in a file manager on a request over the socket.
func (m *previewModule) show(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	path, err := pathParam(req.Params, "path")
	if err == nil {
		var items []desktop.RecentItem
		items, err = m.desk.Recent()
		if err == nil && !slices.ContainsFunc(items, func(i desktop.RecentItem) bool { return i.Path == path && i.Exists }) {
			err = codedError{"NOTFOUND", "no such file among the recent ones"}
		}
	}
	if err == nil {
		err = desktop.ShowFile(ctx, path)
	}
	answer(w, req, nil, err)
}
