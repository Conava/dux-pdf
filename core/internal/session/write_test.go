package session

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-go/atomicfile"
	"github.com/duxlabs-dev/dux-go/log"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/filelock"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

func TestOnlyAFileThatNeedsItsPasswordIsProtected(t *testing.T) {
	st := saveStore(t)
	noPrinting := encrypted(t, pdftest.Text(1), ciphers["AES-256"], "", model.PermissionsAll&^model.PermissionPrintRev2)
	for name, test := range map[string]struct {
		data                 []byte
		password             string
		encrypted, protected bool
	}{
		"plain":                             {pdftest.Text(1), "", false, false},
		"plain, with a password":            {pdftest.Text(1), "any", false, false},
		"needs its password":                {pdftest.Password(), pdftest.UserPassword, true, true},
		"only forbids printing":             {noPrinting, "", true, false},
		"only forbids printing, owner asks": {noPrinting, "owner", true, false},
	} {
		s := openEditing(t, st, test.data, test.password)
		assert.Equal(t, test.encrypted, s.Document()["encrypted"], name)
		assert.Equal(t, test.protected, s.Document()["protected"], name)
	}
	unlocked, _, err := st.Unlock(t.Context(), openLocked(t, st, "open").ID, UnlockOptions{})
	require.NoError(t, err)
	assert.Equal(t, true, unlocked.Document()["protected"])
}

func TestAFileWithTheLongestNameIsSaved(t *testing.T) {
	st := saveStore(t)
	name := func(letter string) string { return strings.Repeat(letter, 251) + ".pdf" }
	path := filepath.Join(t.TempDir(), name("a"))
	require.NoError(t, os.WriteFile(path, pdftest.Text(1), 0o600))
	s, _, err := st.Open(t.Context(), path, "")
	require.NoError(t, err)
	require.NoError(t, s.SetMode(Edit))
	edit(t, s, addHighlight)
	save(t, s, SaveOptions{})
	other := filepath.Join(filepath.Dir(path), name("b"))
	save(t, s, SaveOptions{Path: other})
	for _, written := range []string{path, other} {
		data := contents(t, written)
		assert.True(t, bytes.HasPrefix(data, pdftest.Text(1)) && len(data) > len(pdftest.Text(1)))
	}
	assert.Equal(t, []string{name("b")}, leftovers(t, path))
}

// Once the new file has taken the place, nothing that fails afterwards makes the save a failure.
func TestAFileInPlaceIsSavedWhateverFailsAfterwards(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	path := s.Snapshot().Path
	t.Cleanup(func() { syncFile, identityOf = (*os.File).Sync, atomicfile.Stat })

	edit(t, s, addHighlight)
	syncFile = func(file *os.File) error {
		if file.Name() == filepath.Dir(path) {
			return syscall.EIO
		}
		return file.Sync()
	}
	save(t, s, SaveOptions{})

	edit(t, s, addHighlight)
	before := contents(t, path)
	identityOf = func(name string) (string, error) {
		if data, err := os.ReadFile(name); err == nil && string(data) != string(before) {
			return "", syscall.EIO
		}
		return atomicfile.Stat(name)
	}
	save(t, s, SaveOptions{})
	identityOf = atomicfile.Stat
	assert.NotEqual(t, before, contents(t, path))

	edit(t, s, addHighlight)
	save(t, s, SaveOptions{})
}

func TestASaveRemovesWhatAKilledOneLeft(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	path := s.Snapshot().Path
	var temporary string
	syncFile = func(file *os.File) error {
		if file.Name() != filepath.Dir(path) {
			temporary = file.Name()
		}
		return file.Sync()
	}
	t.Cleanup(func() { syncFile = (*os.File).Sync })
	edit(t, s, addHighlight)
	save(t, s, SaveOptions{})
	require.NotEmpty(t, temporary)

	dir := filepath.Dir(path)
	put := func(name string, age time.Duration) string {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600))
		require.NoError(t, os.Chtimes(filepath.Join(dir, name), time.Time{}, time.Now().Add(-age)))
		return name
	}
	const old = 48 * time.Hour
	put(filepath.Base(temporary), old)
	kept := []string{put(".dpdf-0123456789abcdef.tmp", time.Hour), put(".dpdf-0123456789abcdez.tmp", old), put(".dpdf-notes.tmp", old), put("dpdf.tmp", old)}
	edit(t, s, addHighlight)
	save(t, s, SaveOptions{})
	st.Shutdown()
	assert.ElementsMatch(t, kept, leftovers(t, path))
}

