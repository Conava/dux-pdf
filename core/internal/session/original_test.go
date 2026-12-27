package session

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-go/atomicfile"
	"github.com/duxlabs-dev/dux-go/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/filelock"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

func foundOriginals(t *testing.T) (found []*Original) {
	t.Helper()
	var mu sync.Mutex
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		FindOriginals(t.Context(), func(original *Original) {
			mu.Lock()
			defer mu.Unlock()
			found = append(found, original)
		})
	}()
	await.Next(t, ended, "the search to end")
	t.Cleanup(func() {
		for _, original := range found {
			original.Release()
		}
	})
	return found
}

// keptFiles has all files and empty folders below the backup folder, without the marks of copies that the user knows of.
func keptFiles(t *testing.T) (names []string) {
	t.Helper()
	require.NoError(t, filepath.WalkDir(backupFolder(), func(path string, entry os.DirEntry, err error) error {
		require.NoError(t, err)
		name, err := filepath.Rel(backupFolder(), path)
		require.NoError(t, err)
		if entry.Name() == told || entry.Name() == neverTold {
			return nil
		}
		if !entry.IsDir() {
			names = append(names, name)
		} else if below, err := os.ReadDir(path); err == nil && (len(below) == 0 || len(below) == 1 && below[0].Name() == told) && name != "." {
			names = append(names, name+"/")
		}
		return nil
	}))
	return names
}

// leaveCopy is what a save of path leaves when a crash cuts it off.
func leaveCopy(t *testing.T, path, content string) (backup string) {
	t.Helper()
	return leaveCopyAs(t, "1", path, content)
}

func leaveCopyAs(t *testing.T, folder, path, content string) (backup string) {
	t.Helper()
	backup = filepath.Join(backupFolder(), folder, copyName(path))
	require.NoError(t, os.MkdirAll(filepath.Dir(backup), 0o700))
	require.NoError(t, os.WriteFile(backup, []byte(content), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(backup), ".path"), []byte(path), 0o600))
	return backup
}

