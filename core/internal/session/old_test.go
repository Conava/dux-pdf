package session

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-go/atomicfile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

const day = 24 * time.Hour

// pass makes everything in the backup folder older.
func pass(t *testing.T, time time.Duration) {
	t.Helper()
	times := map[string]unix.Timespec{}
	var paths []string
	folder, err := filepath.EvalSymlinks(backupFolder())
	require.NoError(t, err)
	require.NoError(t, filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		require.NoError(t, err)
		info, err := entry.Info()
		require.NoError(t, err)
		paths = append(paths, path)
		times[path] = unix.NsecToTimespec(info.ModTime().Add(-time).UnixNano())
		return nil
	}))
	for _, path := range paths {
		require.NoError(t, unix.UtimesNanoAt(unix.AT_FDCWD, path, []unix.Timespec{times[path], times[path]}, unix.AT_SYMLINK_NOFOLLOW))
	}
}

func TestACopyIsDeletedAMonthAfterTheUserKnewOfIt(t *testing.T) {
	const cut = "the g"
	for name, c := range map[string]struct {
		know func(t *testing.T, original *Original) // of a copy that was made long before
		kept string
	}{
		"told": {kept: "the good copy", know: func(_ *testing.T, original *Original) { original.Told() }},
		"replaced": {kept: cut, know: func(t *testing.T, original *Original) {
			require.NoError(t, NewStore(Config{}).Restore(t.Context(), original))
			original.ToldReplaced()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			path := filepath.Join(t.TempDir(), "report.pdf")
			require.NoError(t, os.WriteFile(path, []byte(cut), 0o600))
			leaveCopy(t, path, "the good copy")
			pass(t, 1000*day)
			original := leftFor(t)
			assert.Empty(t, foundOriginals(t))
			original.Release()
			c.know(t, leftFor(t))

			for _, days := range []time.Duration{0, 29} {
				pass(t, days*day)
				assert.Empty(t, foundOriginals(t))
				kept := keptFiles(t)
				require.Len(t, kept, 1)
				assert.Equal(t, c.kept, string(contents(t, filepath.Join(backupFolder(), kept[0]))))
			}
			pass(t, 2*day)
			assert.Empty(t, foundOriginals(t))
			left, err := os.ReadDir(backupFolder())
			require.NoError(t, err)
			assert.Empty(t, left)
			assert.FileExists(t, path)
		})
	}
}

func TestACopyOfAnOlderVersionIsDeletedAMonthAfterItsFolderChanged(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	backup := leaveCopyAs(t, "2718281828", "/docs/report.pdf", "good")
	single := filepath.Join(backupFolder(), ".inplace-3141592653.orig")
	require.NoError(t, os.WriteFile(single, []byte("good"), 0o600))
	pass(t, 100*day)
	require.NoError(t, os.Remove(filepath.Join(filepath.Dir(backup), ".path"))) // as those versions did
	pass(t, 29*day)
	assert.Empty(t, foundOriginals(t))
	assert.Equal(t, []string{"2718281828/report.pdf"}, keptFiles(t))
	pass(t, 31*day)
	require.NoError(t, os.WriteFile(backup, []byte("with notes"), 0o600))
	assert.Empty(t, foundOriginals(t))
	assert.Equal(t, []string{"2718281828/report.pdf"}, keptFiles(t), "somebody works with it")
	pass(t, 31*day)
	assert.Empty(t, foundOriginals(t))
	assert.Empty(t, keptFiles(t))
}

func TestAClockThatIsPutFarAheadDeletesNoCopy(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "report.pdf")
	require.NoError(t, os.WriteFile(path, []byte("cut"), 0o600))
	leaveCopy(t, path, "the good copy")
	leftFor(t).Told()
	// Every file looks older by as much as the clock is ahead.
	pass(t, 1000*day)
	assert.Empty(t, foundOriginals(t))
	assert.Len(t, keptFiles(t), 1, "the first start with the wrong time")
	pass(t, 29*day)
	assert.Empty(t, foundOriginals(t))
	assert.Len(t, keptFiles(t), 1, "the month counts from that start")
	pass(t, 2*day)
	assert.Empty(t, foundOriginals(t))
	assert.Empty(t, keptFiles(t))
}