// The second save starts when the first one has looked at the file on disk for the last time and not replaced it yet.
func TestTwoWindowsNeverSaveOneFileAtOnce(t *testing.T) {
	first := saveStore(t)
	second, _ := testStore(t)
	a := openEditing(t, first, pdftest.Text(1), "")
	path := a.Snapshot().Path
	b, _, err := second.Open(t.Context(), path, "")
	require.NoError(t, err)
	require.NoError(t, b.SetMode(Edit))
	edit(t, a, addHighlight)
	edit(t, b, rotateFirst)

	looked, move := make(chan struct{}), make(chan struct{})
	var waited atomic.Bool
	identityOf = func(name string) (string, error) {
		found, err := atomicfile.Stat(name)
		if len(leftovers(t, path)) > 0 && waited.CompareAndSwap(false, true) {
			close(looked)
			<-move
		}
		return found, err
	}
	t.Cleanup(func() { identityOf = atomicfile.Stat })
	results := make(chan error, 2)
	go func() {
		_, err := a.Save(t.Context(), SaveOptions{})
		results <- err
	}()
	<-looked
	other := make(chan error, 1)
	go func() {
		_, err := b.Save(t.Context(), SaveOptions{})
		other <- err
	}()
	// Until the other save waits for the lock, or did not have to.
	await.Until(t, func() bool { return len(other) > 0 || goroutine("filelock.hold(", "[sleep") }, "the other save")
	close(move)
	assert.NoError(t, <-results)
	assert.Equal(t, CodeChanged, code(<-other))
	assert.Empty(t, leftovers(t, path))
	save(t, b, SaveOptions{Overwrite: true})
}

func TestAFileAnotherWindowKeepsSavingIsNotWritten(t *testing.T) {
	usual := patience
	patience = func() time.Duration { return 50 * time.Millisecond }
	t.Cleanup(func() { patience = usual })
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	path := s.Snapshot().Path
	twin := path + ".twin"
	edit(t, s, addHighlight)
	for _, linked := range []bool{false, true} {
		if linked {
			require.NoError(t, os.Link(path, twin))
		}
		before := contents(t, path)
		require.NoError(t, filelock.Do(lockName(path), patience(), func() error {
			_, err := s.Save(t.Context(), SaveOptions{Overwrite: true})
			assert.Equal(t, CodeChanged, code(err))
			return nil
		}))
		assert.Equal(t, before, contents(t, path))
	}
	assert.Equal(t, lockName(path), lockName(twin), "one file with two names")
	save(t, s, SaveOptions{})
}

func TestAnOpenThatHangsDoesNotHoldUpASave(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	edit(t, s, addHighlight)
	st.adding.Lock() // as while a drive doesn't answer
	saved := make(chan error, 1)
	go func() {
		_, err := s.Save(t.Context(), SaveOptions{})
		saved <- err
	}()
	assert.NoError(t, await.Next(t, saved, "a save that doesn't wait for the open"))
	st.adding.Unlock()
}

const theirs = "work of another program"

// folder says whether it is the sync of a folder.
func hookSync(t *testing.T, do func(name string, folder bool) error) {
	t.Helper()
	syncFile = func(file *os.File) error {
		info, err := file.Stat()
		if err == nil {
			err = do(file.Name(), info.IsDir())
		}
		if err != nil {
			return err
		}
		return file.Sync()
	}
	t.Cleanup(func() { syncFile = (*os.File).Sync })
}

