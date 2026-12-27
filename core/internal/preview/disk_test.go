package preview

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

type plainEngine struct {
	*fakeEngine
	info func() (engine.DocInfo, error)
}

type plainPage struct {
	onePage
	info func() (engine.DocInfo, error)
}

func (p plainPage) Info() (engine.DocInfo, error) { return p.info() }

func (e plainEngine) With(ctx context.Context, s *engine.Source, p engine.Priority, fn func(engine.Doc) error) error {
	return e.fakeEngine.With(ctx, s, p, func(engine.Doc) error { return fn(plainPage{info: e.info}) })
}

type stored struct {
	t       *testing.T
	e       plainEngine
	folder  string
	path    string
	maker   *Maker
	results <-chan Result
	disk    *Disk
	seq     int
}

// onDisk has one file that counts as recent, and a maker that stores its previews.
func onDisk(t *testing.T) *stored {
	t.Helper()
	s := &stored{t: t, folder: filepath.Join(t.TempDir(), "previews"), path: file(t, "a.pdf", pdftest.Text(1)).Path}
	s.e = plainEngine{&fakeEngine{}, func() (engine.DocInfo, error) { return engine.DocInfo{}, nil }}
	s.restart()
	return s
}

func (s *stored) restart() {
	s.disk = NewDisk(s.folder, func() []string { return []string{s.path} })
	results := make(chan Result, 16)
	s.results, s.seq = results, 0
	s.maker = New(Config{
		Engine: s.e, Cache: NewFolderCache(s.t.TempDir(), 1<<24), Disk: s.disk,
		ReadPage: func(string) int { return 0 },
		Learned:  func(string, os.FileInfo, Facts) {},
		Publish:  func(r Result) { results <- r },
	})
	s.t.Cleanup(s.maker.Close)
}

func (s *stored) preview(height int) Result {
	s.t.Helper()
	s.seq++
	s.maker.Set(s.seq, height, []Want{{Path: s.path}})
	r := await.Next(s.t, s.results, "the preview")
	require.Empty(s.t, r.Error)
	return r
}

func (s *stored) names() []string {
	s.t.Helper()
	entries, err := os.ReadDir(s.folder)
	if !errors.Is(err, os.ErrNotExist) {
		require.NoError(s.t, err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, filepath.Join(s.folder, e.Name()))
	}
	return names
}

func (s *stored) identity() string {
	s.t.Helper()
	info, err := os.Stat(s.path)
	require.NoError(s.t, err)
	return Identity(info)
}

func TestAStoredPictureIsMadeAgainOnlyWhenItIsTooSmall(t *testing.T) {
	s := onDisk(t)
	s.preview(100)

	s.restart()
	assert.Equal(t, 100, s.preview(80).H, "a larger one does")
	assert.EqualValues(t, 1, s.e.calls.Load())

	s.restart()
	assert.Equal(t, 200, s.preview(200).H)
	assert.EqualValues(t, 2, s.e.calls.Load())
	assert.Len(t, s.names(), 1, "one per file")
}

func TestNothingIsStoredWhenItCannotBeToldWhetherTheFileIsEncrypted(t *testing.T) {
	s := onDisk(t)
	s.e.info = func() (engine.DocInfo, error) { return engine.DocInfo{}, errors.New("no answer") }
	s.restart()

	s.preview(100)

	assert.Empty(t, s.names())
}

func TestAPictureOfAFileThatChangedWhileItWasDrawnIsNotStored(t *testing.T) {
	s := onDisk(t)
	s.e.draw = func(int32) error { return os.WriteFile(s.path, pdftest.Text(2), 0o600) }
	s.restart()

	s.preview(100)

	assert.Empty(t, s.names())
}

// Also before the list is read again, which would delete it.
func TestAStoredPictureOfAChangedFileIsNotShown(t *testing.T) {
	s := onDisk(t)
	s.preview(100)
	require.NoError(t, os.WriteFile(s.path, pdftest.Text(2), 0o600))
	s.restart()

	s.preview(100)

	assert.EqualValues(t, 2, s.e.calls.Load())
}