// pass with a negative time dates everything into the future, as it looks once a clock that was ahead is right again.
func TestACopyGoesAMonthAfterTheClockIsRightAgain(t *testing.T) {
	for name, c := range map[string]func(t *testing.T){
		"one start with the clock ahead": func(t *testing.T) {
			leftFor(t).Told()
			pass(t, 2*day)
			pass(t, 1000*day)
			assert.Empty(t, foundOriginals(t))
			pass(t, -1000*day)
		},
		"made and told while it was ahead": func(t *testing.T) {
			leftFor(t).Told()
			pass(t, -1000*day)
		},
		"made while it was ahead, told afterwards": func(t *testing.T) {
			pass(t, -1000*day)
			leftFor(t).Told()
			pass(t, 2*day)
		},
		"started while it was ahead, made before": func(t *testing.T) {
			leftFor(t).Told()
			// What a start with the clock ahead leaves: only the mark has the wrong time.
			later := time.Now().Add(1000 * day)
			require.NoError(t, os.Chtimes(toldPath(filepath.Join(backupFolder(), "1")), later, later))
			pass(t, 2*day)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			path := filepath.Join(t.TempDir(), "report.pdf")
			require.NoError(t, os.WriteFile(path, []byte("cut"), 0o600))
			leaveCopy(t, path, "the good copy")
			c(t)
			assert.Empty(t, foundOriginals(t))
			assert.Len(t, keptFiles(t), 1)
			pass(t, 29*day)
			assert.Empty(t, foundOriginals(t))
			assert.Len(t, keptFiles(t), 1, "not a month yet")
			pass(t, 2*day)
			assert.Empty(t, foundOriginals(t))
			assert.Empty(t, keptFiles(t))
		})
	}
}

func TestACopyOfAnOlderVersionStaysAMonthWhenTheClockIsFarAhead(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	backup := leaveCopyAs(t, "2718281828", "/docs/report.pdf", "good")
	require.NoError(t, os.Remove(filepath.Join(filepath.Dir(backup), ".path")))
	require.NoError(t, os.WriteFile(filepath.Join(backupFolder(), ".inplace-3141592653.orig"), []byte("good"), 0o600))
	for _, ahead := range []time.Duration{1000 * day, -1000 * day} {
		pass(t, 2*day)
		pass(t, ahead)
		assert.Empty(t, foundOriginals(t))
		assert.Len(t, keptFiles(t), 2, "%v", ahead)
	}
	pass(t, 29*day)
	assert.Empty(t, foundOriginals(t))
	assert.Len(t, keptFiles(t), 2)
	pass(t, 2*day)
	assert.Empty(t, foundOriginals(t))
	assert.Empty(t, keptFiles(t))
}

func TestAReplacedVersionThatSomebodyWentOnWithStays(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "report.pdf")
	require.NoError(t, os.WriteFile(path, []byte("newer"), 0o600))
	leaveCopy(t, path, "good")
	original := leftFor(t)
	require.NoError(t, NewStore(Config{}).Restore(t.Context(), original))
	original.ToldReplaced()
	pass(t, day)
	_, err := atomicfile.Save(original.Replaced, []byte("with notes"), atomicfile.Options{})
	require.NoError(t, err)
	pass(t, 60*day)
	assert.Empty(t, foundOriginals(t))
	assert.Equal(t, "with notes", string(contents(t, original.Replaced)))
}

