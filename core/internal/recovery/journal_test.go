package recovery

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

// stuckReader is a disk that doesn't answer.
type stuckReader struct{ answer chan struct{} }

func (r stuckReader) ReadAt(p []byte, _ int64) (int, error) {
	<-r.answer
	return len(p), nil
}

func TestNoChangeWaitsForTheDisk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		stuck := stuckReader{make(chan struct{})}
		source := Source{Reader: stuck, Size: 10}
		j := Open(root).Begin(testStart(), source, "", unexpected(t))
		for range 1000 {
			j.Append(title("a"), nil)
			j.Append(insertion("s2", "p9"), &source)
			j.Draft(1, []jsontext.Value{jsontext.Value(`{}`)})
			j.Clean(true)
		}
		close(stuck.answer)
		j.Remove()
		left, err := os.ReadDir(root)
		require.NoError(t, err)
		require.Empty(t, left)
	})
}

func TestClosingGivesUpOnAStuckDisk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stuck := stuckReader{make(chan struct{})}
		j := Open(t.TempDir()).Begin(testStart(), Source{Reader: stuck, Size: 10}, "", unexpected(t))
		started := time.Now()
		j.Close()
		require.Equal(t, endPatience, time.Since(started)) //nolint:forbidigo // the virtual clock of synctest
		close(stuck.answer)
		<-j.done
	})
}

func TestAFolderThatCannotBeWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "recovery")
		require.NoError(t, os.WriteFile(root, nil, 0o600))
		var failures []error
		j := Open(root).Begin(testStart(), inMemory(basePDF), "", func(err error) { failures = append(failures, err) })
		source := inMemory(secretPDF)
		want := []Entry{title("a"), insertion("s2", "p9"), title("b"), title("c")}
		sum := sumOf([]byte(secretPDF))
		for _, entry := range want {
			j.Append(entry, &source)
			await.Pass(retryPeriod)
		}
		want[1].Source = &sum
		require.Len(t, failures, 1)
		require.ErrorIs(t, failures[0], syscall.ENOTDIR)

		require.NoError(t, os.Remove(root))
		want = append(want, title("d"), title("e"))
		await.Pass(time.Hour)
		require.NoDirExists(t, root, "nothing is tried until something changes")
		require.NoError(t, os.WriteFile(root, nil, 0o600))
		j.Append(want[4], nil)
		synctest.Wait()
		require.NoError(t, os.Remove(root))
		j.Append(want[5], nil)
		synctest.Wait()
		require.NoDirExists(t, root, "the last try was a moment ago")
		await.Pass(retryPeriod)
		// The process ends here without closing anything.
		folders, err := os.ReadDir(root)
		require.NoError(t, err)
		require.Len(t, folders, 1)
		k := &Folder{folder: folder{path: filepath.Join(root, folders[0].Name())}}
		opened := k.waiting()
		got, err := opened.Read("")
		require.NoError(t, err)
		require.Equal(t, want, got.Entries)
		require.Len(t, failures, 1)
		j.Remove()
	})
}

func TestAFailureDoesNotNameTheInsertedFile(t *testing.T) {
	// Reading from a folder fails, and the error of the system has its path.
	path := filepath.Join(t.TempDir(), secretFile)
	require.NoError(t, os.Mkdir(path, 0o700))
	file, err := os.Open(path)
	require.NoError(t, err)
	defer file.Close()
	failed := make(chan error, 1)
	j := Open(t.TempDir()).Begin(testStart(), inMemory(basePDF), "secret", func(err error) { failed <- err })
	defer j.Remove()
	j.Append(insertion("s2", "p9"), &Source{Reader: file, Size: 10})
	err = <-failed
	require.ErrorIs(t, err, syscall.EISDIR)
	require.NotContains(t, err.Error(), secretFile)
}

const fullDisk = "DPDF_TEST_FULL_DISK"

func TestAFullDiskLosesNothingOnceThereIsSpace(t *testing.T) { onSmallDisk(t, fillAndFree) }

func TestAFullDiskIsNotFilledAgainByEveryTry(t *testing.T) {
	onSmallDisk(t, func(t *testing.T, root string) {
		tryOnAFullDisk(t, root, "")
		tryOnAFullDisk(t, root, "secret")
	})
}

