package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/settings"
	"github.com/Conava/dux-pdf/core/internal/windows"
)

var openFlags struct{ newDocument bool }

// filePath resolves an argument here: the running app does not share our working directory.
func filePath(arg string) (string, error) {
	if !strings.HasPrefix(arg, "file://") {
		return filepath.Abs(arg)
	}
	path, err := pathname.FromAddress(arg)
	if err != nil {
		return "", fmt.Errorf("not a local file: %s", arg)
	}
	return path, nil
}

// filePaths returns the paths as text, because they are sent as JSON.
func filePaths(args []string) ([]string, error) {
	paths := make([]string, 0, len(args))
	for _, arg := range args {
		path, err := filePath(arg)
		if err != nil {
			return nil, err
		}
		paths = append(paths, pathname.Text(path))
	}
	return paths, nil
}

func openFiles(args []string) error {
	paths, err := filePaths(args)
	if err != nil {
		return err
	}
	if len(paths) == 0 && !openFlags.newDocument {
		return reach("ui.show", nil, nil)
	}
	var silent []string
	if len(paths) > 0 {
		paths, silent = windows.Reveal(paths, windows.Sockets())
	}
	if len(paths) == 0 && !openFlags.newDocument {
		return nil
	}
	if settings.New().OpenIn() == settings.Tab {
		return reach("ui.open", map[string]any{"paths": paths, "new": openFlags.newDocument}, silent)
	}
	for _, path := range paths {
		if err := startWith(map[string]any{"paths": []string{path}}); err != nil {
			return err
		}
	}
	if openFlags.newDocument {
		return startWith(map[string]any{"new": true})
	}
	return nil
}
