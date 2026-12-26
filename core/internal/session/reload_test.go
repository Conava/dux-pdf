package session

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-go/atomicfile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/watch"
)

// watching comes before the store, so nothing looks at files any more when it ends.
func watching(t *testing.T, add func(*watch.Watcher, func(), ...string) (func(), error)) {
	t.Helper()
	before := addWatch
	addWatch = add
	t.Cleanup(func() { addWatch = before })
}

func watchedStore(t *testing.T) (*Store, *events) {
	t.Helper()
	watching(t, (*watch.Watcher).Add)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	return testStore(t)
}

// settled waits until nothing is left to be noticed of what happened to the file so far.
func settled(t *testing.T, s *Session) {
	t.Helper()
	require.Eventually(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.lookout.watched != nil && s.lookout.watched.stop != nil
	}, time.Minute, time.Millisecond)
	time.Sleep(watch.Quiet * 2)
	require.Eventually(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.lookout.looking == nil
	}, time.Minute, time.Millisecond)
}

func (e *events) told(s *Session) (count int) {
	for _, event := range e.all() {
		if event["topic"] == "disk" && event["docId"] == s.ID {
			count++
		}
	}
	return count
}

func toldTimes(t *testing.T, sent *events, s *Session, count int) {
	t.Helper()
	require.Eventually(t, func() bool { return sent.told(s) >= count }, time.Minute, time.Millisecond, "no event")
	settled(t, s)
	require.Equal(t, count, sent.told(s))
}

func pageCount(s *Session) int { return len(s.Snapshot().State.Pages) }

func reload(t *testing.T, st *Store, s *Session, discard bool) *Session {
	t.Helper()
	next, err := st.Reload(t.Context(), s.ID, s.Snapshot().Rev, ReloadOptions{Discard: discard})
	require.NoError(t, err)
	require.NoError(t, st.Close(s.ID, discard))
	return next
}

func replaceFile(t *testing.T, path string, data []byte) {
	t.Helper()
	require.NoError(t, os.WriteFile(path+".new", data, 0o600))
	require.NoError(t, os.Rename(path+".new", path))
}

// Most of the time goes into waiting, so these wait side by side.
func TestReloading(t *testing.T) {
	watching(t, (*watch.Watcher).Add)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for name, test := range map[string]func(*testing.T){
		"aRebuiltFileIsToldOnceAndReloaded":            aRebuiltFileIsToldOnceAndReloaded,
		"aHalfWrittenFileIsNotShown":                   aHalfWrittenFileIsNotShown,
		"aDamagedFileIsReloadedWhenTheUserAsks":        aDamagedFileIsReloadedWhenTheUserAsks,
		"theDocumentStaysUntilItIsClosed":              theDocumentStaysUntilItIsClosed,
		"aDamagedFileIsReloadedWhenItWasDamagedBefore": aDamagedFileIsReloadedWhenItWasDamagedBefore,
		"whatHappensDuringAReloadIsNotLost":            whatHappensDuringAReloadIsNotLost,
		"theSameContentIsNoChange":                     theSameContentIsNoChange,
		"aDocumentThatWasNotReadableAnyMoreAsks":       aDocumentThatWasNotReadableAnyMoreAsks,
		"aNewFolderIsWatchedAfterTheFocus":             aNewFolderIsWatchedAfterTheFocus,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test(t)
		})
	}
}