func TestTheOriginalOfASaveThatACrashCutOffIsFoundUntilItIsTold(t *testing.T) {
	if path := os.Getenv(faultVariable); path != "" {
		s, _, err := childStore(t).Open(t.Context(), path, "")
		require.NoError(t, err)
		require.NoError(t, s.SetMode(Edit))
		edit(t, s, addHighlight)
		saveInPlace = func(path string, _ []byte, _ atomicfile.Options) (string, error) {
			if os.Getenv("DPDF_TEST_CUT") != "" {
				_ = os.Truncate(path, 100)
			}
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
		_, err = s.Save(t.Context(), SaveOptions{})
		t.Fatalf("the save ended: %v", err)
	}
	// The children share the compiled engine.
	st := saveStore(t)
	openData(t, st, pdftest.Text(1))
	path, original := filepath.Join(t.TempDir(), "report.pdf"), pdftest.Text(2)
	crash := func(cut string) {
		t.Helper()
		require.NoError(t, os.WriteFile(path, original, 0o600))
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.timeout=60s")
		cmd.Env = append(os.Environ(), faultVariable+"="+path, engineVariable+"="+compiled, "DPDF_TEST_CUT="+cut)
		out, err := cmd.CombinedOutput()
		var ended *exec.ExitError
		require.ErrorAs(t, err, &ended)
		require.Equal(t, syscall.SIGKILL, ended.Sys().(syscall.WaitStatus).Signal(), string(out))
		require.NotEmpty(t, keptFiles(t))
	}
	require.NoError(t, os.WriteFile(path, original, 0o600))
	require.NoError(t, os.Link(path, path+".twin")) // so it is written in place

	crash("")
	assert.Empty(t, foundOriginals(t), "the file is as it was")
	assert.Empty(t, keptFiles(t))

	for i := range 2 {
		crash("yes")
		for range 2 {
			found := foundOriginals(t)
			require.Len(t, found, 1)
			assert.Equal(t, []string{path, "report.pdf"}, []string{found[0].Path, filepath.Base(found[0].Kept)})
			assert.Equal(t, original, contents(t, found[0].Kept))
			assert.Empty(t, foundOriginals(t), "one window has it")
			found[0].Release()
		}
		told := foundOriginals(t)[0]
		told.Told()
		assert.Empty(t, foundOriginals(t))
		assert.Equal(t, original, contents(t, told.Kept))
		assert.Len(t, keptFiles(t), i+1)
	}
}

func TestTheCopyOfASaveThatRunsIsLeftAlone(t *testing.T) {
	st := saveStore(t)
	s, _ := linkedDocument(t, st)
	t.Cleanup(func() { saveInPlace = atomicfile.Save })
	saveInPlace = func(path string, data []byte, options atomicfile.Options) (string, error) {
		require.NoError(t, os.Truncate(path, 100))
		before := keptFiles(t)
		assert.Len(t, before, 2)
		assert.Empty(t, foundOriginals(t))
		assert.Equal(t, before, keptFiles(t))
		return atomicfile.Save(path, data, options)
	}
	save(t, s, SaveOptions{})
	assert.Empty(t, keptFiles(t))
}

func TestASaveGoesOnWhenTheNoteAboutItsCopyCanNotBeWritten(t *testing.T) {
	st := saveStore(t)
	s, path := linkedDocument(t, st)
	before := contents(t, path)
	hookSync(t, func(name string, _ bool) error {
		if strings.HasPrefix(name, backupFolder()+"/") && strings.Contains(filepath.Base(name), ".path") {
			return syscall.ENOSPC
		}
		return nil
	})
	save(t, s, SaveOptions{})
	assert.NotEqual(t, before, contents(t, path))
	assert.Equal(t, false, s.Document()["dirty"])
	assert.Empty(t, keptFiles(t))
}

func TestACopyIsOnlyDeletedWhenItsFileIsUnharmed(t *testing.T) {
	const good = "the good copy"
	write := func(content string) func(t *testing.T, path, copy string) {
		return func(t *testing.T, path, _ string) { require.NoError(t, os.WriteFile(path, []byte(content), 0o600)) }
	}
	for name, c := range map[string]struct {
		file       string // report.pdf without it
		put        func(t *testing.T, path, copy string)
		kept, told bool
	}{
		"unharmed":                {put: write(good)},
		"unharmed, an odd name":   {file: "\xff.pdf", put: write(good)},
		"cut off, an odd name":    {file: "\xff.pdf", put: write(good[:5]), kept: true, told: true},
		"cut off":                 {put: write(good[:5]), kept: true, told: true},
		"as long, but different":  {put: write(strings.ToUpper(good)), kept: true, told: true},
		"gone":                    {put: func(*testing.T, string, string) {}, kept: true, told: true},
		"a folder in its place":   {put: func(t *testing.T, path, _ string) { require.NoError(t, os.Mkdir(path, 0o700)) }, kept: true, told: true},
		"a pipe in its place":     {put: func(t *testing.T, path, _ string) { require.NoError(t, syscall.Mkfifo(path, 0o600)) }, kept: true, told: true},
		"the copy by another way": {put: func(t *testing.T, path, copy string) { require.NoError(t, os.Symlink(copy, path)) }, kept: true},
		"the copy's second name":  {put: func(t *testing.T, path, copy string) { require.NoError(t, os.Link(copy, path)) }, kept: true},
		"unreadable": {put: func(t *testing.T, path, copy string) {
			if os.Geteuid() == 0 {
				t.Skip("root reads everything")
			}
			write(good)(t, path, copy)
			require.NoError(t, os.Chmod(path, 0))
		}, kept: true, told: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "[state]"))
			if c.file == "" {
				c.file = "report.pdf"
			}
			path := filepath.Join(t.TempDir(), c.file)
			backup := leaveCopy(t, path, good)
			c.put(t, path, backup)
			found := foundOriginals(t)
			if !c.kept {
				assert.Empty(t, keptFiles(t))
			} else {
				assert.Equal(t, good, string(contents(t, backup)))
			}
			if !c.told {
				assert.Empty(t, found)
				return
			}
			require.Len(t, found, 1)
			assert.Equal(t, []string{path, backup}, []string{found[0].Path, found[0].Kept})
			found[0].Told()
			assert.Equal(t, []string{"1/" + filepath.Base(backup)}, keptFiles(t))
		})
	}
}

func TestAFileOnASlowDriveIsToldOnlyWhenItIsKnownToBeDamaged(t *testing.T) {
	for name, c := range map[string]struct {
		content        string
		answers, tells bool
	}{
		"unharmed": {content: "the good copy", answers: true},
		"cut off":  {content: "the g", answers: true, tells: true},
		"never":    {content: "the g"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			path, fine := filepath.Join(t.TempDir(), "slow.pdf"), filepath.Join(t.TempDir(), "fine.pdf")
			leaveCopyAs(t, "1", path, "the good copy")
			leaveCopyAs(t, "2", fine, "good")
			require.NoError(t, os.WriteFile(path, []byte(c.content), 0o600))
			warnings := filepath.Join(t.TempDir(), "log")
			require.NoError(t, log.SetLogFile(warnings))
			t.Cleanup(func() { _ = log.SetLogFile("") })
			answer, limit := make(chan struct{}), answerLimit
			answerLimit = 20 * time.Millisecond
			statFile = func(name string) (os.FileInfo, error) {
				if name == path {
					<-answer
				}
				return os.Stat(name)
			}
			t.Cleanup(func() { statFile, answerLimit = os.Stat, limit })
			ctx, end := context.WithCancel(t.Context())
			defer end()
			told, ended := make(chan *Original, 2), make(chan struct{})
			go func() {
				defer close(ended)
				FindOriginals(ctx, func(original *Original) { told <- original })
			}()
			other := await.Next(t, told, "the other file")
			assert.Equal(t, fine, other.Path, "it doesn't hold up others")
			other.Told()
			// The drive has had its time, and the search still waits for it.
			await.Until(t, func() bool {
				logged, err := os.ReadFile(warnings)
				require.NoError(t, err)
				return len(told) > 0 || strings.Contains(string(logged), "takes long") && goroutine("session.compare(", "[select")
			}, "the search to notice the slow drive")
			assert.Empty(t, told, "nobody knows yet about the slow file")
			if c.answers {
				close(answer)
			} else {
				end()
				defer close(answer)
			}
			await.Next(t, ended, "the search to end")
			close(told)
			var paths []string
			for original := range told {
				paths = append(paths, original.Path)
				original.Release()
			}
			if c.tells {
				assert.Equal(t, []string{path}, paths)
			} else {
				assert.Empty(t, paths)
			}
			statFile = os.Stat
			if c.content == "the g" {
				assert.Equal(t, path, leftFor(t).Path, "the next start tells it")
			} else {
				assert.Equal(t, []string{"2/fine.pdf"}, keptFiles(t))
			}
		})
	}
}

