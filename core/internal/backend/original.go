package backend

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/duxlabs-dev/dux-go/ipc/params"
	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/desktop"
	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/session"
)

const (
	originalTopic = "original"
	// for one that is being put back when the app ends. After that it is like a crash, and the next start tells it.
	originalPatience = 10 * time.Second
)

// originalModule tells where the originals are of files whose saving a crash cut off, and puts them back.
type originalModule struct {
	store  *session.Store
	bus    *ipc.EventBus
	search sync.Once
	ended  context.Context
	end    context.CancelFunc

	mu     sync.Mutex
	untold []untold // until the interface says that the user has read it
	// by id, until the interface says that it has shown the replaced version
	replaced map[string]*session.Original
	taken    sync.WaitGroup // out of untold, to be told or put back
}

// untold also has why it couldn't be put back, if that was tried.
type untold struct {
	*session.Original
	code    string
	damaged bool // the file, by the try
}

func newOriginalModule(store *session.Store, bus *ipc.EventBus) *originalModule {
	m := &originalModule{store: store, bus: bus, replaced: map[string]*session.Original{}}
	m.ended, m.end = context.WithCancel(context.Background())
	return m
}

func (m *originalModule) Routes(mux *ipc.Mux) {
	mux.Handle("original.told", m.told)
	mux.Handle("original.restore", m.restore)
	mux.Handle("original.show", m.show)
}

func (m *originalModule) Subscribed(topics []string) {
	if !slices.Contains(topics, originalTopic) {
		return
	}
	m.search.Do(func() {
		go session.FindOriginals(m.ended, func(original *session.Original) { m.found(untold{Original: original}) })
	})
	m.mu.Lock()
	all := slices.Clone(m.untold)
	m.mu.Unlock()
	for _, original := range all {
		m.tell(original)
	}
}

func (m *originalModule) found(original untold) {
	m.mu.Lock()
	ended := m.ended.Err() != nil
	if !ended {
		m.untold = append(m.untold, original)
	}
	m.mu.Unlock()
	if ended {
		original.Release()
		return
	}
	m.tell(original)
}

func (m *originalModule) tell(original untold) {
	event := map[string]any{"id": original.ID, "path": pathname.Text(original.Path), "kept": pathname.Text(original.Kept)}
	if len(original.Later) > 0 {
		later := make([]string, len(original.Later))
		for i, path := range original.Later {
			later[i] = pathname.Text(path)
		}
		event["later"] = later
	}
	if original.code != "" {
		event["code"], event["damaged"] = original.code, original.damaged
	}
	m.bus.Publish(originalTopic, event)
}

// take needs a call of taken.Done, unless it fails.
func (m *originalModule) take(req ipc.Request) (*session.Original, error) {
	id := params.StringOpt(req.Params, "id", "")
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.untold, func(o untold) bool { return o.ID == id })
	if i < 0 {
		return nil, codedError{"NOTFOUND", "no such original"}
	}
	original := m.untold[i].Original
	m.untold = slices.Delete(m.untold, i, i+1)
	m.taken.Add(1)
	return original, nil
}

func (m *originalModule) told(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	id := params.StringOpt(req.Params, "id", "")
	m.mu.Lock()
	restored := m.replaced[id]
	delete(m.replaced, id)
	m.mu.Unlock()
	if restored != nil {
		restored.ToldReplaced()
		answer(w, req, nil, nil)
		return
	}
	original, err := m.take(req)
	if err == nil {
		original.Told()
		m.taken.Done()
	}
	answer(w, req, nil, err)
}

// restore goes on when the interface is gone. After a failure the original is told again, with the reason and before the
// answer: the user may have closed the message meanwhile.
func (m *originalModule) restore(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	original, err := m.take(req)
	var fields map[string]any
	if err == nil {
		if err = m.store.Restore(m.ended, original); err != nil {
			var failed *session.Error
			m.found(untold{original, errorCode(err), errors.As(err, &failed) && failed.Kept != ""})
		} else if original.Replaced != "" {
			fields = map[string]any{"replaced": pathname.Text(original.Replaced)}
			m.mu.Lock()
			m.replaced[original.ID] = original
			m.mu.Unlock()
		}
		m.taken.Done()
	}
	answer(w, req, fields, err)
}

func (m *originalModule) show(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	path, err := pathParam(req.Params, "path")
	if err == nil {
		err = session.CheckKept(path)
	}
	if err == nil {
		err = desktop.ShowFile(ctx, path)
	}
	answer(w, req, nil, err)
}

// Close leaves what the user hasn't read for the next start.
func (m *originalModule) Close() {
	m.end()
	m.mu.Lock()
	for _, original := range m.untold {
		original.Release()
	}
	m.untold = nil
	m.mu.Unlock()

	ended := make(chan struct{})
	go func() {
		defer close(ended)
		m.taken.Wait()
	}()
	select {
	case <-ended:
	case <-time.After(originalPatience):
		log.Warnf("an original is still being put back")
	}
}