func TestAnOlderStateThanTheLastSaveDoesNotComeBackFromAFullDisk(t *testing.T) {
	onSmallDisk(t, func(t *testing.T, root string) {
		folder := filepath.Join(root, "recovery")
		failures := 0
		j := Open(folder).Begin(testStart(), inMemory(basePDF), "", func(error) { failures++ })
		j.Append(title("a"), nil)
		synctest.Wait()
		filler := fill(t, root, 0)
		long := strings.Repeat("b", 60<<10)
		saved := Entry{Record: doc.Record{Action: doc.ActionSaved, Rev: 2}, Saved: &Saved{Path: "/home/me/a.pdf"}}
		j.Append(title(long), nil)
		synctest.Wait()
		require.Equal(t, 1, failures)
		j.Append(saved, nil)
		j.Clean(true)
		await.Pass(retryMost)
		marks := func() []string {
			found, err := filepath.Glob(filepath.Join(folder, "*", cleanFile))
			require.NoError(t, err)
			return found
		}
		require.Len(t, marks(), 1)
		j.Append(title("c"), nil)
		await.Pass(retryMost)
		require.Len(t, marks(), 1, "the change before the save isn't unsaved")

		require.NoError(t, os.Remove(filler))
		j.Append(title("d"), nil)
		j.Close()
		got, err := readAgain(t, folder, "")
		require.NoError(t, err)
		require.Equal(t, []Entry{title("a"), title(long), saved, title("c"), title("d")}, got.Entries)
	})
}

func TestAnEditDuringASaveComesBackFromADiskThatIsFullAfterIt(t *testing.T) {
	onSmallDisk(t, func(t *testing.T, root string) {
		folder := filepath.Join(root, "recovery")
		failures := 0
		j := Open(folder).Begin(testStart(), inMemory(basePDF), "", func(error) { failures++ })
		j.Append(title("saved"), nil)
		j.Append(title("typed during the save"), nil)
		synctest.Wait()
		fill(t, root, 0)
		// too long for what is left of the log's last block
		saved := &Saved{Path: pathname.Path("/" + strings.Repeat("a", 60<<10))}
		j.Append(Entry{Record: doc.Record{Action: doc.ActionSaved, Rev: 1}, Saved: saved}, nil)
		synctest.Wait()
		require.Equal(t, 1, failures)
		j.Close()
		got, err := readAgain(t, folder, "")
		require.NoError(t, err)
		require.Equal(t, []Entry{title("saved"), title("typed during the save")}, got.Entries)
	})
}

// onSmallDisk runs the test again in a child process that has a disk of its own.
func onSmallDisk(t *testing.T, test func(t *testing.T, root string)) {
	if root := os.Getenv(fullDisk); root != "" {
		require.NoError(t, syscall.Mount("tmpfs", root, "tmpfs", 0, "size=2m"))
		synctest.Test(t, func(t *testing.T) { test(t, root) })
		return
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v", "-test.timeout=5m")
	cmd.Env = append(os.Environ(), fullDisk+"="+t.TempDir())
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
	out, err := cmd.CombinedOutput()
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOSPC) {
		t.Skip("user namespaces aren't allowed here")
	}
	require.NoError(t, err, string(out))
	require.Contains(t, string(out), "--- PASS")
}

// fill leaves only so many bytes free.
func fill(t *testing.T, root string, free int64) string {
	t.Helper()
	filler, err := os.Create(filepath.Join(root, "filler"))
	require.NoError(t, err)
	defer filler.Close()
	_, err = io.Copy(filler, bytes.NewReader(make([]byte, 4<<20)))
	require.ErrorIs(t, err, syscall.ENOSPC)
	size, err := filler.Seek(0, io.SeekEnd)
	require.NoError(t, err)
	require.NoError(t, filler.Truncate(size-free))
	return filler.Name()
}

type countedReader struct {
	io.ReaderAt
	reads int
}

func (r *countedReader) ReadAt(p []byte, at int64) (int, error) {
	r.reads++
	return r.ReaderAt.ReadAt(p, at)
}