func TestWhatIsNotAnOldCopyOfOursIsNeverDeleted(t *testing.T) {
	const good = "the good copy"
	elsewhere := func(t *testing.T, folder string) string {
		other := filepath.Join(t.TempDir(), "other")
		require.NoError(t, os.Rename(folder, other))
		return other
	}
	for name, change := range map[string]func(t *testing.T, path, backup string){
		"changed since": func(t *testing.T, _, backup string) {
			require.NoError(t, os.WriteFile(backup, []byte("with notes"), 0o600))
		},
		"saved anew since": func(t *testing.T, _, backup string) {
			_, err := atomicfile.Save(backup, []byte("with notes"), atomicfile.Options{})
			require.NoError(t, err)
		},
		"renamed": func(t *testing.T, _, backup string) {
			require.NoError(t, os.Rename(backup, filepath.Join(filepath.Dir(backup), "mine.pdf")))
		},
		"next to something else": func(t *testing.T, _, backup string) {
			require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(backup), "notes.txt"), nil, 0o600))
		},
		"next to a folder": func(t *testing.T, _, backup string) {
			require.NoError(t, os.Mkdir(filepath.Join(filepath.Dir(backup), "mine"), 0o700))
		},
		"a link in place of its folder": func(t *testing.T, _, backup string) {
			pass(t, 60*day)
			require.NoError(t, os.Symlink(elsewhere(t, filepath.Dir(backup)), filepath.Dir(backup)))
		},
		"a link in place of the backup folder": func(t *testing.T, _, backup string) {
			require.NoError(t, os.Symlink(elsewhere(t, backupFolder()), backupFolder()))
		},
		"a link in place of the copy": func(t *testing.T, _, backup string) {
			require.NoError(t, os.Symlink(elsewhere(t, backup), backup))
		},
		"a folder with another name": func(t *testing.T, _, backup string) {
			require.NoError(t, os.Rename(filepath.Dir(backup), filepath.Join(backupFolder(), "mine")))
		},
		"a folder of the user": func(t *testing.T, _, backup string) {
			require.NoError(t, os.RemoveAll(filepath.Dir(backup)))
			folder := filepath.Join(backupFolder(), "2024")
			require.NoError(t, os.Mkdir(folder, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(folder, "report.pdf"), []byte("theirs"), 0o644))
			require.NoError(t, os.Chmod(folder, 0o755))
			require.NoError(t, os.Chmod(filepath.Join(folder, "report.pdf"), 0o644))
		},
		"single files": func(t *testing.T, _, backup string) {
			require.NoError(t, os.RemoveAll(filepath.Dir(backup)))
			for _, name := range []string{"report.pdf", ".inplace-mine.orig", "1.pdf", "123"} {
				require.NoError(t, os.WriteFile(filepath.Join(backupFolder(), name), nil, 0o600))
			}
			require.NoError(t, os.Symlink("report.pdf", filepath.Join(backupFolder(), ".inplace-1.orig")))
			require.NoError(t, os.Mkdir(filepath.Join(backupFolder(), ".inplace-2.orig"), 0o700))
		},
		"the file by a link": func(t *testing.T, path, backup string) {
			require.NoError(t, os.Remove(path))
			require.NoError(t, os.Symlink(backup, path))
		},
		"on a drive that doesn't answer": func(t *testing.T, _, _ string) {
			answer, limit := make(chan struct{}), answerLimit
			answerLimit = 50 * time.Millisecond
			statFile = func(string) (os.FileInfo, error) { <-answer; return nil, fs.ErrNotExist }
			t.Cleanup(func() { close(answer); statFile, answerLimit = os.Stat, limit })
		},
		"in the future, as the clock was put back": func(t *testing.T, _, _ string) { pass(t, -100*day) },
		"told while the clock was wrong": func(t *testing.T, _, backup string) {
			long := time.Now().Add(-1000 * day)
			require.NoError(t, os.Chtimes(toldPath(filepath.Dir(backup)), long, long))
		},
		"in use": func(t *testing.T, _, backup string) {
			folder, err := os.Open(filepath.Dir(backup))
			require.NoError(t, err)
			t.Cleanup(func() { folder.Close() })
			require.NoError(t, unix.Flock(int(folder.Fd()), unix.LOCK_EX|unix.LOCK_NB))
		},
		"where files can't be locked": func(t *testing.T, _, _ string) {
			lockFile = func(int, int) error { return unix.ENOLCK }
			t.Cleanup(func() { lockFile = unix.Flock })
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			path := filepath.Join(t.TempDir(), "report.pdf")
			require.NoError(t, os.WriteFile(path, []byte("cut"), 0o600))
			backup := leaveCopy(t, path, good)
			pass(t, day)
			leftFor(t).Told()
			pass(t, day)
			change(t, path, backup)
			pass(t, 60*day)
			before := treeOf(t, backupFolder())
			assert.Empty(t, foundOriginals(t))
			assert.Equal(t, before, treeOf(t, backupFolder()))
		})
	}
}