func aRebuiltFileIsToldOnceAndReloaded(t *testing.T) {
	inParts := func(t *testing.T, path string, data []byte) {
		file, err := os.Create(path)
		require.NoError(t, err)
		for part := range 3 {
			_, err := file.Write(data[len(data)*part/3 : len(data)*(part+1)/3])
			require.NoError(t, err)
			time.Sleep(watch.Quiet * 3 / 2)
		}
		require.NoError(t, file.Close())
	}
	for name, test := range map[string]struct {
		rebuild func(t *testing.T, path string, data []byte)
		linked  bool
	}{
		"replaced":                   {replaceFile, false},
		"written in place":           {func(t *testing.T, path string, data []byte) { require.NoError(t, os.WriteFile(path, data, 0o600)) }, false},
		"written slowly":             {inParts, false},
		"opened by a link, replaced": {replaceFile, true},
		"deleted, then written again": {func(t *testing.T, path string, data []byte) {
			require.NoError(t, os.Remove(path))
			inParts(t, path, data)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			st, sent := testStore(t)
			path := filepath.Join(t.TempDir(), "report.pdf")
			require.NoError(t, os.WriteFile(path, pdftest.Text(3), 0o600))
			open := path
			if test.linked {
				open = filepath.Join(t.TempDir(), "link.pdf")
				require.NoError(t, os.Symlink(path, open))
			}
			s, _, err := st.Open(t.Context(), open, "")
			require.NoError(t, err)
			require.NoError(t, s.SetMode(Edit))
			settled(t, s)

			test.rebuild(t, path, pdftest.Text(5))
			toldTimes(t, sent, s, 1)
			next := reload(t, st, s, false)
			assert.Equal(t, 5, pageCount(next))
			assert.Equal(t, "edit", string(next.Document()["mode"].(Mode)))
			assert.Equal(t, open, next.Snapshot().Path)
			settled(t, next)

			test.rebuild(t, path, pdftest.Text(2))
			toldTimes(t, sent, next, 1)
			assert.Equal(t, 2, pageCount(reload(t, st, next, false)))
			assert.Equal(t, 1, sent.told(s))
		})
	}
}

func aHalfWrittenFileIsNotShown(t *testing.T) {
	st, sent := testStore(t)
	s := openData(t, st, pdftest.Text(3))
	path := s.Snapshot().Path
	settled(t, s)
	before := pictureOf(t, st, s.Source(s.base), 0, 0)
	whole := pdftest.Text(5)
	for i, part := range [][]byte{whole[:len(whole)/2], {}, whole[:len(whole)-10]} {
		require.NoError(t, os.WriteFile(path, part, 0o600))
		_, err := st.Reload(t.Context(), s.ID, 1, ReloadOptions{Discard: true})
		require.Equal(t, CodeUnready, code(err), "it may still be written")
		toldTimes(t, sent, s, i+1)
		_, err = st.Reload(t.Context(), s.ID, 1, ReloadOptions{Discard: true})
		require.Equal(t, []string{CodeUnready, CodeUnready, CodeRepair}[i], code(err))
		assert.Equal(t, before, pictureOf(t, st, s.Source(s.base), 0, 0))
		assert.Equal(t, 3, pageCount(s))
	}
	settled(t, s)
	require.Equal(t, 3, sent.told(s), "it stays as it is")

	require.NoError(t, os.WriteFile(path, whole, 0o600))
	toldTimes(t, sent, s, 4)
	assert.Equal(t, 5, pageCount(reload(t, st, s, false)))
}

func cut(pages int) []byte {
	data := pdftest.Text(pages)
	return data[:len(data)-10]
}

func aDamagedFileIsReloadedWhenTheUserAsks(t *testing.T) {
	st, sent := testStore(t)
	s := openData(t, st, pdftest.Text(3))
	settled(t, s)
	replaceFile(t, s.Snapshot().Path, cut(5))
	toldTimes(t, sent, s, 1)
	next, err := st.Reload(t.Context(), s.ID, 1, ReloadOptions{Repair: true})
	require.NoError(t, err)
	assert.Equal(t, 5, pageCount(next))
	replaceFile(t, s.Snapshot().Path, []byte("no PDF"))
	toldTimes(t, sent, s, 2)
	_, err = st.Reload(t.Context(), s.ID, 1, ReloadOptions{Repair: true})
	assert.Equal(t, CodeUnready, code(err))
}

// What the user began meanwhile decides which of the two stays.
func theDocumentStaysUntilItIsClosed(t *testing.T) {
	st, _ := testStore(t)
	s := openEditing(t, st, pdftest.Text(3), "")
	path := s.Snapshot().Path
	replaceFile(t, path, pdftest.Text(5))
	next, err := st.Reload(t.Context(), s.ID, 1, ReloadOptions{})
	require.NoError(t, err)
	assert.Same(t, s, st.At(path))
	edit(t, s, addHighlight)
	require.NoError(t, st.Close(next.ID, true))
	save(t, s, SaveOptions{Overwrite: true})

	replaceFile(t, path, pdftest.Text(4))
	next, err = st.Reload(t.Context(), s.ID, s.Snapshot().Rev, ReloadOptions{})
	require.NoError(t, err)
	save(t, s, SaveOptions{Overwrite: true})
	require.NoError(t, st.Close(s.ID, false))
	assert.Same(t, next, st.At(path))
	assert.Equal(t, 4, pageCount(next))
}

