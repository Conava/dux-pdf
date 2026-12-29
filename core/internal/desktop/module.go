package desktop

import (
	"os"
	"slices"
	"sync"
	"time"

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

	// Stat and Late are how a file on a drive that doesn't answer is given up on. Tests replace them before use.
	Stat func(path string) (os.FileInfo, error)
	// Late starts the time of one list, and is asked what ends the wait while left files haven't answered.
	Late     func() func(left int) <-chan time.Time
	statting map[string]*statCall
	answered map[string]statAnswer
	// Gather starts the time in which late answers are collected for one word to the UI.
	Gather          func() <-chan time.Time
	telling, closed bool
	// Sweep, when set, is called before the recent files are looked at, and what it returns with what was seen.
	Sweep func() func(seen map[string]os.FileInfo)
}

func New(bus *ipc.EventBus) *Module {
	return &Module{
		bus: bus, positions: positions{interval: writeInterval, write: writePrivate},
		Stat: os.Stat, statting: map[string]*statCall{}, answered: map[string]statAnswer{},
		Gather: func() <-chan time.Time { return time.After(statLimit) },
		Late: func() func(int) <-chan time.Time {
			late := time.After(statLimit)
			return func(int) <-chan time.Time { return late }
		},
	}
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

// RecentTopic says that the list of recent files, or what it shows of one, is no longer what was read.
const RecentTopic = "recent"

func (m *Module) RecentChanged() { m.bus.Publish(RecentTopic, map[string]any{}) }

func (m *Module) SetLocator(locate Locator) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.locate = locate
}

func (m *Module) SetPagePosition(docID, pageID string, y, zoom float64, fit string) bool {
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
	m.SetPosition(path, Position{Page: page, Y: y, Zoom: zoom, Fit: fit})
	m.RecentChanged()
	return true
}

func (m *Module) Close() {
	m.positions.close()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	if m.scheme != nil {
		m.scheme.Close()
	}
}