func tryOnAFullDisk(t *testing.T, root, password string) {
	const size = 300 << 10
	content := bytes.Repeat([]byte("abc"), size/3)
	failures := 0
	folder := filepath.Join(root, "recovery")
	var j *Journal
	// stays full, then has space: only the first try and the last one copy.
	copies := func(source *countedReader, free int64, begin func()) {
		t.Helper()
		filler := fill(t, root, free)
		before := freeSpace(t, root)
		begin()
		synctest.Wait()
		once := source.reads
		require.NotZero(t, once)
		for range 3 {
			require.GreaterOrEqual(t, freeSpace(t, root), before-16<<10, "what was copied is gone again")
			await.Pass(retryMost)
			j.Append(title("a"), nil)
			synctest.Wait()
			require.Equal(t, once, source.reads)
		}
		require.NoError(t, os.Remove(filler))
		await.Pass(retryMost)
		j.Append(title("b"), nil)
		synctest.Wait()
		require.Greater(t, source.reads, once)
	}

	base := &countedReader{ReaderAt: bytes.NewReader(content)}
	copies(base, 100<<10, func() {
		j = Open(folder).Begin(testStart(), Source{base, size}, password, func(error) { failures++ })
		j.Append(title("a"), nil)
	})
	inserted := &countedReader{ReaderAt: bytes.NewReader(content)}
	copies(inserted, 100<<10, func() { j.Append(insertion("s2", "p9"), &Source{inserted, size}) })
	// The file fits, but the entry that names it doesn't.
	large := insertion("s3", "p10")
	large.Record.Op.(*doc.PagesInsert).Origin.Range = strings.Repeat("1,", 30<<10)
	next := &countedReader{ReaderAt: bytes.NewReader(content)}
	copies(next, size+20<<10, func() { j.Append(large, &Source{next, size}) })

	require.Equal(t, 1, failures)
	j.Close()
	claimed := claimOne(t, folder)
	_, err := claimed.Read(password)
	require.NoError(t, err)
	for _, id := range []string{"s1", "s2", "s3"} {
		kept, err := claimed.Source(id)
		require.NoError(t, err)
		require.Equal(t, content, bytesOf(t, kept))
	}
	require.NoError(t, os.RemoveAll(folder))
}

func freeSpace(t *testing.T, root string) int64 {
	t.Helper()
	var disk syscall.Statfs_t
	require.NoError(t, syscall.Statfs(root, &disk))
	return int64(disk.Bavail) * disk.Bsize
}

func fillAndFree(t *testing.T, root string) {
	var failures []error
	j := Open(root).Begin(testStart(), inMemory(basePDF), "", func(err error) { failures = append(failures, err) })
	long := strings.Repeat("a", 60<<10)
	want := []Entry{title("a"), title("b" + long), title("c" + long), title("d")}
	j.Append(want[0], nil)
	synctest.Wait()
	require.Empty(t, failures)

	filler := fill(t, root, 32<<10) // half of the next change
	j.Append(want[1], nil)
	synctest.Wait()
	require.Len(t, failures, 1)
	require.ErrorIs(t, failures[0], syscall.ENOSPC)
	logs, err := filepath.Glob(filepath.Join(root, "*", logFile))
	require.NoError(t, err)
	require.Len(t, framesOf(t, filepath.Dir(logs[0])), 2, "half a change was cut off")
	j.Append(want[2], nil)
	synctest.Wait()

	require.NoError(t, os.Remove(filler))
	await.Pass(retryPeriod)
	j.Append(want[3], nil)
	j.Close()
	got, err := readAgain(t, root, "")
	require.NoError(t, err)
	require.Equal(t, want, got.Entries)
	require.Len(t, failures, 1)
}