func TestACopyThatWasMovedBackLeavesNothing(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "report.pdf")
	moveBack := func(backup string) { require.NoError(t, os.Rename(backup, path)) }

	moveBack(leaveCopy(t, path, "good"))
	assert.Empty(t, foundOriginals(t))
	assert.Empty(t, keptFiles(t), "before a start")

	require.NoError(t, os.WriteFile(path, []byte("cut"), 0o600))
	backup := leaveCopy(t, path, "good")
	found := foundOriginals(t)
	require.Len(t, found, 1)
	moveBack(backup)
	found[0].Told()
	assert.Empty(t, keptFiles(t), "while the message was there")

	folder := filepath.Dir(backup)
	require.NoError(t, os.Mkdir(folder, 0o700))
	assert.Empty(t, foundOriginals(t))
	assert.DirExists(t, folder, "a save may have just made it")
	require.NoError(t, os.Chtimes(folder, time.Time{}, time.Now().Add(-25*time.Hour)))
	assert.Empty(t, foundOriginals(t))
	assert.Empty(t, keptFiles(t), "after the message")
	assert.Equal(t, "good", string(contents(t, path)))
}

func TestWhatHasNoNoteIsLeftAlone(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	backup := leaveCopy(t, "/gone/report.pdf", "good")
	note := filepath.Join(filepath.Dir(backup), ".path")
	require.NoError(t, os.WriteFile(filepath.Join(backupFolder(), ".inplace-1.orig"), []byte("older"), 0o600))
	require.NoError(t, os.Chtimes(filepath.Dir(backup), time.Time{}, time.Now().Add(-25*time.Hour)))
	require.NoError(t, os.Remove(note))
	want := []string{".inplace-1.orig", "1/report.pdf"}
	assert.Empty(t, foundOriginals(t))
	assert.ElementsMatch(t, want, keptFiles(t))

	// Whoever reads from a pipe waits forever.
	require.NoError(t, syscall.Mkfifo(note, 0o600))
	assert.Empty(t, foundOriginals(t))
	want = append(want, "1/.path")
	assert.ElementsMatch(t, want, keptFiles(t))

	elsewhere := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(elsewhere, "report.pdf"), []byte("theirs"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(elsewhere, ".path"), []byte("/gone/report.pdf"), 0o600))
	require.NoError(t, os.Symlink(elsewhere, filepath.Join(backupFolder(), "2")))
	assert.Empty(t, foundOriginals(t), "a link is no folder of ours")
	assert.ElementsMatch(t, append(want, "2"), keptFiles(t))
}

func TestAGoodSaveOfADamagedFileEndsTheMessageAboutIt(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(path string) // before the good save
		as      string
		told    bool
	}{
		"in place":  {},
		"replaced":  {prepare: func(path string) { require.NoError(t, os.Remove(path+".twin")) }},
		"elsewhere": {as: "other.pdf", told: true},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s, path := linkedDocument(t, st)
			before := contents(t, path)
			restore := func() { closeFile, saveInPlace = (*os.File).Close, atomicfile.Save }
			t.Cleanup(restore)
			saveInPlace = func(path string, _ []byte, _ atomicfile.Options) (string, error) {
				require.NoError(t, os.Truncate(path, 0))
				return "", syscall.ENOSPC
			}
			closeFile = func(file *os.File) error {
				if file.Name() == path {
					require.NoError(t, file.Truncate(0))
					_ = file.Close()
					return syscall.ENOSPC
				}
				return file.Close()
			}
			_, err := s.Save(t.Context(), SaveOptions{})
			var failed *Error
			require.ErrorAs(t, err, &failed)
			require.NotEmpty(t, failed.Kept)
			restore()

			if c.prepare != nil {
				c.prepare(path)
			}
			options := SaveOptions{Overwrite: true}
			if c.as != "" {
				options = SaveOptions{Path: filepath.Join(t.TempDir(), c.as)}
			}
			save(t, s, options)
			found := foundOriginals(t)
			if c.told {
				require.Len(t, found, 1)
				assert.Equal(t, []string{path, failed.Kept}, []string{found[0].Path, found[0].Kept})
			} else {
				assert.Empty(t, found)
			}
			assert.Equal(t, before, contents(t, failed.Kept))
		})
	}
}

