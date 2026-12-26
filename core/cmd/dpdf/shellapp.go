package main

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/shellapp"

	"github.com/Conava/dux-pdf/core/internal/appname"
	"github.com/Conava/dux-pdf/core/internal/backend"
	"github.com/Conava/dux-pdf/core/internal/qtruntimeembed"
	"github.com/Conava/dux-pdf/core/internal/shellembed"
)

const (
	appID     = appname.Name
	envPrefix = "DPDF"
	desktopID = "io.github.conava.DuxPdf"
)

var shellApp = shellapp.New(shellapp.Config{
	ID:         appID,
	EnvPrefix:  envPrefix,
	QSAppID:    desktopID,
	Version:    Version,
	Embedded:   ui(),
	QtRuntime:  qtruntimeembed.Locator,
	Boot:       bootBackend,
	ShowMethod: "ui.show",
	OnUIExit:   closeBackend,
})

// Set by `make dev`.
var sourceUI string

func ui() shellapp.Embedded {
	if shellembed.UI.Available() {
		return shellembed.UI
	}
	return fromSource{}
}

type fromSource struct{}

func (fromSource) Available() bool {
	_, err := os.Stat(filepath.Join(sourceUI, "shell.qml"))
	return sourceUI != "" && err == nil
}

func (fromSource) Extract(string) (string, error) { return filepath.Clean(sourceUI), nil }

func (fromSource) Prune(string, string) {}

var running atomic.Pointer[backend.Backend]

func bootBackend(ctx context.Context) (shellapp.Backend, error) {
	b, err := backend.Start(ctx, appID, Version)
	if err != nil {
		return nil, err
	}
	running.Store(b)
	return b, nil
}

// dux-go leaves through os.Exit when the window closes, so its deferred Close never runs.
func closeBackend(int, time.Duration, string) {
	if b := running.Load(); b != nil {
		b.UIExited()
	}
}