// treeOf has the content of all files below a folder, also through links.
func treeOf(t *testing.T, folder string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	entries, err := os.ReadDir(folder)
	require.NoError(t, err)
	for _, entry := range entries {
		path := filepath.Join(folder, entry.Name())
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			tree[entry.Name()+"/"] = ""
			for name, content := range treeOf(t, path) {
				tree[entry.Name()+"/"+name] = content
			}
			continue
		}
		tree[entry.Name()] = string(contents(t, path))
	}
	return tree
}

// Another window starts at every step of a save that fails, long after it began by the clock, which was put forward.
func TestAStartLeavesTheCopyOfASaveThatRuns(t *testing.T) {
	for name, withNote := range map[string]bool{"with a note": true, "without one": false} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s, path := linkedDocument(t, st)
			before := contents(t, path)
			starts := 0
			start := func() {
				starts++
				pass(t, 60*day)
				assert.Empty(t, foundOriginals(t))
			}
			hookSync(t, func(name string, folder bool) error {
				if !strings.HasPrefix(name, backupFolder()+"/") {
					return nil
				}
				start()
				if !withNote && !folder && strings.Contains(filepath.Base(name), ".path") {
					return syscall.ENOSPC
				}
				return nil
			})
			saveInPlace = func(path string, _ []byte, _ atomicfile.Options) (string, error) {
				require.NoError(t, os.Truncate(path, 10))
				start()
				return "", syscall.EIO
			}
			t.Cleanup(func() { saveInPlace = atomicfile.Save })
			_, err := s.Save(t.Context(), SaveOptions{})
			assert.Equal(t, CodeIO, code(err))
			assert.GreaterOrEqual(t, starts, 3)
			assert.Equal(t, before, contents(t, path), "it was put back from the copy")
			assert.Empty(t, keptFiles(t))
		})
	}
}

func TestAStartLeavesWhatARestoreReplaces(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "report.pdf")
	require.NoError(t, os.WriteFile(path, []byte("newer"), 0o600))
	leaveCopy(t, path, "good")
	started := false
	hookSync(t, func(name string, _ bool) error {
		if name != path || started {
			return nil
		}
		started = true
		pass(t, 60*day)
		assert.Empty(t, foundOriginals(t))
		return syscall.EIO
	})
	assert.Equal(t, CodeIO, code(NewStore(Config{}).Restore(t.Context(), leftFor(t))))
	require.True(t, started)
	assert.Equal(t, "newer", string(contents(t, path)))
}

