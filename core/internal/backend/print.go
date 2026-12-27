package backend

import (
	"context"
	"sync"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/duxlabs-dev/dux-go/ipc/params"

	"github.com/Conava/dux-pdf/core/internal/session"
)

type printModule struct {
	store *session.Store
	bus   *ipc.EventBus
	// stopped is done when the window closes, which closes the dialogs that are open.
	stopped context.Context
	stop    context.CancelFunc

	mu      sync.Mutex
	running sync.WaitGroup
}

func newPrintModule(store *session.Store, bus *ipc.EventBus) *printModule {
	m := &printModule{store: store, bus: bus}
	m.stopped, m.stop = context.WithCancel(context.Background())
	return m
}

func (m *printModule) Routes(mux *ipc.Mux) {
	mux.Handle("doc.print", withSession(m.store, m.print))
}

func (m *printModule) print(ctx context.Context, s *session.Session, p map[string]any) (map[string]any, error) {
	m.mu.Lock()
	if m.stopped.Err() != nil {
		m.mu.Unlock()
		return nil, errLeaving
	}
	m.running.Add(1)
	m.mu.Unlock()
	defer m.running.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(m.stopped, cancel)()

	err := s.Print(ctx, params.StringOpt(p, "title", ""), params.StringOpt(p, "page", ""), func() {
		m.bus.Publish("print", map[string]any{"docId": s.ID, "state": "preparing"})
	})
	return nil, err
}

// Close waits until the portal has been told, since the process may end right after.
func (m *printModule) Close() {
	m.mu.Lock()
	m.stop()
	m.mu.Unlock()
	m.running.Wait()
}
