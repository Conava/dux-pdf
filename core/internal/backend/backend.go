package backend

import (
	"context"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/duxlabs-dev/dux-go/log"
	"github.com/duxlabs-dev/dux-go/paths"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/tiles"
)

const APIVersion = 1

// The UI expects an answer to every request it has in flight, so a line past this size ends the connection.
const maxLineSize = 16 << 20

type Backend struct {
	version string
	bus     *ipc.EventBus
	server  *ipc.Server
	done    chan error
	engine  engine.Engine
	tiles   *tiles.Store
	// tileFolder holds the pictures of pages and the previews, and goes with the app.
	tileFolder string
	modules    []module
	recovery   *recoveryModule
	close      sync.Once
}

func Start(ctx context.Context, appID, version string) (*Backend, error) {
	// Nearly all memory is pixels and PDFium's own, which cost nothing to scan. Collecting it earlier takes a
	// sixth off the total and no measurable CPU time.
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(25)
	}
	b := &Backend{
		version: version,
		bus:     ipc.NewEventBus(),
		done:    make(chan error, 1),
	}
	if err := b.startEngine(paths.New(appID)); err != nil {
		return nil, err
	}
	b.modules = b.newModules()

	b.server = ipc.NewServer(ipc.Config{
		AppName:                appID,
		APIVersion:             APIVersion,
		Capabilities:           []string{"subscribe", "ui", "doc", "view", "tiles", "previews"},
		MaxLineSize:            maxLineSize,
		DefaultSubscribeTopics: []string{ipc.PendingTopic},
		Bus:                    b.bus,
		OnSubscribe:            b.replayState,
	}, b.routes().ServeIPC)

	if err := b.server.Listen(); err != nil {
		b.Close()
		return nil, err
	}
	go func() { b.done <- b.server.Serve(ctx) }()
	return b, nil
}

func (b *Backend) startEngine(app paths.App) error {
	cache, err := app.CacheDir()
	if err != nil {
		return err
	}
	dir, err := tiles.OpenDir(app.SocketDir())
	if err != nil {
		return err
	}
	b.tileFolder = dir.Path()
	b.engine = engine.New(filepath.Join(cache, "engine"))
	b.tiles = tiles.NewStore(dir, b.engine, func(docID string, pictures []tiles.Picture) {
		b.bus.Publish("tiles", map[string]any{"docId": docID, "images": pictures})
	})
	return nil
}

func (b *Backend) SocketPath() string { return b.server.SocketPath() }

func (b *Backend) Done() <-chan error { return b.done }

// Close is for a plain end. Only the first of Close and UIExited does something.
func (b *Backend) Close() { b.close.Do(b.shutdown) }

// UIExited closes after the interface ended by itself. A document brought back a moment ago may have been the cause.
func (b *Backend) UIExited() {
	b.close.Do(func() {
		b.recovery.blamed = true
		b.shutdown()
	})
}

func (b *Backend) shutdown() {
	b.server.Close()
	for _, m := range b.modules {
		if c, ok := m.(closer); ok {
			c.Close()
		}
	}
	if err := b.engine.Close(); err != nil {
		log.Warnf("close engine: %v", err)
	}
	if err := b.tiles.Close(); err != nil {
		log.Warnf("remove tile folder: %v", err)
	}
}

func (b *Backend) replayState(topics []string, _ *ipc.Subscriber) {
	for _, m := range b.modules {
		if s, ok := m.(subscribed); ok {
			s.Subscribed(topics)
		}
	}
}