func aDamagedFileIsReloadedWhenItWasDamagedBefore(t *testing.T) {
	st, _ := testStore(t)
	s := openData(t, st, cut(3))
	require.NoError(t, os.WriteFile(s.Snapshot().Path, cut(2), 0o600))
	assert.Equal(t, 2, pageCount(reload(t, st, s, false)))
}

func TestAReloadNeverDropsWhatIsUnsavedWithoutAnAnswer(t *testing.T) {
	watching(t, (*watch.Watcher).Add)
	root := t.TempDir()
	st := keepingStore(t, root)
	folders := func() []string {
		found, err := filepath.Glob(filepath.Join(root, "[^.]*"))
		require.NoError(t, err)
		return found
	}
	for name, change := range map[string]func(t *testing.T, s *Session){
		"a change": func(t *testing.T, s *Session) { edit(t, s, addHighlight) },
		"a draft": func(t *testing.T, s *Session) {
			op := strings.ReplaceAll(addHighlight, "P0", s.Snapshot().State.Pages[0].ID)
			require.NoError(t, s.Draft(1, []jsontext.Value{jsontext.Value(op)}))
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := openEditing(t, st, pdftest.Text(3), "")
			change(t, s)
			require.Eventually(t, func() bool { return len(folders()) == 1 }, time.Minute, time.Millisecond)
			snap := s.Snapshot()
			replaceFile(t, snap.Path, pdftest.Text(5))

			_, err := st.Reload(t.Context(), s.ID, snap.Rev, ReloadOptions{})
			require.Equal(t, CodeUnsaved, code(err))
			_, err = st.Reload(t.Context(), s.ID, snap.Rev-1, ReloadOptions{Discard: true})
			require.Equal(t, CodeStale, code(err))
			assert.True(t, snap == s.Snapshot())
			assert.Len(t, folders(), 1)

			next := reload(t, st, s, true)
			assert.Equal(t, 5, pageCount(next))
			assert.Equal(t, false, next.Document()["dirty"])
			assert.Eventually(t, func() bool { return len(folders()) == 0 }, time.Minute, time.Millisecond)
		})
	}
}

// interrupted runs meanwhile while the new file is read.
type interrupted struct {
	engine.Engine
	meanwhile func()
	done      atomic.Bool
}

func (e *interrupted) With(ctx context.Context, src *engine.Source, prio engine.Priority, fn func(engine.Doc) error) error {
	if e.done.CompareAndSwap(false, true) {
		e.meanwhile()
	}
	return e.Engine.With(ctx, src, prio, fn)
}