func TestWindowsThatStartWhileOthersSaveLoseNothing(t *testing.T) {
	st := saveStore(t)
	var documents []*Session
	for range 3 {
		s, _ := linkedDocument(t, st)
		documents = append(documents, s)
	}
	for i := range 20 {
		folder := "9" + string(rune('0'+i%10)) + string(rune('0'+i/10))
		leaveCopyAs(t, folder, "/docs/report.pdf", "good")
		markTold(filepath.Join(backupFolder(), folder, "report.pdf"))
	}
	pass(t, 31*day)
	done := make(chan struct{})
	var starts, saves sync.WaitGroup
	for range 3 {
		starts.Go(func() {
			for {
				FindOriginals(t.Context(), func(original *Original) {
					t.Errorf("%s isn't damaged", original.Path)
					original.Release()
				})
				select {
				case <-done:
					return
				default:
				}
			}
		})
	}
	for _, s := range documents {
		saves.Go(func() {
			for range 5 {
				if _, err := s.Edit(t.Context(), Mutation{BaseRev: s.Snapshot().Rev}, []byte(strings.ReplaceAll(addHighlight, "P0", s.Snapshot().State.Pages[0].ID))); err != nil {
					t.Error(err)
				}
				if _, err := s.Save(t.Context(), SaveOptions{}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	saves.Wait()
	close(done)
	starts.Wait()
	assert.Empty(t, keptFiles(t))
}

func TestOldCopiesAreDeletedFromAFullDisk(t *testing.T) {
	if os.Getenv(faultVariable) != "" {
		require.NoError(t, syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""))
		state := t.TempDir()
		t.Setenv("XDG_STATE_HOME", state)
		require.NoError(t, syscall.Mount("tmpfs", state, "tmpfs", 0, "size=1m"))
		t.Cleanup(func() { _ = syscall.Unmount(state, syscall.MNT_DETACH) })
		path := filepath.Join(t.TempDir(), "report.pdf")
		leaveCopy(t, path, "good")
		fillDisk(t, filepath.Join(state, "x"))
		leftFor(t).Told()
		assert.Empty(t, foundOriginals(t))
		assert.Equal(t, []string{"1/report.pdf"}, keptFiles(t))
		pass(t, 31*day)
		assert.Empty(t, foundOriginals(t))
		assert.Empty(t, keptFiles(t))
		return
	}
	out, err := child(t, t.Name(), "full").CombinedOutput()
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOSPC) {
		t.Skip("user namespaces aren't allowed here")
	}
	require.NoError(t, err, string(out))
	require.Contains(t, string(out), "--- PASS")
}

// failed is a save that leaves damaged in the file.
func failed(t *testing.T, s *Session, o SaveOptions, damaged string) *Error {
	t.Helper()
	o.Overwrite = true
	var target string
	saveInPlace = func(path string, _ []byte, _ atomicfile.Options) (string, error) {
		target = path
		require.NoError(t, os.WriteFile(path, []byte(damaged), 0o600))
		return "", syscall.EIO
	}
	closeFile = func(file *os.File) error {
		defer file.Close()
		if file.Name() != target {
			return nil
		}
		require.NoError(t, file.Truncate(0))
		_, err := file.WriteAt([]byte(damaged), 0)
		require.NoError(t, err)
		return syscall.EIO
	}
	_, err := s.Save(t.Context(), o)
	closeFile, saveInPlace = (*os.File).Close, atomicfile.Save
	var damage *Error
	require.ErrorAs(t, err, &damage)
	require.NotEmpty(t, damage.Kept)
	return damage
}

func TestSavesOfAFileThatFailOneAfterTheOtherGiveOneMessage(t *testing.T) {
	st := saveStore(t)
	s, path := linkedDocument(t, st)
	good := contents(t, path)
	first := failed(t, s, SaveOptions{}, "first")
	second := failed(t, s, SaveOptions{}, "second")
	assert.Equal(t, first.Kept, second.Kept, "the second copy is one of the damaged file")
	third := failed(t, s, SaveOptions{}, "")
	assert.Equal(t, first.Kept, third.Kept)

	original := leftFor(t)
	assert.Equal(t, []string{path, first.Kept}, []string{original.Path, original.Kept})
	assert.Equal(t, good, contents(t, original.Kept))
	var later []string
	for _, kept := range original.Later {
		later = append(later, string(contents(t, kept)))
	}
	assert.Equal(t, []string{"first", "second"}, later)
	original.Release()

	original = leftFor(t)
	require.NoError(t, NewStore(Config{}).Restore(t.Context(), original))
	assert.Equal(t, good, contents(t, path))
	original.ToldReplaced()
	assert.Empty(t, foundOriginals(t))
	for _, kept := range original.Later {
		assert.FileExists(t, kept, "the user may still want it")
	}
	pass(t, 31*day)
	assert.Empty(t, foundOriginals(t))
	assert.Empty(t, keptFiles(t))
}

func TestAVersionOfAnotherProgramIsTheOriginalOfASaveThatFailsAfterIt(t *testing.T) {
	st := saveStore(t)
	s, path := linkedDocument(t, st)
	first := failed(t, s, SaveOptions{}, "first")
	require.NoError(t, os.WriteFile(path, []byte("theirs"), 0o600))
	second := failed(t, s, SaveOptions{}, "second")
	assert.Equal(t, "theirs", string(contents(t, second.Kept)))
	original := leftFor(t)
	assert.Equal(t, []string{first.Kept, second.Kept}, append([]string{original.Kept}, original.Later...))
}

func TestCopiesOfTheSameFileAreToldTogether(t *testing.T) {
	const good, cut = "the good copy", "cut"
	// leave is what a save by this name leaves that a crash cuts off.
	leave := func(t *testing.T, folder, path string) string {
		t.Helper()
		content := contents(t, path)
		backup := leaveCopyAs(t, folder, path, string(content))
		require.NoError(t, os.Remove(filepath.Join(filepath.Dir(backup), ".path")))
		note, err := writeNote(backup, path, "")
		require.NoError(t, err)
		require.NoError(t, note.Close())
		return backup
	}
	for name, c := range map[string]struct {
		second  func(t *testing.T, path string) string // name
		between string
		clock   time.Duration
		end     string
		later   []string
		none    bool
	}{
		"the same name":               {between: cut, end: "cut again", later: []string{cut}},
		"a hard link":                 {between: cut, end: "cut again", later: []string{cut}, second: func(_ *testing.T, path string) string { return path + ".twin" }},
		"a link":                      {between: cut, end: "cut again", later: []string{cut}, second: linkTo},
		"the clock put back":          {between: cut, end: "cut again", later: []string{cut}, clock: -100 * day},
		"nothing left of it":          {between: "", end: "cut again"},
		"it is still in the file":     {between: cut, end: cut},
		"it is the same as the first": {between: good, end: cut},
		"the file is the original":    {between: cut, end: good, later: []string{cut}},
		"all are the file":            {between: good, end: good, none: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			path := filepath.Join(t.TempDir(), "report.pdf")
			write := func(content string) { require.NoError(t, os.WriteFile(path, []byte(content), 0o600)) }
			write(good)
			require.NoError(t, os.Link(path, path+".twin"))
			first := leave(t, "2", path)
			pass(t, c.clock)
			write(c.between)
			second := path
			if c.second != nil {
				second = c.second(t, path)
			}
			leave(t, "1", second)
			write(c.end)
			// two windows
			var mu sync.Mutex
			var found []*Original
			var starts sync.WaitGroup
			for range 2 {
				starts.Go(func() {
					FindOriginals(t.Context(), func(original *Original) {
						mu.Lock()
						defer mu.Unlock()
						found = append(found, original)
					})
				})
			}
			starts.Wait()
			if c.none {
				assert.Empty(t, found)
				assert.Empty(t, keptFiles(t))
				return
			}
			require.Len(t, found, 1)
			assert.Equal(t, []string{path, first}, []string{found[0].Path, found[0].Kept})
			var later []string
			for _, kept := range found[0].Later {
				later = append(later, string(contents(t, kept)))
			}
			assert.Equal(t, c.later, later)
			found[0].Told()
			assert.Empty(t, foundOriginals(t))
			assert.Len(t, keptFiles(t), 1+len(c.later), "both are kept")
		})
	}
}

func linkTo(t *testing.T, path string) string {
	t.Helper()
	link := filepath.Join(t.TempDir(), "link.pdf")
	require.NoError(t, os.Symlink(path, link))
	return link
}

func TestAnotherCopyWaitsWhileAWindowHasAMessageAboutItsFile(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "report.pdf")
	require.NoError(t, os.WriteFile(path, []byte("cut"), 0o600))
	first := leaveCopyAs(t, "1", path, "good")
	message := leftFor(t)
	pass(t, day)
	second := leaveCopyAs(t, "2", path, "cut before")
	assert.Empty(t, foundOriginals(t))
	message.Release()
	original := leftFor(t)
	assert.Equal(t, []string{first, second}, append([]string{original.Kept}, original.Later...))
}

func TestACompleteSaveInAnotherWindowEndsTheMessage(t *testing.T) {
	readable := string(pdftest.Text(3))
	for name, c := range map[string]struct {
		as      func(t *testing.T, path string) string // what the other window calls the file
		late    bool                                   // it opens the damaged file
		prepare func(t *testing.T, other *Session, path string)
		tells   bool
	}{
		"opened before":          {},
		"by its other name":      {as: func(_ *testing.T, path string) string { return path + ".twin" }},
		"by a link":              {as: linkTo},
		"after a name went away": {as: linkTo, prepare: func(t *testing.T, _ *Session, path string) { require.NoError(t, os.Remove(path+".twin")) }},
		"opened after":           {late: true, tells: true},
		"with other pages": {tells: true, prepare: func(t *testing.T, other *Session, path string) {
			edit(t, other, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+path+`"}}`)
		}},
		"read while it is open": {tells: true, prepare: func(t *testing.T, other *Session, path string) {
			readFromDisk(t, other, other.base, path+".copy")
		}},
		"next to a copy it knows nothing of": {tells: true, prepare: func(t *testing.T, _ *Session, path string) {
			leaveCopy(t, path, "another program's")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s, path := linkedDocument(t, st)
			good := contents(t, path)
			require.NoError(t, os.WriteFile(path+".copy", good, 0o600))
			window, _ := testStore(t)
			as := path
			if c.as != nil {
				as = c.as(t, path)
			}
			open := func() *Session {
				other, _, err := window.Open(t.Context(), as, "")
				require.NoError(t, err)
				require.NoError(t, other.SetMode(Edit))
				return other
			}
			var other *Session
			if !c.late {
				other = open()
			}
			kept := failed(t, s, SaveOptions{}, readable).Kept
			if c.late {
				other = open()
			}
			if c.prepare != nil {
				c.prepare(t, other, path)
			}
			edit(t, other, addHighlight)
			save(t, other, SaveOptions{Overwrite: true})
			found := foundOriginals(t)
			assert.Equal(t, good, contents(t, kept))
			if c.tells {
				require.Len(t, found, 1)
				return
			}
			assert.Empty(t, found)
			pass(t, 31*day)
			assert.Empty(t, foundOriginals(t))
			assert.Empty(t, keptFiles(t))
		})
	}
}

func TestADocumentReadDuringASaveDoesNotEndTheMessageAboutIt(t *testing.T) {
	st := saveStore(t)
	s, path := linkedDocument(t, st)
	window, _ := testStore(t)
	usual := identityOf
	t.Cleanup(func() { identityOf = usual })
	identityOf = func(name string) (string, error) {
		identityOf = usual
		failed(t, s, SaveOptions{}, string(pdftest.Text(3)))
		return usual(name)
	}
	other, _, err := window.Open(t.Context(), path, "")
	require.NoError(t, err)
	require.NoError(t, other.SetMode(Edit))
	edit(t, other, addHighlight)
	_, err = other.Save(t.Context(), SaveOptions{})
	assert.Equal(t, CodeChanged, code(err))
	save(t, other, SaveOptions{Overwrite: true})
	leftFor(t)
}

func TestTheSessionThatDamagedAFileEndsTheMessageByAnyOfItsNames(t *testing.T) {
	for name, as := range map[string]func(t *testing.T, path string) string{
		"a hard link": func(_ *testing.T, path string) string { return path + ".twin" },
		"a link":      linkTo,
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s, _ := linkedDocument(t, st)
			target := filepath.Join(t.TempDir(), "target.pdf")
			require.NoError(t, os.WriteFile(target, pdftest.Text(2), 0o600))
			require.NoError(t, os.Link(target, target+".twin"))
			failed(t, s, SaveOptions{Path: target}, "cut")
			save(t, s, SaveOptions{Path: as(t, target), Overwrite: true})
			assert.Empty(t, foundOriginals(t))
			assert.Len(t, keptFiles(t), 1)
		})
	}
}