func TestAFileReplacedRightAfterASaveIsNotOurs(t *testing.T) {
	t.Run("after the move", func(t *testing.T) {
		st := saveStore(t)
		s := openEditing(t, st, pdftest.Text(1), "")
		path := s.Snapshot().Path
		edit(t, s, addHighlight)
		moving := false
		identityOf = func(name string) (string, error) {
			if len(leftovers(t, path)) > 0 {
				moving = true
			} else if moving {
				require.NoError(t, os.Remove(path))
				require.NoError(t, os.WriteFile(path, []byte(theirs), 0o600))
				moving = false
			}
			return atomicfile.Stat(name)
		}
		t.Cleanup(func() { identityOf = atomicfile.Stat })
		save(t, s, SaveOptions{})
		edit(t, s, rotateFirst)
		_, err := s.Save(t.Context(), SaveOptions{})
		assert.Equal(t, CodeChanged, code(err))
		assert.Equal(t, theirs, string(contents(t, path)))
	})
	t.Run("while the folder is synced", func(t *testing.T) {
		st := saveStore(t)
		s := openEditing(t, st, pdftest.Text(1), "")
		path := s.Snapshot().Path
		edit(t, s, addHighlight)
		hookSync(t, func(_ string, folder bool) error {
			if folder {
				require.NoError(t, os.WriteFile(path+".other", []byte(theirs), 0o600))
				require.NoError(t, os.Rename(path+".other", path))
			}
			return nil
		})
		save(t, s, SaveOptions{})
		edit(t, s, rotateFirst)
		_, err := s.Save(t.Context(), SaveOptions{})
		assert.Equal(t, CodeChanged, code(err))
		assert.Equal(t, theirs, string(contents(t, path)))
	})
}