func whatHappensDuringAReloadIsNotLost(t *testing.T) {
	during := func(t *testing.T, st *Store, s *Session, discard bool, meanwhile func()) error {
		real := st.Engine
		st.Engine = &interrupted{Engine: real, meanwhile: meanwhile}
		_, err := st.Reload(t.Context(), s.ID, s.Snapshot().Rev, ReloadOptions{Discard: discard})
		st.Engine = real
		return err
	}
	t.Run("a change", func(t *testing.T) {
		t.Parallel()
		st, _ := testStore(t)
		s := openEditing(t, st, pdftest.Text(3), "")
		replaceFile(t, s.Snapshot().Path, pdftest.Text(5))
		err := during(t, st, s, true, func() { edit(t, s, addHighlight) })
		assert.Equal(t, CodeStale, code(err))
		assert.Equal(t, true, s.Document()["dirty"])
	})
	t.Run("a save", func(t *testing.T) {
		t.Parallel()
		st, _ := testStore(t)
		s := openEditing(t, st, pdftest.Text(3), "")
		edit(t, s, addHighlight)
		path := s.Snapshot().Path
		replaceFile(t, path, pdftest.Text(5))
		err := during(t, st, s, true, func() { save(t, s, SaveOptions{Overwrite: true}) })
		assert.Contains(t, []string{CodeStale, CodeUnready}, code(err))
		_, err = st.Reload(t.Context(), s.ID, s.Snapshot().Rev, ReloadOptions{Discard: true})
		assert.Equal(t, CodeSame, code(err))
		assert.Equal(t, 3, pageCount(s))
	})
	t.Run("a save that began before", func(t *testing.T) {
		t.Parallel()
		st, _ := testStore(t)
		s := openEditing(t, st, pdftest.Text(3), "")
		edit(t, s, rotateFirst)
		replaceFile(t, s.Snapshot().Path, pdftest.Text(5))
		real, answer := st.Engine, make(chan error, 1)
		st.Engine = replacedEngine{Engine: real, assemble: func(ctx context.Context, plan engine.Assembly, w io.Writer) error {
			go func() {
				_, err := st.Reload(t.Context(), s.ID, 2, ReloadOptions{Discard: true})
				answer <- err
			}()
			time.Sleep(300 * time.Millisecond) // the reload has read their file by then
			return real.Assemble(ctx, plan, w)
		}}
		save(t, s, SaveOptions{Overwrite: true})
		assert.Contains(t, []string{CodeStale, CodeUnready}, code(<-answer))
		assert.Equal(t, 3, pageCount(s))
		assert.Equal(t, false, s.Document()["dirty"])
	})
	t.Run("a close", func(t *testing.T) {
		t.Parallel()
		st, _ := testStore(t)
		s := openData(t, st, pdftest.Text(3))
		replaceFile(t, s.Snapshot().Path, pdftest.Text(5))
		err := during(t, st, s, true, func() { assert.NoError(t, st.Close(s.ID, false)) })
		assert.Equal(t, CodeNoDocument, code(err))
		assert.Empty(t, st.all())
	})
	// The last event was about the content the file has in the end, so only another one brings it on the screen.
	t.Run("the file is written once more", func(t *testing.T) {
		t.Parallel()
		st, sent := testStore(t)
		s := openData(t, st, pdftest.Text(3))
		path := s.Snapshot().Path
		settled(t, s)
		replaceFile(t, path, pdftest.Text(5))
		toldTimes(t, sent, s, 1)
		err := during(t, st, s, false, func() { replaceFile(t, path, pdftest.Text(5)) })
		assert.Equal(t, CodeUnready, code(err))
		toldTimes(t, sent, s, 2)
		assert.Equal(t, 5, pageCount(reload(t, st, s, false)))
	})
	t.Run("the file goes and comes back", func(t *testing.T) {
		t.Parallel()
		st, sent := testStore(t)
		s := openData(t, st, pdftest.Text(3))
		path := s.Snapshot().Path
		settled(t, s)
		replaceFile(t, path, pdftest.Text(5))
		toldTimes(t, sent, s, 1)
		require.NoError(t, os.Rename(path, path+".away"))
		_, err := st.Reload(t.Context(), s.ID, 1, ReloadOptions{})
		assert.Equal(t, CodeNotFound, code(err))
		settled(t, s)
		require.Equal(t, 1, sent.told(s), "a file that is gone tells nothing")
		require.NoError(t, os.Rename(path+".away", path))
		toldTimes(t, sent, s, 2)
		assert.Equal(t, 5, pageCount(reload(t, st, s, false)))
	})
}