func TestNothingComesBackWhileNothingIsUnsaved(t *testing.T) {
	drafted := []jsontext.Value{jsontext.Value(`{"type":"meta.set"}`)}
	for name, tt := range map[string]struct {
		do   func(j *Journal)
		back bool
	}{
		"saved":              {func(j *Journal) { j.Clean(true) }, false},
		"changed after that": {func(j *Journal) { j.Clean(true); j.Append(title("b"), nil) }, true},
		"drafted after that": {func(j *Journal) { j.Clean(true); j.Draft(2, drafted) }, true},
		"draft given up":     {func(j *Journal) { j.Clean(true); j.Draft(2, drafted); j.Draft(2, nil); j.Clean(true) }, false},
		"dirty again":        {func(j *Journal) { j.Clean(true); j.Clean(false) }, true},
		"removed":            {func(j *Journal) { j.Remove() }, false},
		"removed, then more": {func(j *Journal) { j.Remove(); j.Append(title("b"), nil); j.Clean(false) }, false},
	} {
		// Once written in one go, once each step by itself.
		for _, slowly := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					root := t.TempDir()
					j := Open(root).Begin(testStart(), inMemory(basePDF), "", unexpected(t))
					j.Append(title("a"), nil)
					if slowly {
						synctest.Wait()
					}
					tt.do(j)
					j.Close()
					claimed := Open(root).Claim(50)
					if tt.back {
						require.Len(t, claimed, 1)
						claimed[0].Release()
						return
					}
					require.Empty(t, claimed)
					left, err := os.ReadDir(root)
					require.NoError(t, err)
					require.Empty(t, left)
				})
			})
		}
	}
}

func TestAChangeIsNeverWrittenNextToTheMarkForClean(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		j := Open(root).Begin(testStart(), inMemory(basePDF), "", unexpected(t))
		j.Clean(true)
		synctest.Wait()
		marks := func() []string {
			found, err := filepath.Glob(filepath.Join(root, "*", cleanFile))
			require.NoError(t, err)
			return found
		}
		require.Len(t, marks(), 1)
		stuck := stuckReader{make(chan struct{})}
		j.Append(insertion("s2", "p9"), &Source{Reader: stuck, Size: 10})
		synctest.Wait()
		require.Empty(t, marks())
		close(stuck.answer)
		j.Close()
	})
}

func TestTheLogEndsWithAnEntryOverTheLimits(t *testing.T) {
	huge := title(strings.Repeat("a", maxFrame))
	big := Source{Reader: strings.NewReader(""), Size: maxInMemory + 1}
	for name, tt := range map[string]struct {
		password string
		entry    Entry
		source   *Source
	}{
		"a huge change":                     {"", huge, nil},
		"a huge file for a locked document": {"secret", insertion("s2", "p9"), &big},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				root := t.TempDir()
				var failures []error
				j := Open(root).Begin(testStart(), inMemory(basePDF), tt.password, func(err error) { failures = append(failures, err) })
				j.Append(title("a"), nil)
				j.Append(tt.entry, tt.source)
				j.Append(title("b"), nil)
				synctest.Wait()
				j.Append(title("c"), nil)
				await.Pass(time.Hour)
				require.Len(t, failures, 1)
				require.ErrorIs(t, failures[0], ErrTooLarge)

				folders, err := os.ReadDir(root)
				require.NoError(t, err)
				opened := folder{path: filepath.Join(root, folders[0].Name())}.waiting()
				got, err := opened.Read(tt.password)
				require.NoError(t, err)
				require.Equal(t, []Entry{title("a")}, got.Entries, "a gap would break what follows")

				// What was kept is older than the saved file from now on.
				j.Clean(true)
				j.Append(title("d"), nil)
				j.Clean(false)
				j.Close()
				require.Empty(t, Open(root).Claim(50))
			})
		})
	}
}

func TestADraftOverTheLimitsIsLeftOut(t *testing.T) {
	small := jsontext.Value(`{"type":"meta.set"}`)
	for name, ops := range map[string][]jsontext.Value{
		"too many":           slicesOf(small, maxDraftOps+1),
		"too large":          {jsontext.Value(`"` + strings.Repeat("a", maxDraft) + `"`)},
		"too much in memory": {jsontext.Value(`[{}` + strings.Repeat(",{}", maxEntryObjects) + `]`)},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				root := t.TempDir()
				failed := make(chan error, 2)
				j := Open(root).Begin(testStart(), inMemory(basePDF), "", func(err error) { failed <- err })
				j.Draft(1, []jsontext.Value{small})
				j.Draft(1, ops)
				require.ErrorIs(t, <-failed, ErrTooLarge)
				j.Append(title("a"), nil)
				j.Close()
				got, err := readAgain(t, root, "")
				require.NoError(t, err)
				require.Equal(t, []Entry{title("a")}, got.Entries)
				require.Nil(t, got.Draft)
				require.False(t, got.DraftLost)
			})
		})
	}
}