func TestACopyHasANameThatCanBeShown(t *testing.T) {
	for path, want := range map[string]string{
		"/a/report.pdf": "report.pdf", "/a/\xff\xfe.pdf": "_.pdf", "/a/.path": "_path", "/a/...": "_..",
		"/a/" + strings.Repeat("\xff", 251) + ".pdf": "_.pdf",
		// some file systems allow only 143 bytes
		"/a/" + strings.Repeat("x", 251) + ".pdf": strings.Repeat("x", 139) + ".pdf",
		"/a/" + strings.Repeat("ä", 125) + ".pdf": strings.Repeat("ä", 69) + ".pdf",
		"/a/x." + strings.Repeat("y", 200):        "x." + strings.Repeat("y", 141),
	} {
		assert.Equal(t, want, copyName(path))
	}
}

func TestTheSearchForOriginalsEndsWithTheApp(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	leaveCopy(t, "/gone/report.pdf", "good")
	answer := make(chan struct{})
	ctx, end := context.WithCancel(t.Context())
	statFile = func(string) (os.FileInfo, error) {
		end()
		<-answer
		return nil, os.ErrNotExist
	}
	FindOriginals(ctx, func(*Original) { t.Error("nobody is there to be told") })
	close(answer)
	statFile = os.Stat
	assert.Len(t, foundOriginals(t), 1, "the next start finds it")
}

// leftFor is the only original that a start finds.
func leftFor(t *testing.T) *Original {
	t.Helper()
	found := foundOriginals(t)
	require.Len(t, found, 1)
	return found[0]
}

func TestAnOriginalGoesBackIntoItsFile(t *testing.T) {
	const good = "the good copy"
	write := func(content string) func(t *testing.T, path, copy string) {
		return func(t *testing.T, path, _ string) { require.NoError(t, os.WriteFile(path, []byte(content), 0o600)) }
	}
	nothing := func(*testing.T, string, string) {}
	for name, c := range map[string]struct {
		file     string // report.pdf without it
		put      func(t *testing.T, path, copy string)
		meantime func(t *testing.T, path, copy string) // after it was found
		code     string
		replaced string // is kept
		stays    bool   // the copy
	}{
		"cut off":           {put: write(good[:5]), replaced: good[:5]},
		"an odd name":       {file: "\xff.pdf", put: write("cut"), replaced: "cut"},
		"newer and longer":  {put: write(good + " and more"), replaced: good + " and more"},
		"gone":              {put: nothing},
		"a link to nothing": {put: func(t *testing.T, path, _ string) { require.NoError(t, os.Symlink("target.pdf", path)) }},
		"mended meanwhile":  {put: write("cut"), meantime: write(good)},
		"the copy linked meanwhile": {put: nothing, stays: true, meantime: func(t *testing.T, path, copy string) {
			require.NoError(t, os.Symlink(copy, path))
		}},
		"a folder in its place": {code: CodeInvalid, put: func(t *testing.T, path, _ string) { require.NoError(t, os.Mkdir(path, 0o700)) }},
		"a pipe in its place":   {code: CodeInvalid, put: func(t *testing.T, path, _ string) { require.NoError(t, syscall.Mkfifo(path, 0o600)) }},
		"without its folder":    {code: CodeNoFolder, file: "gone/report.pdf", put: nothing},
		"write-protected": {code: CodeAccess, put: func(t *testing.T, path, copy string) {
			if os.Geteuid() == 0 {
				t.Skip("root writes everything")
			}
			write("cut")(t, path, copy)
			require.NoError(t, os.Chmod(path, 0o400))
		}},
		"the copy moved away": {code: CodeNotFound, put: write("cut"), meantime: func(t *testing.T, _, copy string) {
			require.NoError(t, os.Rename(copy, filepath.Join(t.TempDir(), "mine.pdf")))
		}},
		"a pipe in place of the copy": {code: CodeNotFound, put: write("cut"), meantime: func(t *testing.T, _, copy string) {
			require.NoError(t, os.Remove(copy))
			require.NoError(t, syscall.Mkfifo(copy, 0o600))
		}},
		"on a drive that doesn't answer": {code: "TIMEOUT", put: write("cut"), meantime: func(t *testing.T, path, _ string) {
			answer, limit := make(chan struct{}), answerLimit
			answerLimit = 50 * time.Millisecond
			statFile = func(name string) (os.FileInfo, error) {
				<-answer
				return os.Stat(name)
			}
			t.Cleanup(func() {
				close(answer)
				answerLimit = limit
			})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "[state]"))
			t.Cleanup(func() { statFile = os.Stat })
			if c.file == "" {
				c.file = "report.pdf"
			}
			path := filepath.Join(t.TempDir(), c.file)
			backup := leaveCopy(t, path, good)
			c.put(t, path, backup)
			original := leftFor(t)
			if c.meantime != nil {
				c.meantime(t, path, backup)
			}
			look := func() (content []byte) {
				if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
					content, _ = os.ReadFile(path)
				}
				return content
			}
			before := look()
			restored := make(chan error, 1)
			go func() { restored <- NewStore(Config{}).Restore(t.Context(), original) }()
			err := await.Next(t, restored, "the restore to end")
			syncFile, statFile = (*os.File).Sync, os.Stat

			if c.code != "" {
				require.Equal(t, c.code, code(err), "%v", err)
				original.Release()
				assert.Empty(t, original.Replaced)
				assert.Equal(t, before, look(), "the file is as it was")
				if c.code != CodeNotFound {
					assert.ElementsMatch(t, []string{"1/.path", "1/" + filepath.Base(backup)}, keptFiles(t))
					assert.Equal(t, good, string(contents(t, backup)))
					leftFor(t)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, good, string(contents(t, path)))
			assert.Empty(t, foundOriginals(t), "nothing is left to tell")
			switch kept := keptFiles(t); {
			case c.stays:
				assert.Equal(t, []string{"1/report.pdf"}, kept)
				assert.Empty(t, original.Replaced)
			case c.replaced == "":
				assert.Empty(t, kept)
				assert.Empty(t, original.Replaced)
			default:
				require.Len(t, kept, 1)
				assert.Equal(t, filepath.Join(backupFolder(), kept[0]), original.Replaced)
				assert.Equal(t, filepath.Base(backup), filepath.Base(kept[0]))
				assert.Equal(t, c.replaced, string(contents(t, original.Replaced)))
			}
		})
	}
}

