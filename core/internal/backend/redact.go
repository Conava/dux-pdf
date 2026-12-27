package backend

import (
	"context"

	"github.com/duxlabs-dev/dux-go/ipc"

	"github.com/Conava/dux-pdf/core/internal/session"
)

type redactModule struct{ store *session.Store }

func (m *redactModule) Routes(mux *ipc.Mux) {
	mux.Handle("redact.check", withSession(m.store, m.check))
	mux.Handle("redact.stop", withSession(m.store, m.stop))
}

func (m *redactModule) check(ctx context.Context, s *session.Session, _ map[string]any) (map[string]any, error) {
	found, err := s.CheckRedaction(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"rev": found.Rev, "pages": found.Pages, "fields": found.Fields, "results": found.Results, "stays": found.Stays, "alsoOn": found.AlsoOn}, nil
}

func (m *redactModule) stop(_ context.Context, s *session.Session, _ map[string]any) (map[string]any, error) {
	s.StopRedactionCheck()
	return nil, nil
}
