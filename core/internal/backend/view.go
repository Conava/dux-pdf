package backend

import (
	"context"
	"encoding/json"

	"github.com/duxlabs-dev/dux-go/ipc"

	"github.com/Conava/dux-pdf/core/internal/tiles"
)

type pageSource interface {
	TilePage(docID, pageID string) (tiles.Page, bool)
}

type viewModule struct {
	tiles *tiles.Store
	pages pageSource
}

type viewRequest struct {
	DocID    string  `json:"docId"`
	Channel  string  `json:"channel"`
	Seq      int     `json:"seq"`
	Replaces int     `json:"replaces"`
	Scale    float64 `json:"scale"`
	Pages    []struct {
		Page  string   `json:"page"`
		Rev   int      `json:"rev"`
		Fit   int      `json:"fit"`
		Tiles [][2]int `json:"tiles"`
	} `json:"pages"`
}

func (m *viewModule) Routes(mux *ipc.Mux) {
	mux.Handle("view.set", m.set)
}

func (m *viewModule) set(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	var view viewRequest
	raw, err := json.Marshal(req.Params)
	if err == nil {
		err = json.Unmarshal(raw, &view)
	}
	if err != nil {
		respondError(w, req, codedError{"INVALID", err.Error()})
		return
	}
	channel, ok := map[string]tiles.Channel{"pages": tiles.Pages, "sidebar": tiles.Sidebar, "grid": tiles.Grid}[view.Channel]
	if !ok || view.DocID == "" {
		respondError(w, req, codedError{"INVALID", "view.set needs docId and a known channel"})
		return
	}
	var wants []tiles.Want
	for _, page := range view.Pages {
		if page.Fit != 0 {
			wants = append(wants, tiles.Want{Page: page.Page, Rev: page.Rev, Fit: page.Fit})
		}
		for _, tile := range page.Tiles {
			wants = append(wants, tiles.Want{Page: page.Page, Rev: page.Rev, Scale: view.Scale, Col: tile[0], Row: tile[1]})
		}
	}
	m.tiles.Want(view.DocID, channel, view.Seq, view.Replaces, wants, func(pageID string) (tiles.Page, bool) {
		return m.pages.TilePage(view.DocID, pageID)
	})
	respond(w, req, nil)
}