func slicesOf[T any](item T, count int) []T {
	list := make([]T, count)
	for i := range list {
		list[i] = item
	}
	return list
}

func TestADamagedDraftCostsOnlyItself(t *testing.T) {
	root := t.TempDir()
	folder := leaveBehind(t, root, "", title("a"))
	for _, draft := range []string{"", "\x00\x00", strings.Repeat("a", 100)} {
		require.NoError(t, os.WriteFile(filepath.Join(folder, draftFile), []byte(draft), 0o600))
		got, err := readAgain(t, root, "")
		require.NoError(t, err)
		require.Len(t, got.Entries, 1)
		require.Nil(t, got.Draft)
		require.True(t, got.DraftLost)
	}
}

func TestSourcesInFilesAndInFrames(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), (2*chunk+chunk/2)/16)
	path := filepath.Join(t.TempDir(), "large.pdf")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	for name, password := range map[string]string{"open": "", "locked": "secret"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				root := t.TempDir()
				base, err := os.Open(path)
				require.NoError(t, err)
				defer base.Close()
				// Somebody has read from the file before.
				_, err = base.Read(make([]byte, 100))
				require.NoError(t, err)
				inserted := Source{Reader: bytes.NewReader(data), Size: int64(len(data))}
				gone, err := os.Open(path)
				require.NoError(t, err)
				gone.Close()

				j := Open(root).Begin(testStart(), Source{Reader: base, Size: int64(len(data))}, password, unexpected(t))
				j.Append(insertion("s2", "p9"), &inserted)
				j.Append(insertion("s3", "p10"), &Source{Reader: gone, Size: int64(len(data))})
				j.Append(undo(), nil)
				j.Close()

				folder := claimOne(t, root)
				got, err := folder.Read(password)
				require.NoError(t, err)
				require.Len(t, got.Entries, 3)
				require.Equal(t, sumOf(data), got.Start.Source)
				require.Equal(t, sumOf(data), *got.Entries[0].Source)
				require.Nil(t, got.Entries[1].Source, "it was closed before, so nothing needs it")
				for _, id := range []string{"s1", "s2"} {
					src, err := folder.Source(id)
					require.NoError(t, err)
					require.True(t, bytes.Equal(data, bytesOf(t, src)), id)
				}
			})
		})
	}
}

func TestALargeCopyIsReadFromItsFile(t *testing.T) {
	root := t.TempDir()
	folder := leaveBehind(t, root, "")
	require.NoError(t, os.Truncate(filepath.Join(folder, "s1.pdf"), maxInMemory+1))
	src, err := claimOne(t, root).Source("s1")
	require.NoError(t, err)
	require.Equal(t, int64(maxInMemory+1), src.Size)
	require.IsType(t, (*os.File)(nil), src.Reader)
	src.Reader.(*os.File).Close()
}

func TestAReplayOfWhatCameBack(t *testing.T) {
	root := t.TempDir()
	leaveBehind(t, root, "", title("a"), title("b"), undo(), Entry{
		Record: doc.Record{Action: doc.ActionSaved, Rev: 1}, Saved: &Saved{Path: "/home/me/a.pdf"},
	})
	got, err := readAgain(t, root, "")
	require.NoError(t, err)
	base, err := doc.NewState(baseSource, []doc.Box{doc.A4, doc.A4}, got.Start.Meta, got.Start.Pages)
	require.NoError(t, err)
	records := make([]doc.Record, len(got.Entries))
	for i := range got.Entries {
		records[i] = got.Entries[i].Record
	}
	h, err := doc.Replay(t.Context(), base, records)
	require.NoError(t, err)
	require.Equal(t, "a", h.State().Meta.Title)
	require.False(t, h.Dirty())
	require.True(t, h.CanRedo())
}