func TestAFileThatGetsItsOriginalBackKeepsItsLinksAndMode(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "report.pdf")
	leaveCopy(t, path, "good")
	require.NoError(t, os.WriteFile(path, []byte("cut off"), 0o600))
	require.NoError(t, os.Chmod(path, 0o664))
	require.NoError(t, os.Link(path, path+".twin"))
	before, err := os.Stat(path)
	require.NoError(t, err)

	require.NoError(t, NewStore(Config{}).Restore(t.Context(), leftFor(t)))
	assert.Equal(t, "good", string(contents(t, path+".twin")))
	after, err := os.Stat(path)
	require.NoError(t, err)
	assert.True(t, os.SameFile(before, after))
	assert.Equal(t, before.Mode(), after.Mode())
}

func TestAFailedRestoreLosesNeitherVersion(t *testing.T) {
	const good, cut = "the good copy", "newer, or cut"
	for name, failures := range map[string]int{"put back": 1, "not even that": 2} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			t.Cleanup(func() { closeFile = (*os.File).Close })
			path := filepath.Join(t.TempDir(), "report.pdf")
			leaveCopy(t, path, good)
			require.NoError(t, os.WriteFile(path, []byte(cut), 0o600))
			original := leftFor(t)
			left := failures
			closeFile = func(file *os.File) error {
				if file.Name() != path || left == 0 {
					return file.Close()
				}
				left--
				require.NoError(t, file.Truncate(3))
				_ = file.Close()
				return syscall.ENOSPC
			}
			err := NewStore(Config{}).Restore(t.Context(), original)
			assert.Equal(t, CodeSpace, code(err))
			var failed *Error
			require.ErrorAs(t, err, &failed)
			assert.Equal(t, map[int]string{2: original.Kept}[failures], failed.Kept, "named when the file is damaged now")
			original.Release()
			var versions []string
			for _, name := range keptFiles(t) {
				if filepath.Base(name) == "report.pdf" {
					versions = append(versions, string(contents(t, filepath.Join(backupFolder(), name))))
				}
			}
			if failures == 1 {
				assert.Equal(t, cut, string(contents(t, path)))
				assert.Equal(t, []string{good}, versions)
			} else {
				assert.ElementsMatch(t, []string{good, cut}, versions)
			}
			closeFile = (*os.File).Close
			require.NoError(t, NewStore(Config{}).Restore(t.Context(), leftFor(t)))
			assert.Equal(t, good, string(contents(t, path)))
		})
	}
}

