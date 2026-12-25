package typeset

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFontFSShowsOnlyTheFontFoldersAndIsReadOnly(t *testing.T) {
	base := t.TempDir()
	fonts := filepath.Join(base, "share", "fonts")
	require.NoError(t, os.MkdirAll(filepath.Join(fonts, "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(fonts, "sub", "a.ttf"), []byte("font"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(base, "share", "secret"), []byte("secret"), 0o644))
	require.NoError(t, os.Symlink("sub/a.ttf", filepath.Join(fonts, "inside.ttf")))
	require.NoError(t, os.Symlink("../secret", filepath.Join(fonts, "relative.ttf")))
	require.NoError(t, os.Symlink("/etc/passwd", filepath.Join(fonts, "absolute.ttf")))
	require.NoError(t, os.Symlink("..", filepath.Join(fonts, "up")))
	require.NoError(t, syscall.Mkfifo(filepath.Join(fonts, "pipe.ttf"), 0o644))
	root := strings.TrimPrefix(fonts, "/")
	share := strings.TrimPrefix(filepath.Dir(fonts), "/")
	fsys := FontFS(root, "no/such/folder")

	for _, name := range []string{root + "/sub/a.ttf", root + "/inside.ttf"} {
		data, err := fs.ReadFile(fsys, name)
		require.NoError(t, err, name)
		assert.Equal(t, "font", string(data))
	}
	for _, name := range []string{
		share + "/secret", "etc/passwd", "etc", root + "/relative.ttf", root + "/absolute.ttf", root + "/up",
		root + "/up/secret", root + "/../secret", "/" + root, root + "/pipe.ttf", root + "/missing.ttf", "no/such/folder",
	} {
		_, err := fsys.Open(name)
		assert.Error(t, err, name)
	}

	// PDFium's scan reads "." and ".." on its way, so every folder above a font folder has to answer.
	for dir := share; ; dir = filepath.Dir(dir) {
		entries, err := fs.ReadDir(fsys, dir)
		require.NoError(t, err, dir)
		assert.Empty(t, entries, dir)
		if dir == "." {
			break
		}
	}
	entries, err := fs.ReadDir(fsys, root)
	require.NoError(t, err)
	assert.Len(t, entries, 6)

	file, err := fsys.Open(root + "/sub/a.ttf")
	require.NoError(t, err)
	defer file.Close()
	_, writable := file.(io.Writer)
	assert.False(t, writable)
}