func TestADocumentThatCameBackEndsTheMessageWhenItIsSaved(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	state := os.Getenv("XDG_STATE_HOME")
	s, path := linkedDocument(t, st)
	save(t, s, SaveOptions{})
	edit(t, s, addHighlight)
	failed(t, s, SaveOptions{}, "cut")
	next := keepingStore(t, root)
	t.Setenv("XDG_STATE_HOME", state)
	back, _, err := next.Recover(t.Context(), leftBy(t, st, next, root), nil, true)
	require.NoError(t, err)
	require.Equal(t, path, back.Snapshot().Path)
	leftFor(t).Release()
	save(t, back, SaveOptions{Overwrite: true})
	assert.Empty(t, foundOriginals(t))
}

func TestAMessageThatACompleteSaveEndedPutsNothingBack(t *testing.T) {
	st := saveStore(t)
	s, path := linkedDocument(t, st)
	window, _ := testStore(t)
	other, _, err := window.Open(t.Context(), path, "")
	require.NoError(t, err)
	require.NoError(t, other.SetMode(Edit))
	failed(t, s, SaveOptions{}, "cut")
	message := leftFor(t)
	edit(t, other, addHighlight)
	save(t, other, SaveOptions{Overwrite: true})
	saved := contents(t, path)
	pass(t, 31*day)
	assert.Empty(t, foundOriginals(t))
	assert.Len(t, keptFiles(t), 1, "the message is still open")
	assert.Equal(t, CodeChanged, code(st.Restore(t.Context(), message)))
	assert.Equal(t, saved, contents(t, path))
	message.Told()
	assert.Empty(t, foundOriginals(t))
	assert.True(t, slices.Equal(saved, contents(t, path)))
}

