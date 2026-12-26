package backend

import (
	"context"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/duxlabs-dev/dux-go/ipc/params"

	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/session"
)

type saveModule struct{ store *session.Store }

func (m *saveModule) Routes(mux *ipc.Mux) {
	mux.Handle("doc.save", withSession(m.store, m.save))
	mux.Handle("doc.unlock", withSession(m.store, m.unlock))
}

func (m *saveModule) save(ctx context.Context, s *session.Session, p map[string]any) (map[string]any, error) {
	path, err := pathParam(p, "path")
	if err != nil {
		return nil, err
	}
	saved, err := s.Save(ctx, session.SaveOptions{
		Path:          path,
		Overwrite:     params.BoolOpt(p, "overwrite", false),
		ConfirmSigned: params.BoolOpt(p, "confirmSigned", false),
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"path": pathname.Text(saved.Path), "title": saved.Title, "savedRev": saved.SavedRev}, nil
}

func (m *saveModule) unlock(ctx context.Context, s *session.Session, p map[string]any) (map[string]any, error) {
	as := params.StringOpt(p, "as", "")
	if as != "copy" && as != "same" {
		return nil, codedError{"INVALID", `doc.unlock needs as: "copy" or "same"`}
	}
	path, err := pathParam(p, "path")
	if err != nil {
		return nil, err
	}
	unlocked, replaces, err := m.store.Unlock(ctx, s.ID, session.UnlockOptions{
		Copy:          as == "copy",
		Path:          path,
		ConfirmSigned: params.BoolOpt(p, "confirmSigned", false),
	})
	if err != nil {
		return nil, err
	}
	answer := unlocked.Document()
	if replaces != "" {
		answer["replaces"] = replaces
	}
	return answer, nil
}
