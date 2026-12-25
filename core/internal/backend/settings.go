package backend

import (
	"context"

	"github.com/duxlabs-dev/dux-go/ipc"

	"github.com/Conava/dux-pdf/core/internal/settings"
)

type settingsModule struct{ settings *settings.Store }

func (m *settingsModule) Routes(mux *ipc.Mux) {
	mux.Handle("settings.get", m.get)
	mux.Handle("settings.set", m.set)
}

func (m *settingsModule) get(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	answer := m.settings.All()
	answer["authorDefault"] = m.settings.AuthorDefault
	respond(w, req, answer)
}

func (m *settingsModule) set(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, sub *ipc.Subscriber) {
	if err := m.settings.Set(req.Params); err != nil {
		respondError(w, req, err)
		return
	}
	m.get(ctx, w, req, sub)
}