func TestWhatAnotherProgramWritesDuringARestoreStays(t *testing.T) {
	const good, cut, theirs = "the good copy", "newer, or cut", "theirs, the newest"
	write := func(t *testing.T, path string) { require.NoError(t, os.WriteFile(path, []byte(theirs), 0o600)) }
	renameOver := func(t *testing.T, path string) {
		write(t, path+".new")
		require.NoError(t, os.Rename(path+".new", path))
	}
	for name, c := range map[string]struct {
		gone      bool // before
		writing   bool // it happens once the original is written, otherwise when the old content is kept
		reserving bool // or while space is reserved
		plain     bool // the file system can only rename with replacing
		bare      bool // and has no hard links
		do        func(t *testing.T, path string)
		fail      error
		code      string
	}{
		"written before":                     {do: write},
		"renamed over it before":             {do: renameOver},
		"written meanwhile":                  {writing: true, do: write},
		"renamed over it":                    {writing: true, do: renameOver},
		"created":                            {gone: true, writing: true, do: write},
		"written while reserving":            {reserving: true, do: write},
		"written, and a full disk":           {reserving: true, do: write, fail: syscall.ENOSPC, code: CodeSpace},
		"written meanwhile, and a full disk": {writing: true, do: write, fail: syscall.ENOSPC, code: CodeSpace},
		"created, plain file system":         {gone: true, writing: true, plain: true, do: write},
		"created, bare file system":          {gone: true, writing: true, plain: true, bare: true, do: write},
		"created, and a full disk":           {gone: true, writing: true, do: write, fail: syscall.ENOSPC, code: CodeSpace},
		"a pipe before": {do: func(t *testing.T, path string) {
			require.NoError(t, os.Remove(path))
			require.NoError(t, syscall.Mkfifo(path, 0o600))
		}},
		"a link before": {do: func(t *testing.T, path string) {
			write(t, path+".other")
			require.NoError(t, os.Remove(path))
			require.NoError(t, os.Symlink(path+".other", path))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			path := filepath.Join(t.TempDir(), "report.pdf")
			backup := leaveCopy(t, path, good)
			if !c.gone {
				require.NoError(t, os.WriteFile(path, []byte(cut), 0o600))
				require.NoError(t, os.Link(path, path+".twin"))
			}
			original, done := leftFor(t), false
			if c.plain {
				renameNew = func(int, string, int, string, uint) error { return syscall.EINVAL }
			}
			if c.bare {
				linkNew = func(string, string) error { return syscall.EPERM }
			}
			fallocate = func(fd int, mode uint32, from, size int64) error {
				if c.reserving {
					done = true
					c.do(t, path)
				}
				return cmp.Or(c.fail, unix.Fallocate(fd, mode, from, size))
			}
			if c.writing {
				fallocate = func(int, uint32, int64, int64) error { return syscall.EOPNOTSUPP }
			}
			t.Cleanup(func() { renameNew, linkNew, fallocate = unix.Renameat2, os.Link, unix.Fallocate })
			hookSync(t, func(name string, folder bool) error {
				now := name == backupFolder()
				if c.writing {
					now = !folder && filepath.Dir(name) == filepath.Dir(path)
				}
				if !now || done || c.reserving {
					return nil
				}
				done = true
				c.do(t, path)
				return c.fail
			})
			restored := make(chan error, 1)
			go func() { restored <- NewStore(Config{}).Restore(t.Context(), original) }()
			assert.Equal(t, cmp.Or(c.code, CodeChanged), code(await.Next(t, restored, "the restore to end")))
			original.Release()
			require.True(t, done)
			putBack := c.writing && !c.gone && c.fail != nil
			info, err := os.Stat(path)
			require.NoError(t, err)
			if info.Mode().IsRegular() && !putBack {
				assert.Equal(t, theirs, string(contents(t, path)))
			}
			assert.Equal(t, good, string(contents(t, backup)))
			leftFor(t)
			for _, name := range leftovers(t, path) {
				assert.NotContains(t, name, ".tmp")
			}
			if c.gone {
				return
			}
			if strings.HasPrefix(name, "written") && !putBack {
				assert.Equal(t, theirs, string(contents(t, path+".twin")))
			} else {
				assert.Equal(t, cut, string(contents(t, path+".twin")), "the replaced file has another name")
			}
			var replaced []string
			for _, name := range keptFiles(t) {
				if !strings.HasPrefix(name, "1/") {
					replaced = append(replaced, string(contents(t, filepath.Join(backupFolder(), name))))
				}
			}
			switch {
			case putBack:
				assert.Equal(t, []string{theirs}, replaced)
			case c.writing:
				assert.Equal(t, []string{cut}, replaced)
			default:
				assert.Empty(t, replaced, "nothing was written")
			}
		})
	}
}

func TestWhatAnotherProgramWritesBeforeTheOldContentGoesBackStays(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "report.pdf")
	backup := leaveCopy(t, path, "the good copy")
	write := func(content string) { require.NoError(t, os.WriteFile(path, []byte(content), 0o600)) }
	write("cut")
	failed := false
	hookSync(t, func(name string, folder bool) error {
		switch {
		case name == path && !failed:
			failed = true
			write("theirs")
			return syscall.EIO
		case failed && !folder && strings.HasPrefix(name, backupFolder()):
			write("theirs, newer")
		}
		return nil
	})
	assert.Equal(t, CodeChanged, code(NewStore(Config{}).Restore(t.Context(), leftFor(t))))
	assert.Equal(t, "theirs, newer", string(contents(t, path)))
	assert.Equal(t, "the good copy", string(contents(t, backup)))
	var versions []string
	for _, name := range keptFiles(t) {
		if !strings.HasPrefix(name, "1/") {
			versions = append(versions, string(contents(t, filepath.Join(backupFolder(), name))))
		}
	}
	assert.ElementsMatch(t, []string{"cut", "theirs"}, versions)
}

func TestTheLogSaysWhenAnotherNameOfTheFileStaysChanged(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path, file := filepath.Join(t.TempDir(), "report.pdf"), filepath.Join(t.TempDir(), "log")
	require.NoError(t, log.SetLogFile(file))
	t.Cleanup(func() { _ = log.SetLogFile("") })
	leaveCopy(t, path, "good")
	require.NoError(t, os.WriteFile(path, []byte("cut"), 0o600))
	require.NoError(t, os.Link(path, path+".twin"))
	written := false
	hookSync(t, func(name string, _ bool) error {
		switch {
		case name != path:
			return nil
		case written:
			return syscall.EIO
		}
		written = true
		require.NoError(t, os.WriteFile(path+".new", []byte("theirs"), 0o600))
		return os.Rename(path+".new", path)
	})
	assert.Equal(t, CodeChanged, code(NewStore(Config{}).Restore(t.Context(), leftFor(t))))
	assert.Contains(t, string(contents(t, file)), "another name of "+path)
}

