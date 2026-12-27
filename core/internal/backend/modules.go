package backend

import (
	"os"
	"syscall"

	"github.com/duxlabs-dev/dux-go/atomicfile"
	"github.com/duxlabs-dev/dux-go/ipc"

	"github.com/Conava/dux-pdf/core/internal/desktop"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/session"
	"github.com/Conava/dux-pdf/core/internal/settings"
)

type module interface {
	Routes(mux *ipc.Mux)
}

// subscribed replays the state a new client missed.
type subscribed interface {
	Subscribed(topics []string)
}

type closer interface {
	Close()
}

func (b *Backend) newModules() []module {
	desk := desktop.New(b.bus)
	config := settings.New()
	var texts *textModule
	left := newRecoveryModule(b.bus)
	b.recovery = left
	store := session.NewStore(session.Config{
		Engine:  b.engine,
		Desktop: desk,
		Publish: b.bus.Publish,
		Author:  config.Author,
		Dropped: func(src *engine.Source) { texts.text.ForgetSource(src) },
		Closed: func(docID string) {
			b.tiles.CloseDocument(docID)
			texts.CloseDocument(docID)
		},
		Recovery: left.dir,
		Unkept:   left.unkept,
	})
	left.store = store
	texts = newTextModule(b.engine, store, b.bus)
	desk.SetLocator(store.Locate)
	ui := &desktopModule{
		desk: desk,
		unsaved: func() []map[string]any {
			var documents []map[string]any
			for _, s := range store.Unsaved() {
				documents = append(documents, s.Document())
			}
			return documents
		},
		socket: b.SocketPath,
		file: func(path string) string {
			s := store.At(path)
			if s == nil {
				return ""
			}
			own := s.Snapshot()
			// A file that was rebuilt since is not the one in the window.
			if identity, err := atomicfile.Stat(path); err != nil || identity != own.Identity {
				return ""
			}
			return own.Path
		},
		forget:    store.DropKept,
		look:      store.LookAtFiles,
		terminate: func() { _ = syscall.Kill(os.Getpid(), syscall.SIGTERM) },
	}
	ui.takeOpenEnv()
	previews := newPreviewModule(b, desk)
	return []module{
		ui,
		previews, // ends before the engine does
		left,     // ends before the documents do
		newPrintModule(store, b.bus),
		newOriginalModule(store, b.bus),
		&documentsModule{store: store, lines: texts.text.Lines},
		texts,
		&editModule{store: store, text: texts.text},
		&saveModule{store: store, forget: func() { previews.forgetEverywhere(b.SocketPath()) }},
		&redactModule{store: store},
		&settingsModule{settings: config},
		&viewModule{tiles: b.tiles, pages: store},
	}
}
