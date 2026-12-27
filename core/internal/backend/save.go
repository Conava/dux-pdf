package backend

import (
	"context"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/duxlabs-dev/dux-go/ipc/params"

	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/session"
)

type saveModule struct {
	store *session.Store
	// forget drops the previews of a file.
	forget func(path string)
}

func (m *saveModule) Routes(mux *ipc.Mux) {
	mux.Handle("doc.save", withSession(m.store, m.save))
	mux.Handle("doc.unlock", withSession(m.store, m.unlock))
	mux.Handle("doc.reload", withSession(m.store, m.reload))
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
	if saved.Redacted != nil {
		m.forget(saved.Path)
		answer := saved.Redacted.Document()
		answer["redacted"], answer["replaces"] = true, s.ID
		return answer, nil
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

func (m *saveModule) reload(ctx context.Context, s *session.Session, p map[string]any) (map[string]any, error) {
	base, err := params.Int(p, "baseRev")
	if err != nil {
		return nil, codedError{"INVALID", err.Error()}
	}
	reloaded, err := m.store.Reload(ctx, s.ID, base, session.ReloadOptions{
		Discard: params.BoolOpt(p, "discard", false), Repair: params.BoolOpt(p, "repair", false),
	})
	if err != nil {
		return nil, err
	}
	answer := reloaded.Document()
	answer["replaces"] = s.ID
	return answer, nil
}
