package backend

import (
	"context"
	"encoding/json"

	"github.com/duxlabs-dev/dux-go/ipc"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/text"
)

type textModule struct {
	text *text.Service
	bus  *ipc.EventBus
}

type textRequest struct {
	DocID    string     `json:"docId"`
	From     text.Point `json:"from"`
	To       text.Point `json:"to"`
	Unit     text.Unit  `json:"unit"`
	Seq      int        `json:"seq"`
	All      bool       `json:"all"`
	Query    string     `json:"query"`
	SearchID any        `json:"searchId"`
	FromPage string     `json:"fromPage"`
}

func newTextModule(e engine.Engine, documents text.Documents, bus *ipc.EventBus) *textModule {
	return &textModule{text: text.New(e, documents), bus: bus}
}

func (m *textModule) Routes(mux *ipc.Mux) {
	mux.Handle("text.select", textHandler(m.selectText))
	mux.Handle("text.copy", textHandler(m.copyText))
	mux.Handle("search.start", textHandler(m.startSearch))
	mux.Handle("search.stop", textHandler(m.stopSearch))
}

func (m *textModule) CloseDocument(docID string) { m.text.CloseDocument(docID) }

func (m *textModule) Close() { m.text.Close() }

func textHandler(answer func(context.Context, textRequest) (map[string]any, error)) ipc.Handler {
	return func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
		var request textRequest
		raw, err := json.Marshal(req.Params)
		if err == nil {
			err = json.Unmarshal(raw, &request)
		}
		if err != nil {
			respondError(w, req, codedError{"INVALID", err.Error()})
			return
		}
		fields, err := answer(ctx, request)
		if err != nil {
			respondError(w, req, err)
			return
		}
		respond(w, req, fields)
	}
}

func (m *textModule) selectText(ctx context.Context, r textRequest) (map[string]any, error) {
	pages, err := m.text.Select(ctx, r.DocID, r.From, r.To, r.Unit)
	if err != nil {
		return nil, err
	}
	if pages == nil {
		pages = []text.PageQuads{}
	}
	return map[string]any{"seq": r.Seq, "pages": pages, "empty": len(pages) == 0}, nil
}

func (m *textModule) copyText(ctx context.Context, r textRequest) (map[string]any, error) {
	var copied string
	var err error
	if r.All {
		copied, err = m.text.CopyAll(ctx, r.DocID)
	} else {
		copied, err = m.text.Copy(ctx, r.DocID, r.From, r.To, r.Unit)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"text": copied}, nil
}

func (m *textModule) startSearch(_ context.Context, r textRequest) (map[string]any, error) {
	return nil, m.text.Search(r.DocID, r.Query, r.SearchID, r.FromPage, func(results text.Results) {
		m.bus.Publish("search", results)
	})
}

func (m *textModule) stopSearch(_ context.Context, r textRequest) (map[string]any, error) {
	m.text.Stop(r.DocID)
	return nil, nil
}
