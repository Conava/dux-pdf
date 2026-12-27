package backend

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

// privateFolders gives the app folders of its own that last over a restart.
func privateFolders(t *testing.T) {
	t.Helper()
	for _, name := range []string{"CACHE", "CONFIG", "DATA", "STATE"} {
		t.Setenv("XDG_"+name+"_HOME", t.TempDir())
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	require.NoError(t, pdftest.LinkCompiled(os.Getenv("XDG_CACHE_HOME"), filepath.Join(sharedCache, "compiled")))
}

func startAgain(t *testing.T) *Backend {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", pdftest.SocketDir(t))
	b, err := Start(context.Background(), "dpdf", "test")
	require.NoError(t, err)
	t.Cleanup(b.Close)
	previewsOf(t, b).maker.GiveUp = func(string) <-chan time.Time { return nil }
	previewsOf(t, b).desk.Late = patient
	return b
}

func stored(t *testing.T) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(filepath.Join(os.Getenv("XDG_CACHE_HOME"), "dpdf", "previews"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			found = append(found, path)
		}
		return nil
	})
	require.NoError(t, err)
	return found
}

// shown asks for the preview of a file and gives the picture that the window gets.
func shown(t *testing.T, b *Backend, made <-chan map[string]any, seq int, path string) []byte {
	t.Helper()
	wants(t, b, seq, first(path))
	event := await.Next(t, made, "the preview")
	require.Nil(t, event["error"])
	picture, err := os.ReadFile(event["file"].(string))
	require.NoError(t, err)
	return picture
}

// kept starts the app with one recent file whose preview is stored.
func kept(t *testing.T) (b *Backend, path string, made <-chan map[string]any) {
	t.Helper()
	privateFolders(t)
	b = startAgain(t)
	path = writeFixture(t, "report.pdf", pdftest.Text(1))
	previewsOf(t, b).desk.RecentAdd(path)
	made = events(t, b, "previews")
	shown(t, b, made, 1, path)
	require.Len(t, stored(t), 1)
	return b, path, made
}

func TestAStoredPreviewIsPrivateAndShownAgainAfterARestart(t *testing.T) {
	b, path, _ := kept(t)
	file := stored(t)[0]

	assert.NotContains(t, filepath.Base(file), "report")
	info, err := os.Stat(file)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	folder, err := os.Stat(filepath.Dir(file))
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o700), folder.Mode().Perm())
	beside, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, beside, 1, "nothing next to the PDF")

	// A mark in the last pixel shows that the picture comes from the disk and isn't drawn anew.
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	copy(data[len(data)-3:], []byte{1, 2, 3})
	require.NoError(t, os.WriteFile(file, data, 0o600))
	b.Close()
	b = startAgain(t)

	picture := shown(t, b, events(t, b, "previews"), 1, path)

	assert.True(t, bytes.HasSuffix(picture, []byte{1, 2, 3}))
}

func TestNoPreviewOfAProtectedFileIsStored(t *testing.T) {
	privateFolders(t)
	b := startAgain(t)
	made := events(t, b, "previews")
	// One asks for a password, one is only restricted by its owner and opens without.
	locked := writeFixture(t, "locked.pdf", pdftest.Password())
	restricted := writeFixture(t, "restricted.pdf", pdftest.Locked())
	ok(t, b, "doc.open", map[string]any{"path": locked, "password": pdftest.UserPassword})
	previewsOf(t, b).desk.RecentAdd(locked)
	previewsOf(t, b).desk.RecentAdd(restricted)

	wants(t, b, 1, first(locked))
	assert.Equal(t, "PASSWORD", await.Next(t, made, "the refusal")["error"])
	assert.NotEmpty(t, shown(t, b, made, 2, restricted), "shown, but not kept")

	assert.Empty(t, stored(t))
}

func TestOnlyRecentFilesHaveAStoredPreview(t *testing.T) {
	privateFolders(t)
	b := startAgain(t)
	path := writeFixture(t, "other.pdf", pdftest.Text(1))

	shown(t, b, events(t, b, "previews"), 1, path)

	assert.Empty(t, stored(t))
}

func TestRemovingARecentFileDeletesItsStoredPreview(t *testing.T) {
	b, path, _ := kept(t)

	ok(t, b, "recent.remove", map[string]any{"path": path})

	assert.Empty(t, stored(t))
}

func TestAPreviewGoesWhenTheListNoLongerFitsIt(t *testing.T) {
	list := func() string { return filepath.Join(os.Getenv("XDG_DATA_HOME"), "recently-used.xbel") }
	for name, change := range map[string]func(t *testing.T, path string){
		"another app cleared the list": func(t *testing.T, _ string) { require.NoError(t, os.Remove(list())) },
		"the list is damaged": func(t *testing.T, _ string) {
			require.NoError(t, os.WriteFile(list(), []byte("<xbel"), 0o600))
		},
		"the file was rewritten": func(t *testing.T, path string) {
			require.NoError(t, os.WriteFile(path, pdftest.Text(2), 0o600))
		},
		"the file was deleted": func(t *testing.T, path string) { require.NoError(t, os.Remove(path)) },
	} {
		t.Run(name, func(t *testing.T) {
			b, path, _ := kept(t)
			b.Close()
			change(t, path)
			b = startAgain(t)

			_, _ = previewsOf(t, b).desk.Recent()

			assert.Empty(t, stored(t))
		})
	}
}

func TestAFileThatNewerOnesPushOffTheListLosesItsStoredPreview(t *testing.T) {
	b, _, _ := kept(t)
	folder := t.TempDir()

	for i := range 100 {
		previewsOf(t, b).desk.RecentAdd(filepath.Join(folder, fmt.Sprintf("%d.pdf", i)))
	}

	assert.Empty(t, stored(t))
}

func TestRedactingAFileLeavesNoStoredPicture(t *testing.T) {
	privateFolders(t)
	b := startAgain(t)
	path := writeFixture(t, "report.pdf", pdftest.PlainSecrets(""))
	link := filepath.Join(t.TempDir(), "link.pdf")
	require.NoError(t, os.Symlink(path, link))
	previewsOf(t, b).desk.RecentAdd(link)
	shown(t, b, events(t, b, "previews"), 1, link)
	require.Len(t, stored(t), 1)

	saveRedacted(t, b, path)

	assert.Empty(t, stored(t))
}

// The window that changed the file has cleared the folder. What is in it by now is of files as they are.
func TestAWindowToldToForgetKeepsWhatIsStored(t *testing.T) {
	b, _, _ := kept(t)

	ok(t, b, "preview.forget", nil)

	assert.Len(t, stored(t), 1)
}