// The user never heard of these copies, so no time makes them old.
func TestACopyThatNobodyToldTheUserAboutStays(t *testing.T) {
	const newer = "newer and whole"
	restoring := func(t *testing.T, fail func(file *os.File) error) string {
		path := filepath.Join(t.TempDir(), "report.pdf")
		leaveCopy(t, path, "good")
		require.NoError(t, os.WriteFile(path, []byte(newer), 0o600))
		original := leftFor(t)
		t.Cleanup(func() { closeFile = (*os.File).Close })
		closeFile = func(file *os.File) error {
			if file.Name() != path {
				return file.Close()
			}
			return fail(file)
		}
		func() {
			defer func() { _ = recover() }()
			_ = NewStore(Config{}).Restore(t.Context(), original)
		}()
		original.Release()
		closeFile = (*os.File).Close
		return path
	}
	for name, lose := range map[string]func(t *testing.T){
		"a crash while the original is put back": func(t *testing.T) {
			restoring(t, func(file *os.File) error {
				_ = file.Truncate(3)
				panic("crash")
			})
		},
		"a disk that fails twice while the original is put back": func(t *testing.T) {
			left := 2
			restoring(t, func(file *os.File) error {
				if left == 0 {
					return file.Close()
				}
				left--
				_ = file.Truncate(3)
				_ = file.Close()
				return syscall.EIO
			})
		},
		"a restore whose answer nobody read": func(t *testing.T) {
			restoring(t, (*os.File).Close)
		},
		"a save that was cut off before its note": func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "report.pdf")
			require.NoError(t, os.WriteFile(path, []byte(newer), 0o600))
			_, inUse, err := copyAside(path)
			require.NoError(t, err)
			require.NoError(t, inUse.Close())
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			lose(t)
			for range 2 {
				pass(t, 100*day)
				for _, original := range foundOriginals(t) {
					original.Told()
				}
			}
			var kept []string
			for _, name := range keptFiles(t) {
				kept = append(kept, string(contents(t, filepath.Join(backupFolder(), name))))
			}
			assert.Equal(t, []string{newer}, kept)
		})
	}
}

func TestAFolderWithoutItsCopyGoes(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "report.pdf")
	require.NoError(t, os.WriteFile(path, []byte("newer"), 0o600))
	backup, inUse, err := copyAside(path)
	require.NoError(t, err)
	require.NoError(t, inUse.Close())
	require.NoError(t, os.Remove(backup)) // as a crash while it is deleted
	pass(t, 2*day)
	assert.Empty(t, foundOriginals(t))
	left, err := os.ReadDir(backupFolder())
	require.NoError(t, err)
	assert.Empty(t, left)
}