func TestAFileThatChangedIsKnownUnderItsOtherNames(t *testing.T) {
	for name, link := range map[string]func(path, dir string) (string, error){
		"link": func(path, dir string) (string, error) {
			return filepath.Join(dir, "link.pdf"), os.Symlink(path, filepath.Join(dir, "link.pdf"))
		},
		"linked folder": func(path, dir string) (string, error) {
			return filepath.Join(dir, "folder", filepath.Base(path)), os.Symlink(filepath.Dir(path), filepath.Join(dir, "folder"))
		},
		"hard link": func(path, dir string) (string, error) {
			return filepath.Join(dir, "hard.pdf"), os.Link(path, filepath.Join(dir, "hard.pdf"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s, other := openEditing(t, st, pdftest.Text(1), ""), openEditing(t, st, pdftest.Text(1), "")
			path := save(t, s, SaveOptions{Path: filepath.Join(t.TempDir(), "moved.pdf")}).Path
			second, err := link(path, t.TempDir())
			require.NoError(t, err)
			edit(t, s, addHighlight)
			require.NoError(t, os.WriteFile(path, []byte(theirs), 0o600))

			assert.True(t, st.At(second) == s)
			_, err = s.Save(t.Context(), SaveOptions{Path: second})
			assert.Equal(t, CodeChanged, code(err), "its own file")
			_, err = other.Save(t.Context(), SaveOptions{Path: second})
			assert.Equal(t, CodeInvalid, code(err), "the file of another document")
			assert.Equal(t, theirs, string(contents(t, path)))
		})
	}
}

func TestANewFileWithTheInodeOfADeletedOneIsAnother(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	require.NoError(t, os.Remove(s.Snapshot().Path))
	path := filepath.Join(t.TempDir(), "new.pdf")
	require.NoError(t, os.WriteFile(path, pdftest.Text(2), 0o600))
	info, err := os.Stat(path)
	require.NoError(t, err)
	file := info.Sys().(*syscall.Stat_t)
	s.mu.Lock()
	s.identity = fmt.Sprintf("%d:%d:1:1", file.Dev, file.Ino)
	s.mu.Unlock()
	opened, existing, err := st.Open(t.Context(), path, "")
	require.NoError(t, err)
	assert.False(t, existing)
	assert.Len(t, opened.Snapshot().State.Pages, 2)
}

func TestSaveAsNeverReplacesAFileThatAppearsMeanwhile(t *testing.T) {
	t.Run("a file appears", func(t *testing.T) {
		st := saveStore(t)
		s := openEditing(t, st, pdftest.Text(1), "")
		path := filepath.Join(t.TempDir(), "new.pdf")
		hookSync(t, func(_ string, folder bool) error {
			if folder {
				return nil
			}
			return os.WriteFile(path, []byte(theirs), 0o600)
		})
		_, err := s.Save(t.Context(), SaveOptions{Path: path})
		assert.Equal(t, CodeChanged, code(err))
		assert.Equal(t, theirs, string(contents(t, path)))
		assert.Empty(t, leftovers(t, path))
		save(t, s, SaveOptions{Path: path, Overwrite: true})
		assert.NotEqual(t, theirs, string(contents(t, path)))
	})
	t.Run("a file system with a plain rename only", func(t *testing.T) {
		renameNew = func(int, string, int, string, uint) error { return syscall.EINVAL }
		t.Cleanup(func() { renameNew = unix.Renameat2 })
		st := saveStore(t)
		s := openEditing(t, st, pdftest.Text(1), "")
		path := save(t, s, SaveOptions{Path: filepath.Join(t.TempDir(), "new.pdf")}).Path
		assert.Empty(t, leftovers(t, path))
	})
}

func TestTheSecondNameThatADeathLeftGoes(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	path := s.Snapshot().Path
	dir := filepath.Dir(path)
	link := func(from, name string) string {
		require.NoError(t, os.Link(from, filepath.Join(dir, name)))
		return name
	}
	put := func(name string) string {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600))
		return name
	}
	link(path, ".dpdf-0123456789abcdef.tmp")
	notes, running := put("notes.txt"), put(".dpdf-1111111111111111.tmp")
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".dpdf-2222222222222222.tmp"), 0o700))
	require.NoError(t, os.Symlink(notes, filepath.Join(dir, ".dpdf-3333333333333333.tmp")))
	kept := []string{
		notes, running, ".dpdf-2222222222222222.tmp", ".dpdf-3333333333333333.tmp",
		link(filepath.Join(dir, notes), "notes (2).txt"), link(filepath.Join(dir, notes), ".dpdf-notes.tmp"),
		link(filepath.Join(dir, notes), ".dpdf-0123456789abcdez.tmp"), link(filepath.Join(dir, notes), ".dpdf-0123456789abcdef0.tmp"),
		link(filepath.Join(dir, notes), "dpdf-0123456789abcdef.tmp"), link(filepath.Join(dir, notes), "a.dpdf-0123456789abcdef.tmp"), link(filepath.Join(dir, notes), ".dpdf-0123456789abcdef.tmp~"),
		link(filepath.Join(dir, running), "being linked.pdf"),
	}
	lock, err := os.Open(filepath.Join(dir, running))
	require.NoError(t, err)
	defer lock.Close()
	require.NoError(t, unix.Flock(int(lock.Fd()), unix.LOCK_EX))

	edit(t, s, addHighlight)
	save(t, s, SaveOptions{})
	st.running.Wait()
	assert.ElementsMatch(t, kept, leftovers(t, path))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.EqualValues(t, 1, info.Sys().(*syscall.Stat_t).Nlink)
	assert.Equal(t, "x", string(contents(t, filepath.Join(dir, notes))))
}

func TestARunningSaveKeepsItsFileWhateverTheClockSays(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	path := s.Snapshot().Path
	dir := filepath.Dir(path)
	// What another window does after a save of its own, when the file looks two days old.
	clean := func() {
		for _, name := range leftovers(t, path) {
			past := time.Now().Add(-48 * time.Hour)
			require.NoError(t, os.Chtimes(filepath.Join(dir, name), past, past))
		}
		removeLeftovers(dir)
	}
	t.Cleanup(func() { lockFile, identityOf = unix.Flock, atomicfile.Stat })
	for name, hook := range map[string]func(){
		"before it is locked": func() {
			first := true
			lockFile = func(fd, how int) error {
				if first {
					first = false
					clean()
				}
				return unix.Flock(fd, how)
			}
		},
		"while it is written": func() {
			hookSync(t, func(_ string, folder bool) error {
				if !folder {
					clean()
				}
				return nil
			})
		},
		"right before the move": func() {
			identityOf = func(name string) (string, error) {
				clean()
				return atomicfile.Stat(name)
			}
		},
	} {
		lockFile, identityOf, syncFile = unix.Flock, atomicfile.Stat, (*os.File).Sync
		hook()
		edit(t, s, addHighlight)
		_, err := s.Save(t.Context(), SaveOptions{})
		assert.NoError(t, err, name)
		assert.Empty(t, leftovers(t, path), name)
	}
}