func TestAFileThatDidNotGetItsOriginalBackIsStillTheDocuments(t *testing.T) {
	st := saveStore(t)
	s, path := linkedDocument(t, st)
	leaveCopy(t, path, string(pdftest.Text(3)))
	failed := false
	closeFile = func(file *os.File) error {
		_ = file.Close()
		if file.Name() == path && !failed {
			failed = true
			return syscall.ENOSPC
		}
		return nil
	}
	t.Cleanup(func() { closeFile = (*os.File).Close })
	assert.Equal(t, CodeSpace, code(st.Restore(t.Context(), leftFor(t))))
	save(t, s, SaveOptions{})
}

func TestAFullDiskLeavesTheFileThatWouldGetItsOriginalBack(t *testing.T) {
	if full := os.Getenv(faultVariable); full != "" {
		require.NoError(t, syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""))
		both := t.TempDir()
		state, files := filepath.Join(both, "state"), filepath.Join(both, "files")
		t.Setenv("XDG_STATE_HOME", state)
		good, cut := bytes.Repeat([]byte("good"), 100_000), bytes.Repeat([]byte("cut"), 50_000)
		disk := map[string]string{"of the file": files, "of the copies": state, "of both, once the old content is kept": both}[full]
		require.NoError(t, os.MkdirAll(disk, 0o700))
		require.NoError(t, syscall.Mount("tmpfs", disk, "tmpfs", 0, "size=1m"))
		t.Cleanup(func() { _ = syscall.Unmount(disk, syscall.MNT_DETACH) })
		path := filepath.Join(files, "report.pdf")
		leaveCopy(t, path, string(good))
		require.NoError(t, os.MkdirAll(files, 0o700))
		require.NoError(t, os.WriteFile(path, cut, 0o600))
		if disk != both {
			fillDisk(t, filepath.Join(disk, "x"))
		} else {
			fallocate = func(int, uint32, int64, int64) error { return syscall.EOPNOTSUPP }
			filled := false
			hookSync(t, func(name string, _ bool) error {
				if name == backupFolder() && !filled {
					filled = true
					fillDisk(t, filepath.Join(disk, "x"))
				}
				return nil
			})
		}

		original := leftFor(t)
		var failed *Error
		require.ErrorAs(t, NewStore(Config{}).Restore(t.Context(), original), &failed)
		assert.Equal(t, []string{CodeSpace, ""}, []string{failed.Code(), failed.Kept})
		original.Release()
		assert.Equal(t, cut, contents(t, path))
		assert.ElementsMatch(t, []string{"1/.path", "1/report.pdf"}, keptFiles(t))
		require.NoError(t, os.Remove(filepath.Join(disk, "filler")))
		require.NoError(t, NewStore(Config{}).Restore(t.Context(), leftFor(t)))
		assert.Equal(t, good, contents(t, path))
		return
	}
	for _, full := range []string{"of the file", "of the copies", "of both, once the old content is kept"} {
		t.Run(full, func(t *testing.T) {
			out, err := child(t, "TestAFullDiskLeavesTheFileThatWouldGetItsOriginalBack", full).CombinedOutput()
			if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOSPC) {
				t.Skip("user namespaces aren't allowed here")
			}
			require.NoError(t, err, string(out))
			require.Contains(t, string(out), "--- PASS")
		})
	}
}

func TestACrashWhileAnOriginalGoesBackLosesNothing(t *testing.T) {
	if path := os.Getenv(faultVariable); path != "" {
		syncFile = func(file *os.File) error {
			if filepath.Dir(file.Name()) != filepath.Dir(path) {
				return file.Sync()
			}
			_ = file.Truncate(4)
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
		t.Fatalf("it ended: %v", NewStore(Config{}).Restore(t.Context(), leftFor(t)))
	}
	for name, before := range map[string]string{"damaged": "newer, or cut", "gone": ""} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			path := filepath.Join(t.TempDir(), "report.pdf")
			backup := leaveCopy(t, path, "the good copy")
			if before != "" {
				require.NoError(t, os.WriteFile(path, []byte(before), 0o600))
			}
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestACrashWhileAnOriginalGoesBackLosesNothing$", "-test.timeout=60s")
			cmd.Env = append(os.Environ(), faultVariable+"="+path, "TMPDIR="+t.TempDir()) // a killed test leaves its folder
			out, err := cmd.CombinedOutput()
			var ended *exec.ExitError
			require.ErrorAs(t, err, &ended)
			require.Equal(t, syscall.SIGKILL, ended.Sys().(syscall.WaitStatus).Signal(), string(out))
			var partial []string
			if before == "" {
				require.NoFileExists(t, path, "half a file under its name")
			} else {
				partial = []string{before, "the "}
				require.Equal(t, "the ", string(contents(t, path)))
				replaced, err := filepath.Glob(filepath.Join(backupFolder(), "[0-9]*", "report.pdf"))
				require.NoError(t, err)
				require.Len(t, replaced, 2)
				replaced = slices.DeleteFunc(replaced, func(name string) bool { return name == backup })
				assert.Contains(t, string(out), replaced[0], "the log says where the replaced content is")
			}

			original := leftFor(t)
			assert.Equal(t, backup, original.Kept)
			require.NoError(t, NewStore(Config{}).Restore(t.Context(), original))
			assert.Equal(t, "the good copy", string(contents(t, path)))
			var versions []string
			for _, name := range keptFiles(t) {
				versions = append(versions, string(contents(t, filepath.Join(backupFolder(), name))))
			}
			assert.ElementsMatch(t, partial, versions)
		})
	}
}

