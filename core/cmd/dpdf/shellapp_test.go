package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestADevelopmentBuildFindsItsUIByItself(t *testing.T) {
	t.Setenv(envPrefix+"_SHELL_DIR", "")
	dir, usual := t.TempDir(), sourceUI
	t.Cleanup(func() { sourceUI = usual })
	require.NoError(t, os.WriteFile(filepath.Join(dir, "shell.qml"), nil, 0o600))

	sourceUI = dir
	require.NoError(t, shellApp.ResolveConfig(nil, nil), "no window runs, and nothing else names a folder")
	assert.Equal(t, dir, shellApp.ConfigPath())

	sourceUI = filepath.Join(dir, "moved")
	assert.ErrorContains(t, shellApp.ResolveConfig(nil, nil), "no embedded UI")
}