func TestOnlyAFolderThatShouldSyncAndDoesNotIsWorthAWarning(t *testing.T) {
	file := filepath.Join(t.TempDir(), "log")
	require.NoError(t, log.SetLogFile(file))
	t.Cleanup(func() { _ = log.SetLogFile("") })
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	for problem, warned := range map[error]bool{
		syscall.EIO: true, syscall.EINVAL: false, syscall.ENOTSUP: false, syscall.EACCES: false,
	} {
		hookSync(t, func(_ string, folder bool) error {
			if folder {
				return problem
			}
			return nil
		})
		before := len(contents(t, file))
		edit(t, s, addHighlight)
		save(t, s, SaveOptions{})
		assert.Equal(t, warned, strings.Contains(string(contents(t, file)[before:]), "can't be synced"), problem)
	}
}

func TestWithoutALockAFileIsStillSavedAndCompared(t *testing.T) {
	st := saveStore(t)
	runtime := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(runtime, nil, 0o600))
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	s := openEditing(t, st, pdftest.Text(1), "")
	path := s.Snapshot().Path
	before := contents(t, path)
	edit(t, s, addHighlight)
	save(t, s, SaveOptions{})
	assert.NotEqual(t, before, contents(t, path))

	edit(t, s, addHighlight)
	hookSync(t, func(_ string, folder bool) error {
		if folder {
			return nil
		}
		return os.WriteFile(path, []byte(theirs), 0o600)
	})
	_, err := s.Save(t.Context(), SaveOptions{})
	assert.Equal(t, CodeChanged, code(err))
	assert.Equal(t, theirs, string(contents(t, path)))
}

func TestAWriteThatHangsOnlyHoldsUpItsOwnFile(t *testing.T) {
	for name, write := range map[string]func(st *Store, s *Session, path string) error{
		"save as": func(_ *Store, s *Session, path string) error {
			_, err := s.Save(t.Context(), SaveOptions{Path: path})
			return err
		},
		"unlocked copy": func(st *Store, s *Session, path string) error {
			_, _, err := st.Unlock(t.Context(), s.ID, UnlockOptions{Copy: true, Path: path})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s, other := openLocked(t, st, ""), openEditing(t, st, pdftest.Text(1), "")
			path, third := filepath.Join(t.TempDir(), "slow.pdf"), filepath.Join(t.TempDir(), "third.pdf")
			for _, name := range []string{path, third} {
				require.NoError(t, os.WriteFile(name, pdftest.Text(2), 0o600))
			}
			writing, answer := make(chan struct{}), make(chan struct{})
			hookSync(t, func(name string, folder bool) error {
				if !folder && filepath.Dir(name) == filepath.Dir(path) {
					close(writing)
					<-answer
				}
				return nil
			})
			written := make(chan error, 1)
			go func() { written <- write(st, s, path) }()
			<-writing
			meanwhile := make(chan struct{})
			go func() {
				defer close(meanwhile)
				_, existing, err := st.Open(t.Context(), third, "")
				assert.NoError(t, err)
				assert.False(t, existing)
				// The file that is being written can't become a second document.
				found, existing, err := st.Open(t.Context(), path, "")
				assert.NoError(t, err)
				assert.True(t, existing && found == s)
				_, err = other.Save(t.Context(), SaveOptions{Path: path})
				assert.Equal(t, CodeInvalid, code(err))
			}()
			await.Next(t, meanwhile, "another file while this one is written")
			close(answer)
			assert.NoError(t, <-written)
			<-meanwhile
			assert.Equal(t, path, st.At(path).Snapshot().Path)
		})
	}
}