func TestAnOpenDocumentKeepsItsChangesWhenItsFileGetsItsOriginalBack(t *testing.T) {
	st := saveStore(t)
	s, path := linkedDocument(t, st)
	good := pdftest.Text(3)
	leaveCopy(t, path, string(good))
	original := leftFor(t)

	writing, goOn := make(chan struct{}), make(chan struct{})
	hookSync(t, func(name string, _ bool) error {
		if name == path {
			close(writing)
			<-goOn
		}
		return nil
	})
	restored := make(chan error, 1)
	go func() { restored <- st.Restore(t.Context(), original) }()
	select {
	case <-writing:
	case err := <-restored:
		t.Fatalf("nothing was written: %v", err)
	}
	edited := make(chan struct{})
	go func() {
		defer close(edited)
		edit(t, s, addHighlight)
		openData(t, st, pdftest.Text(1))
	}()
	await.Next(t, edited, "an edit while the original goes back")
	close(goOn)
	require.NoError(t, <-restored)
	<-edited
	syncFile = (*os.File).Sync

	assert.Equal(t, good, contents(t, path))
	assert.Equal(t, true, s.Document()["dirty"])
	_, err := s.Save(t.Context(), SaveOptions{})
	assert.Equal(t, CodeChanged, code(err))
	assert.Equal(t, good, contents(t, path))
	save(t, s, SaveOptions{Overwrite: true})
}

func TestAnOriginalDoesNotGoBackWhileItsFileIsInUse(t *testing.T) {
	st := saveStore(t)
	s, path := linkedDocument(t, st)
	leaveCopy(t, path, string(pdftest.Text(3)))
	original, before := leftFor(t), contents(t, path)
	refused := func(want string) {
		t.Helper()
		assert.Equal(t, want, code(st.Restore(t.Context(), original)))
		assert.Equal(t, before, contents(t, path))
	}

	usual := patience
	patience = func() time.Duration { return 50 * time.Millisecond }
	t.Cleanup(func() { patience = usual })
	require.NoError(t, filelock.Do(lockName(path), patience(), func() error {
		refused(CodeChanged)
		return nil
	}))
	// a file too large for memory
	readFromDisk(t, s, s.Snapshot().State.Pages[0].Source, path)
	refused(CodeIO)
}

func TestAnOriginalNeverGoesIntoALookAlike(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home+"/st\xff")
	folder := t.TempDir()
	names := []string{"caf\xe9.pdf", "caf\xe8.pdf", "caf\ufffd.pdf", "caf%E9.pdf"}
	for _, name := range names {
		require.NoError(t, os.WriteFile(filepath.Join(folder, name), []byte("cut"), 0o600))
	}
	path := filepath.Join(folder, names[0])
	kept := leaveCopy(t, path, "good")
	for _, home := range []string{home + "/st\ufffd", home + "/st%FF"} {
		t.Setenv("XDG_STATE_HOME", home)
		leaveCopy(t, path, "good")
	}
	t.Setenv("XDG_STATE_HOME", home+"/st\xff")

	original := leftFor(t)
	assert.Equal(t, []string{path, kept}, []string{original.Path, original.Kept})
	require.NoError(t, CheckKept(kept))
	for _, other := range []string{home + "/st\ufffd", home + "/st%FF", "file://" + home + "/st%FF"} {
		assert.Equal(t, CodeNotFound, code(CheckKept(other+"/dpdf/backup/1/caf_.pdf")), other)
	}

	require.NoError(t, saveStore(t).Restore(t.Context(), original))
	for i, name := range names {
		assert.Equal(t, i == 0, string(contents(t, filepath.Join(folder, name))) == "good", "%q", name)
	}
}

func TestOnlyWhatIsKeptIsFoundByItsPath(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	backup := leaveCopy(t, "/docs/report.pdf", "good")
	secret := filepath.Join(t.TempDir(), "report.pdf")
	require.NoError(t, os.WriteFile(secret, nil, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(backupFolder(), "..", "report.pdf"), nil, 0o600))
	require.NoError(t, os.Symlink(filepath.Dir(secret), filepath.Join(backupFolder(), "2")))

	require.NoError(t, CheckKept(backup))
	for _, path := range []string{
		"", "/", "report.pdf", secret, "/elsewhere/1/report.pdf", filepath.Dir(backup), backupFolder(),
		backupFolder() + "/../report.pdf", filepath.Dir(backup) + "/../../report.pdf",
		filepath.Dir(backup) + "/gone.pdf", backupFolder() + "/2/report.pdf",
	} {
		assert.Equal(t, CodeNotFound, code(CheckKept(path)), path)
	}
}