func theSameContentIsNoChange(t *testing.T) {
	for name, touch := range map[string]func(t *testing.T, st *Store, s *Session){
		"the document's own save": func(t *testing.T, _ *Store, s *Session) {
			edit(t, s, addHighlight)
			save(t, s, SaveOptions{})
		},
		"a new date": func(t *testing.T, _ *Store, s *Session) {
			path := s.Snapshot().Path
			later := time.Now().Add(time.Hour)
			file, err := os.OpenFile(path, os.O_WRONLY, 0)
			require.NoError(t, err)
			require.NoError(t, file.Close())
			require.NoError(t, os.Chtimes(path, later, later))
		},
		"another window that saved the same": func(t *testing.T, _ *Store, s *Session) {
			replaceFile(t, s.Snapshot().Path, pdftest.Text(3))
		},
		"a save as, and the old file changes": func(t *testing.T, _ *Store, s *Session) {
			old := s.Snapshot().Path
			save(t, s, SaveOptions{Path: filepath.Join(t.TempDir(), "other.pdf")})
			settled(t, s)
			replaceFile(t, old, pdftest.Text(1))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			st, sent := testStore(t)
			s := openEditing(t, st, pdftest.Text(3), "")
			settled(t, s)
			touch(t, st, s)
			settled(t, s)
			assert.Zero(t, sent.told(s))
			_, err := st.Reload(t.Context(), s.ID, s.Snapshot().Rev, ReloadOptions{Discard: true})
			assert.Equal(t, CodeSame, code(err))

			replaceFile(t, s.Snapshot().Path, pdftest.Text(5))
			toldTimes(t, sent, s, 1)
			replaceFile(t, s.Snapshot().Path, pdftest.Text(5))
			settled(t, s)
			assert.Equal(t, 1, sent.told(s), "the same change again")
		})
	}
}

func aDocumentThatWasNotReadableAnyMoreAsks(t *testing.T) {
	t.Run("a password", func(t *testing.T) {
		t.Parallel()
		st, _ := testStore(t)
		s := openData(t, st, pdftest.Text(3))
		replaceFile(t, s.Snapshot().Path, locked(t, "secret"))
		_, err := st.Reload(t.Context(), s.ID, 1, ReloadOptions{})
		assert.Equal(t, engine.CodePassword, code(err))
		assert.Equal(t, 3, pageCount(s))
	})
	t.Run("restrictions", func(t *testing.T) {
		t.Parallel()
		st, _ := testStore(t)
		s := openEditing(t, st, pdftest.Text(3), "")
		replaceFile(t, s.Snapshot().Path, locked(t, ""))
		next := reload(t, st, s, false)
		assert.Equal(t, false, next.Document()["canEdit"])
		assert.Equal(t, Browse, next.Document()["mode"])
	})
	t.Run("a signature", func(t *testing.T) {
		t.Parallel()
		st, _ := testStore(t)
		s := openEditing(t, st, signedFile(t), "")
		require.NoError(t, tryEdit(t.Context(), s, rotateFirst, true))
		replaceFile(t, s.Snapshot().Path, append(signedFile(t), '\n'))
		next := reload(t, st, s, true)
		assert.Equal(t, CodeSigned, code(tryEdit(t.Context(), next, rotateFirst, false)))
	})
}

func TestWithoutAWatchTheFocusFindsTheChange(t *testing.T) {
	watching(t, func(*watch.Watcher, func(), ...string) (func(), error) { return nil, errors.New("no watches left") })
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	st, sent := testStore(t)
	s := openData(t, st, pdftest.Text(3))
	replaceFile(t, s.Snapshot().Path, pdftest.Text(5))
	settled(t, s)
	require.Zero(t, sent.told(s))
	for range 3 {
		st.LookAtFiles()
		toldTimes(t, sent, s, 1)
	}
	next := reload(t, st, s, false)
	assert.Equal(t, 5, pageCount(next))
	settled(t, next)
}

// Some build tools delete their folder and make it again.
func aNewFolderIsWatchedAfterTheFocus(t *testing.T) {
	st, sent := testStore(t)
	s := openData(t, st, pdftest.Text(3))
	path := s.Snapshot().Path
	settled(t, s)
	require.NoError(t, os.RemoveAll(filepath.Dir(path)))
	require.NoError(t, os.Mkdir(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, pdftest.Text(5), 0o600))
	settled(t, s)
	require.Zero(t, sent.told(s))
	st.LookAtFiles()
	toldTimes(t, sent, s, 1)
	require.NoError(t, os.WriteFile(path, pdftest.Text(2), 0o600))
	toldTimes(t, sent, s, 2)
}