// Some drives store a file when it is closed, and only then notice that they have no room.
func TestAFileThatCanNotBeClosedIsNotSaved(t *testing.T) {
	failing := func(file *os.File) error {
		require.NoError(t, file.Truncate(0))
		require.NoError(t, file.Close())
		return syscall.ENOSPC
	}
	t.Cleanup(func() { closeFile, saveInPlace = (*os.File).Close, atomicfile.Save })
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	path := s.Snapshot().Path
	before := contents(t, path)
	edit(t, s, addHighlight)

	closeFile = failing
	for _, target := range []string{"", filepath.Join(t.TempDir(), "new.pdf")} {
		_, err := s.Save(t.Context(), SaveOptions{Path: target})
		assert.Equal(t, CodeSpace, code(err))
		assert.Equal(t, before, contents(t, path))
		assert.Empty(t, leftovers(t, path))
		assert.NoFileExists(t, target)
		assert.True(t, s.Document()["dirty"].(bool))
	}

	locked := openLocked(t, st, "")
	_, _, err := st.Unlock(t.Context(), locked.ID, UnlockOptions{Copy: true})
	assert.Equal(t, CodeSpace, code(err))
	assert.Empty(t, leftovers(t, locked.Snapshot().Path))

	twin := path + ".twin"
	require.NoError(t, os.Link(path, twin))
	saveInPlace = func(path string, _ []byte, _ atomicfile.Options) (string, error) {
		require.NoError(t, os.Truncate(path, 0))
		return "", syscall.ENOSPC
	}
	backups := filepath.Join(os.Getenv("XDG_STATE_HOME"), "dpdf", "backup")
	closeFile = (*os.File).Close
	_, err = s.Save(t.Context(), SaveOptions{Overwrite: true})
	assert.Equal(t, CodeSpace, code(err))
	assert.Equal(t, before, contents(t, path))
	kept, err := os.ReadDir(backups)
	require.NoError(t, err)
	assert.Empty(t, kept)

	closeFile = func(file *os.File) error {
		if file.Name() == path {
			return failing(file)
		}
		return file.Close()
	}
	truncating := saveInPlace
	saveInPlace = func(string, []byte, atomicfile.Options) (string, error) { return "", syscall.ENOSPC }
	_, err = s.Save(t.Context(), SaveOptions{Overwrite: true})
	assert.Equal(t, CodeSpace, code(err))
	assert.Equal(t, before, contents(t, path), "what wasn't harmed isn't written again")
	assert.Empty(t, err.(*Error).Kept)
	saveInPlace = truncating
	_, err = s.Save(t.Context(), SaveOptions{Overwrite: true})
	assert.Equal(t, CodeSpace, code(err))
	kept, readErr := os.ReadDir(backups)
	require.NoError(t, readErr)
	require.Len(t, kept, 1, "neither the new file nor the old one could be written")
	var failed *Error
	require.ErrorAs(t, err, &failed)
	assert.Equal(t, filepath.Join(backups, kept[0].Name(), filepath.Base(path)), failed.Kept)
	assert.Equal(t, before, contents(t, failed.Kept))
	closeFile = (*os.File).Close
	found := foundOriginals(t)
	require.Len(t, found, 1, "the app may end before the user has read it")
	assert.Equal(t, []string{path, failed.Kept}, []string{found[0].Path, found[0].Kept})
}

