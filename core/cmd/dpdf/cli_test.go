package main

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/settings"
)

func TestFileArgumentsBecomeAbsolutePaths(t *testing.T) {
	d := newDesk(t, settings.Tab)
	dir := t.TempDir()
	t.Chdir(dir)
	cases := []struct{ name, arg, path string }{
		{"relative path", "sub/a.pdf", filepath.Join(dir, "sub/a.pdf")},
		{"absolute path", "/d/a.pdf", "/d/a.pdf"},
		{"a missing file is for the app to report", "nope.pdf", filepath.Join(dir, "nope.pdf")},
		{"escaped file URI", "file:///d/my%20b%C3%BCcher/%C3%A4.pdf", "/d/my bücher/ä.pdf"},
		{"unescaped file URI", "file:///d/my bücher/ü.pdf", "/d/my bücher/ü.pdf"},
		{"localhost file URI", "file://localhost/d/a%23b.pdf", "/d/a#b.pdf"},
		{"a percent sign in a path stays", "100%20.pdf", filepath.Join(dir, "100%20.pdf")},
	}
	var args []string
	for _, tc := range cases {
		args = append(args, tc.arg)
	}

	_, err := run(t, args...)
	require.NoError(t, err)

	paths := d.requests(d.window(1))()["paths"].([]any)
	require.Len(t, paths, len(cases))
	for i, tc := range cases {
		assert.Equal(t, tc.path, paths[i], tc.name)
	}
	_, err = run(t, "file://server/a.pdf")
	assert.ErrorContains(t, err, "file://server/a.pdf", "a file URI of another host is refused")
}

func TestCommandsWinOverFileNamesAndTheHelpNamesThem(t *testing.T) {
	found, rest, err := rootCmd.Find([]string{"version"})
	require.NoError(t, err)
	assert.Equal(t, "version", found.Name())
	assert.Empty(t, rest)

	found, rest, err = rootCmd.Find([]string{"a.pdf"})
	require.NoError(t, err)
	assert.Equal(t, rootCmd, found)
	assert.Equal(t, []string{"a.pdf"}, rest)
	assert.NoError(t, rootCmd.ValidateArgs(rest))

	rootCmd.InitDefaultHelpCmd()
	rootCmd.InitDefaultCompletionCmd()
	for _, cmd := range rootCmd.Commands() {
		if !cmd.Hidden {
			assert.Regexp(t, `\([^)]*\b`+cmd.Name()+`\b[^)]*\)`, rootCmd.Long)
		}
	}
}
