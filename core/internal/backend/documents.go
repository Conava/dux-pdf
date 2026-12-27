package backend

import (
	"context"
	"errors"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/duxlabs-dev/dux-go/ipc/params"
	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/session"
)

type documentsModule struct {
	store *session.Store
	lines func(ctx context.Context, docID, pageID string) ([][4]float64, error)
}

func (m *documentsModule) Routes(mux *ipc.Mux) {
	mux.Handle("doc.open", m.open)
	mux.Handle("doc.new", m.create)
	mux.Handle("doc.close", m.close)
	mux.Handle("doc.setMode", withSession(m.store, m.setMode))
	mux.Handle("doc.outline", withSession(m.store, m.outline))
	mux.Handle("doc.properties", withSession(m.store, m.properties))
	mux.Handle("page.info", withSession(m.store, m.pageInfo))
	mux.Handle("form.options", withSession(m.store, m.options))
	mux.Handle("annots.scan", withSession(m.store, m.scan))
	mux.Handle("annots.stop", withSession(m.store, m.stopScan))
	mux.Handle("annots.count", withSession(m.store, m.count))
}

func (m *documentsModule) Close() { m.store.Shutdown() }

type sessionHandler func(ctx context.Context, s *session.Session, p map[string]any) (map[string]any, error)

func withSession(store *session.Store, handle sessionHandler) ipc.Handler {
	return func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
		s, err := store.Get(params.StringOpt(req.Params, "docId", ""))
		var fields map[string]any
		if err == nil {
			fields, err = handle(ctx, s, req.Params)
		}
		answerDocument(store, w, req, fields, err)
	}
}

// answerDocument is for answers that may have a new document. Its form is looked for afterwards, since the UI drops
// events of a document that it doesn't know yet.
func answerDocument(store *session.Store, w *ipc.ConnWriter, req ipc.Request, fields map[string]any, err error) {
	answer(w, req, fields, err)
	id, _ := fields["docId"].(string)
	if s, unknown := store.Get(id); err == nil && unknown == nil {
		s.FindForm()
	}
}

func answer(w *ipc.ConnWriter, req ipc.Request, fields map[string]any, err error) {
	var refused *session.Error
	switch {
	case err == nil:
		respond(w, req, fields)
	case errors.As(err, &refused) && refused.Effect != "":
		log.Infof("%s: %s: %v", req.Method, refused.Code(), err)
		if req.ID != 0 {
			w.Respond(req.ID, map[string]any{
				"ok": false, "code": refused.Code(), "message": err.Error(), "effect": refused.Effect,
			})
		}
	default:
		respondError(w, req, err)
	}
}

func (m *documentsModule) open(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	path, err := requiredPath(req.Params)
	if err != nil {
		answer(w, req, nil, err)
		return
	}
	s, existing, err := m.store.Open(ctx, path, params.StringOpt(req.Params, "password", ""))
	if err != nil {
		answer(w, req, nil, err)
		return
	}
	fields := s.Document()
	fields["existing"] = existing
	answerDocument(m.store, w, req, fields, nil)
}

func (m *documentsModule) create(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	s, err := m.store.New(ctx)
	if err != nil {
		answer(w, req, nil, err)
		return
	}
	answer(w, req, s.Document(), nil)
}

func (m *documentsModule) close(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	docID := params.StringOpt(req.Params, "docId", "")
	// Requests are handled side by side, so the place comes with the close: sent on its own it could come too late.
	if at, ok := req.Params["place"].(map[string]any); ok {
		keepPlace(m.store.Desktop, docID, at)
	}
	err := m.store.Close(docID, params.BoolOpt(req.Params, "discard", false))
	answer(w, req, nil, err)
}

func (m *documentsModule) setMode(_ context.Context, s *session.Session, p map[string]any) (map[string]any, error) {
	return nil, s.SetMode(session.Mode(params.StringOpt(p, "mode", "")))
}

func (m *documentsModule) outline(ctx context.Context, s *session.Session, _ map[string]any) (map[string]any, error) {
	items, err := s.Outline(ctx)
	return map[string]any{"items": items}, err
}

func (m *documentsModule) properties(ctx context.Context, s *session.Session, _ map[string]any) (map[string]any, error) {
	return s.Properties(ctx)
}

func (m *documentsModule) pageInfo(ctx context.Context, s *session.Session, p map[string]any) (map[string]any, error) {
	pageID := params.StringOpt(p, "page", "")
	info, err := s.PageInfo(ctx, pageID)
	if err != nil {
		return nil, err
	}
	lines := [][4]float64{}
	if m.lines != nil {
		found, err := m.lines(ctx, s.ID, pageID)
		if err != nil {
			// Links and comments work without the text.
			log.Warnf("lines of page %s: %v", pageID, err)
		} else if found != nil {
			lines = found
		}
	}
	return map[string]any{"rev": info.Rev, "lines": lines, "links": info.Links, "annots": info.Annots, "fields": info.Fields}, nil
}

func (m *documentsModule) options(ctx context.Context, s *session.Session, p map[string]any) (map[string]any, error) {
	options, err := s.FieldOptions(ctx, params.StringOpt(p, "id", ""))
	if options == nil {
		options = []doc.Option{}
	}
	return map[string]any{"options": options}, err
}

func (m *documentsModule) count(ctx context.Context, s *session.Session, _ map[string]any) (map[string]any, error) {
	counts, err := s.CountAnnots(ctx)
	return map[string]any{"counts": counts}, err
}

func (m *documentsModule) scan(_ context.Context, s *session.Session, p map[string]any) (map[string]any, error) {
	id := p["scanId"]
	if id == nil {
		return nil, codedError{"INVALID", "annots.scan needs a scanId"}
	}
	return nil, s.Scan(id)
}

func (m *documentsModule) stopScan(_ context.Context, s *session.Session, p map[string]any) (map[string]any, error) {
	id := p["scanId"]
	if id == nil {
		return nil, codedError{"INVALID", "annots.stop needs a scanId"}
	}
	s.StopScan(id)
	return nil, nil
}