func TestAFileRenamedOutsideIsSavedUnderItsNewName(t *testing.T) {
	t.Run("one name", func(t *testing.T) {
		st := saveStore(t)
		s := openEditing(t, st, pdftest.Text(1), "")
		old := s.Snapshot().Path
		edit(t, s, addHighlight)
		renamed := filepath.Join(filepath.Dir(old), "renamed.pdf")
		require.NoError(t, os.Rename(old, renamed))
		before := contents(t, renamed)
		assert.Equal(t, renamed, save(t, s, SaveOptions{Path: renamed}).Path)
		assert.NotEqual(t, before, contents(t, renamed))
		assert.NoFileExists(t, old)
		assert.Equal(t, renamed, s.Snapshot().Path)

		locked := openLocked(t, st, "")
		_, _, err := st.Unlock(t.Context(), locked.ID, UnlockOptions{Copy: true, Path: locked.Snapshot().Path})
		assert.Equal(t, CodeInvalid, code(err), "a copy never replaces the document's own file")
	})
	t.Run("two names", func(t *testing.T) {
		st := saveStore(t)
		s, old := linkedDocument(t, st)
		assert.Equal(t, old, save(t, s, SaveOptions{Path: old + ".twin"}).Path, "both names are there")
		edit(t, s, rotateFirst)
		renamed := filepath.Join(filepath.Dir(old), "renamed.pdf")
		require.NoError(t, os.Rename(old, renamed))
		assert.Equal(t, renamed, save(t, s, SaveOptions{Path: renamed}).Path)
		assert.NoFileExists(t, old)
		assert.Equal(t, contents(t, renamed), contents(t, old+".twin"))
	})
}

func linkedDocument(t *testing.T, st *Store) (s *Session, path string) {
	t.Helper()
	s = openEditing(t, st, pdftest.Text(1), "")
	path = s.Snapshot().Path
	require.NoError(t, os.Link(path, path+".twin")) // so it is written in place
	edit(t, s, addHighlight)
	return s, path
}

func TestAFileThatWasPutBackIsStillTheDocuments(t *testing.T) {
	usual := identityOf
	t.Cleanup(func() { saveInPlace, identityOf = atomicfile.Save, usual })
	later := func(path string) { require.NoError(t, os.Chtimes(path, time.Time{}, time.Now().Add(time.Minute))) }
	theirChange := append(pdftest.Text(2), '\n')
	for name, c := range map[string]struct {
		harm          func(path string)
		before, after []byte // from another program
		want          string
	}{
		"damaged":           {harm: func(path string) { require.NoError(t, os.Truncate(path, 0)) }, want: "<nil>"},
		"only its time":     {harm: later, want: "<nil>"},
		"changed by others": {harm: later, after: theirChange, want: CodeChanged},
		"time shown late": {harm: func(path string) {
			old, err := usual(path)
			require.NoError(t, err)
			later(path)
			identityOf = func(path string) (string, error) {
				identityOf = usual
				return old, nil
			}
		}, want: "<nil>"},
		"changed right after": {harm: func(path string) {
			identityOf = func(path string) (string, error) {
				identityOf = usual
				require.NoError(t, os.WriteFile(path, theirChange, 0o600))
				return usual(path)
			}
		}, after: theirChange, want: CodeChanged},
		"their file, damaged":  {harm: func(path string) { require.NoError(t, os.Truncate(path, 0)) }, before: theirChange, want: CodeChanged},
		"their file, its time": {harm: later, before: theirChange, want: CodeChanged},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s, path := linkedDocument(t, st)
			original := contents(t, path)
			if c.before != nil {
				original = c.before
				require.NoError(t, os.WriteFile(path, c.before, 0o600))
			}
			saveInPlace = func(path string, _ []byte, _ atomicfile.Options) (string, error) {
				c.harm(path)
				return "", syscall.ENOSPC
			}
			_, err := s.Save(t.Context(), SaveOptions{Overwrite: c.before != nil})
			require.Equal(t, CodeSpace, code(err))
			if c.after == nil {
				require.Equal(t, original, contents(t, path))
			} else if !bytes.Equal(c.after, contents(t, path)) {
				require.NoError(t, os.WriteFile(path, c.after, 0o600))
			}
			saveInPlace = atomicfile.Save
			_, err = s.Save(t.Context(), SaveOptions{})
			assert.Equal(t, c.want, code(err))
		})
	}
}