func TestADriveThatHangsHoldsUpNothing(t *testing.T) {
	watching(t, (*watch.Watcher).Add)
	stuck, answer := filepath.Join(t.TempDir(), "stuck.pdf"), make(chan struct{})
	var hangs atomic.Bool
	var hung atomic.Int32
	before := identityOf
	identityOf = func(path string) (string, error) {
		if hangs.Load() && path == stuck {
			hung.Add(1)
			<-answer
			hung.Add(-1)
		}
		return before(path)
	}
	t.Cleanup(func() { identityOf = before })
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	st, sent := testStore(t)
	require.NoError(t, os.WriteFile(stuck, pdftest.Text(3), 0o600))
	s, _, err := st.Open(t.Context(), stuck, "")
	require.NoError(t, err)
	other := openData(t, st, pdftest.Text(3))
	settled(t, s)
	settled(t, other)

	hangs.Store(true)
	replaceFile(t, stuck, pdftest.Text(5))
	replaceFile(t, other.Snapshot().Path, pdftest.Text(5))
	st.LookAtFiles()
	toldTimes(t, sent, other, 1)
	moved := filepath.Join(t.TempDir(), "moved.pdf")
	save(t, s, SaveOptions{Path: moved})
	replaceFile(t, moved, pdftest.Text(5))
	toldTimes(t, sent, s, 1)
	require.NoError(t, st.Close(s.ID, false))
	hangs.Store(false)
	close(answer)
	require.Eventually(t, func() bool { return hung.Load() == 0 }, time.Minute, time.Millisecond)
	settled(t, other)
	assert.Equal(t, 1, sent.told(s))
}

// watches counts what the system watches for this process.
func watches(t *testing.T) (count int) {
	t.Helper()
	files, err := filepath.Glob("/proc/self/fdinfo/*")
	require.NoError(t, err)
	for _, file := range files {
		info, _ := os.ReadFile(file)
		count += strings.Count(string(info), "inotify wd:")
	}
	return count
}

func TestClosedDocumentsAreNotWatchedAnyMore(t *testing.T) {
	st, sent := watchedStore(t)
	kept := openData(t, st, pdftest.Text(1))
	beside := filepath.Join(filepath.Dir(kept.Snapshot().Path), "beside.pdf")
	require.NoError(t, os.WriteFile(beside, pdftest.Text(1), 0o600))
	inSameFolder, _, err := st.Open(t.Context(), beside, "")
	require.NoError(t, err)
	settled(t, kept)
	settled(t, inSameFolder)
	require.Equal(t, 1, watches(t))
	var closed []*Session
	for range 5 {
		s := openData(t, st, pdftest.Text(1))
		st.LookAtFiles()
		require.NoError(t, st.Close(s.ID, false))
		closed = append(closed, s)
	}
	require.NoError(t, st.Close(inSameFolder.ID, false))
	assert.Eventually(t, func() bool { return watches(t) == 1 }, time.Minute, time.Millisecond)
	replaceFile(t, closed[0].Snapshot().Path, pdftest.Text(2))
	replaceFile(t, kept.Snapshot().Path, pdftest.Text(2))
	toldTimes(t, sent, kept, 1)
	assert.Zero(t, sent.told(closed[0]))
	st.Shutdown()
	assert.Zero(t, watches(t))
}

func TestTheDocumentsOwnSaveIsNoChangeHoweverItEnds(t *testing.T) {
	st, sent := watchedStore(t)
	s, path := linkedDocument(t, st)
	settled(t, s)
	saveInPlace = func(path string, data []byte, o atomicfile.Options) (string, error) {
		require.NoError(t, os.WriteFile(path, data[:len(data)/2], 0o600))
		time.Sleep(watch.Quiet * 3)
		return atomicfile.Save(path, data, o)
	}
	t.Cleanup(func() { saveInPlace = atomicfile.Save })
	save(t, s, SaveOptions{})
	settled(t, s)
	assert.Zero(t, sent.told(s), "written slowly")

	edit(t, s, addHighlight)
	failed(t, s, SaveOptions{}, string(pdftest.Text(2)))
	settled(t, s)
	assert.Zero(t, sent.told(s), "the document has what the file lost")
	_, err := st.Reload(t.Context(), s.ID, s.Snapshot().Rev, ReloadOptions{Discard: true})
	assert.Equal(t, CodeUnready, code(err))
	replaceFile(t, path, pdftest.Text(5))
	toldTimes(t, sent, s, 1)
}