func TestADamagedStoredPictureIsDrawnAgain(t *testing.T) {
	for name, damage := range map[string]func(t *testing.T, file string){
		"cut off": func(t *testing.T, file string) { require.NoError(t, os.Truncate(file, 40)) },
		"huge":    func(t *testing.T, file string) { require.NoError(t, os.Truncate(file, 1<<33)) },
		"another format": func(t *testing.T, file string) {
			require.NoError(t, os.WriteFile(file, []byte("\x89PNG\r\n\x1a\n"), 0o600))
		},
		"a size it can't have": func(t *testing.T, file string) {
			data, err := os.ReadFile(file)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(file, []byte(strings.Replace(string(data), "100 100", "-100 -100", 1)), 0o600))
		},
		"a link": func(t *testing.T, file string) {
			require.NoError(t, os.Rename(file, file+".elsewhere"))
			require.NoError(t, os.Symlink(file+".elsewhere", file))
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := onDisk(t)
			s.preview(100)
			damage(t, s.names()[0])
			s.restart()

			s.preview(100)

			assert.EqualValues(t, 2, s.e.calls.Load())
		})
	}
}

func TestAFolderThatCannotBeWrittenOnlyMeansThePreviewIsDrawn(t *testing.T) {
	s := onDisk(t)
	require.NoError(t, os.WriteFile(s.folder, nil, 0o600))

	assert.NotEmpty(t, s.preview(100).File)
}

func TestTheStoredPicturesStayWithinTheirLimits(t *testing.T) {
	for name, limit := range map[string]func(d *Disk){
		"number": func(d *Disk) { d.files = 2 },
		"size":   func(d *Disk) { d.bytes = 700 },
	} {
		t.Run(name, func(t *testing.T) {
			folder, paths := filepath.Join(t.TempDir(), "previews"), []string{}
			d := NewDisk(folder, func() []string { return paths })
			limit(d)
			for _, n := range []string{"a", "b", "c"} {
				path := file(t, n+".pdf", []byte(n)).Path
				paths = append(paths, path)
				info, err := os.Stat(path)
				require.NoError(t, err)
				d.Store(path, false, Identity(info), Stored{Box: 10, W: 10, H: 10, PPM: append([]byte("P6\n10 10\n255\n"), make([]byte, 300)...)})
			}

			entries, err := os.ReadDir(folder)
			require.NoError(t, err)
			require.NotEmpty(t, entries)
			assert.LessOrEqual(t, len(entries), 2)
			assert.FileExists(t, d.file(paths[2], false), "the newest one stays")
		})
	}
}

func TestASweepKeepsWhatWasStoredAfterTheFilesWereLookedAt(t *testing.T) {
	s := onDisk(t)
	s.preview(100)
	old, err := os.Stat(s.path)
	require.NoError(t, err)

	swept := s.disk.Sweep()
	// Another window stores a picture of the new file before the look at the old one is used.
	require.NoError(t, os.WriteFile(s.path, pdftest.Text(2), 0o600))
	s.disk.Store(s.path, false, s.identity(), Stored{Box: 1, W: 1, H: 1, PPM: []byte("P6\n1 1\n255\nabc")})
	swept(map[string]os.FileInfo{s.path: old})

	assert.Len(t, s.names(), 1)
}

func TestASweepRemovesWhatAWriteLeftBehindAndKeepsWhatFits(t *testing.T) {
	s := onDisk(t)
	s.preview(100)
	left := filepath.Join(s.folder, "."+filepath.Base(s.names()[0])+".123.tmp")
	require.NoError(t, os.WriteFile(left, []byte("half a picture"), 0o600))
	info, err := os.Stat(s.path)
	require.NoError(t, err)

	s.disk.Sweep()(map[string]os.FileInfo{s.path: info})

	assert.NoFileExists(t, left)
	assert.Len(t, s.names(), 1)

	// A file that didn't answer in time keeps its picture, which is checked before it is used.
	s.disk.Sweep()(nil)
	assert.Len(t, s.names(), 1)
}