func TestAFileChangedWhileItsCopyIsMadeIsNotOverwritten(t *testing.T) {
	st := saveStore(t)
	s, path := linkedDocument(t, st)
	changed := pdftest.Text(2)
	hookSync(t, func(string, bool) error { return os.WriteFile(path, changed, 0o600) })
	_, err := s.Save(t.Context(), SaveOptions{})
	assert.Equal(t, CodeChanged, code(err))
	assert.Equal(t, changed, contents(t, path))
	kept, err := os.ReadDir(filepath.Join(os.Getenv("XDG_STATE_HOME"), "dpdf", "backup"))
	require.NoError(t, err)
	assert.Empty(t, kept)
}

// A slow drive sets the time of a file late, long after it was read or written.
func TestALateFileTimeAloneDoesNotAsk(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, s *Session){
		"before the first save": func(*testing.T, *Session) {},
		"after a save": func(t *testing.T, s *Session) {
			save(t, s, SaveOptions{})
			edit(t, s, addHighlight)
		},
		"a file read from disk": func(t *testing.T, s *Session) {
			file := readFromDisk(t, s, s.base, s.Snapshot().Path)
			t.Cleanup(func() { file.Close() })
		},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, pdftest.Text(3), "")
			edit(t, s, addHighlight)
			prepare(t, s)
			path := s.Snapshot().Path
			later := time.Now().Add(time.Hour)
			require.NoError(t, os.Chtimes(path, later, later))
			save(t, s, SaveOptions{})
			assert.NotEmpty(t, contents(t, path))
		})
	}
}

// A comparison of the content looks at the identity before and after it, so one more of it is two more looks.
func TestALateFileTimeHasTheContentComparedOnce(t *testing.T) {
	looks := func(late bool) (count int) {
		st := saveStore(t)
		s := openEditing(t, st, pdftest.Text(3), "")
		edit(t, s, addHighlight)
		if late {
			later := time.Now().Add(time.Hour)
			require.NoError(t, os.Chtimes(s.Snapshot().Path, later, later))
		}
		real := identityOf
		defer func() { identityOf = real }()
		identityOf = func(path string) (string, error) {
			count++
			return real(path)
		}
		save(t, s, SaveOptions{})
		return count
	}
	assert.Equal(t, looks(false)+2, looks(true))
}

func TestAFileWithOtherContentOfTheSameSizeIsNotOverwritten(t *testing.T) {
	for name, saved := range map[string]bool{"before the first save": false, "after a save": true} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, pdftest.Text(3), "")
			edit(t, s, addHighlight)
			if saved {
				save(t, s, SaveOptions{})
				edit(t, s, addHighlight)
			}
			path := s.Snapshot().Path
			theirs := contents(t, path)
			theirs[len(theirs)/2]++
			require.NoError(t, os.WriteFile(path, theirs, 0o600))
			_, err := s.Save(t.Context(), SaveOptions{})
			assert.Equal(t, CodeChanged, code(err))
			assert.Equal(t, theirs, contents(t, path))
		})
	}
}

func TestAFileThatCanNotBeReadCountsAsChanged(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	edit(t, s, addHighlight)
	path := s.Snapshot().Path
	later := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(path, later, later))
	require.NoError(t, os.Chmod(path, 0o200))
	_, err := s.Save(t.Context(), SaveOptions{})
	assert.Equal(t, CodeChanged, code(err))
}

// What was saved is not kept over a crash, and the opened file is not what the path had since.
func TestAnOlderContentThatCameBackAfterARecoveryIsAskedAbout(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openEditing(t, st, pdftest.Text(3), "")
	path := s.Snapshot().Path
	edit(t, s, addHighlight)
	save(t, s, SaveOptions{})
	edit(t, s, addHighlight)
	s, _ = cameBack(t, st, root)
	require.NoError(t, os.WriteFile(path, pdftest.Text(3), 0o600))
	_, err := s.Save(t.Context(), SaveOptions{})
	assert.Equal(t, CodeChanged, code(err))
	assert.Equal(t, pdftest.Text(3), contents(t, path))
}
