package desktop

import (
	"slices"
	"sync"

	"github.com/duxlabs-dev/dux-go/colorscheme"
	"github.com/duxlabs-dev/dux-go/ipc"
)

type Locator func(docID, pageID string) (path string, page int, ok bool)

type Module struct {
	bus       *ipc.EventBus
	pending   ipc.PendingOpen
	positions positions

	mu     sync.Mutex
	scheme *colorscheme.Watcher
	locate Locator
}

func New(bus *ipc.EventBus) *Module {
	return &Module{bus: bus, positions: positions{interval: writeInterval, write: writePrivate}}
}

func (m *Module) UI(payload map[string]any) { m.pending.Deliver(m.bus, payload) }

func (m *Module) Subscribed(topics []string) {
	if slices.Contains(topics, ipc.PendingTopic) {
		m.pending.Flush(m.bus)
	}
	if !slices.Contains(topics, colorscheme.Topic) {
		return
	}
	m.mu.Lock()
	watcher := m.scheme
	if watcher == nil {
		// The watcher reports the first answer itself.
		m.scheme = colorscheme.New(m.publishScheme)
	}
	m.mu.Unlock()
	if watcher == nil {
		return
	}
	// Publishing can wait on a slow client, so it happens outside the lock.
	if state := watcher.State(); state.Available {
		m.publishScheme(state)
	}
}

func (m *Module) publishScheme(state colorscheme.State) {
	m.bus.Publish(colorscheme.Topic, map[string]any{"scheme": state.Name()})
}

func (m *Module) SetLocator(locate Locator) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.locate = locate
}

func (m *Module) SetPagePosition(docID, pageID string, y, zoom float64) bool {
	m.mu.Lock()
	locate := m.locate
	m.mu.Unlock()
	if locate == nil {
		return false
	}
	path, page, ok := locate(docID, pageID)
	if !ok || path == "" {
		return false
	}
	m.SetPosition(path, Position{Page: page, Y: y, Zoom: zoom})
	return true
}

func (m *Module) Close() {
	m.positions.flush()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.scheme != nil {
		m.scheme.Close()
	}
}
