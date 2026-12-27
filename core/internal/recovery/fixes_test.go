package recovery

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

func TestNothingPlantedInTheFolderIsWrittenTo(t *testing.T) {
	victim := filepath.Join(t.TempDir(), "victim")
	require.NoError(t, os.WriteFile(victim, []byte("a file of the user"), 0o600))
	for name, plant := range map[string]func(path string) error{
		"pipe":      func(path string) error { return unix.Mkfifo(path, 0o600) },
		"hard link": func(path string) error { return os.Link(victim, path) },
		"link":      func(path string) error { return os.Symlink(victim, path) },
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, plant(filepath.Join(leaveBehind(t, root, "", title("a")), "s2.pdf")))
			folder := claimOne(t, root)
			_, err := folder.Read("")
			require.NoError(t, err)
			source := inMemory(secretPDF)
			synctest.Test(t, func(t *testing.T) {
				j := goOn(t, folder, "")
				j.Append(insertion("s2", "p9"), &source)
				j.Close()
			})

			folder = claimOne(t, root)
			got, err := folder.Read("")
			require.NoError(t, err)
			require.Len(t, got.Entries, 2)
			kept, err := folder.Source("s2")
			require.NoError(t, err)
			require.Equal(t, secretPDF, string(bytesOf(t, kept)))
			untouched, err := os.ReadFile(victim)
			require.NoError(t, err)
			require.Equal(t, "a file of the user", string(untouched))
		})
	}
}

// Otherwise a folder that somebody changed would get everything the user writes from now on in plain form.
func TestADocumentWithAPasswordDoesNotGoOnUnlocked(t *testing.T) {
	root := t.TempDir()
	path := leaveBehind(t, root, "secret", title("a"))
	raw, err := os.ReadFile(filepath.Join(path, aboutFile))
	require.NoError(t, err)
	writeAbout(t, path, strings.Replace(string(raw), `"locked":true`, `"locked":false`, 1))
	start, err := json.Marshal(testStart())
	require.NoError(t, err)
	sealLog(t, path, [][]byte{start})

	folder := claimOne(t, root)
	_, err = folder.Read("secret")
	require.NoError(t, err, "the password may be for an inserted file")
	_, err = folder.Continue("secret", unexpected(t))
	require.ErrorIs(t, err, ErrDamaged)
	require.NoError(t, folder.Fail("DAMAGED"), "the folder is still ours")
}

func drawing(points int) Entry {
	stroke := make([]float64, 2*points)
	for i := range stroke {
		stroke[i] = 591.8900000000001 - float64(i)/7
	}
	return Entry{Record: doc.Record{Action: doc.ActionApply, Op: &doc.AnnotAdd{Annots: []doc.PageAnnot{
		{Page: "p7", Annot: doc.Annot{ID: "a1", Kind: doc.Ink, Color: "#000000", Width: 2, Strokes: [][]float64{stroke}}},
	}}}}
}

func TestSmallJSONThatIsLargeInMemory(t *testing.T) {
	start, err := json.Marshal(testStart())
	require.NoError(t, err)
	annots := func(count int) []byte {
		return []byte(`{"record":{"v":1,"action":"apply","type":"annot.add","op":{"annots":[{}` + strings.Repeat(",{}", count-1) + `]}}}`)
	}
	nulls := []byte(`{"record":{"v":1,"action":"apply","type":"annot.add","op":{"annots":[null` + strings.Repeat(",null", 3_900_000) + `]}}}`)
	strokes := func(count int) []byte {
		return []byte(`{"record":{"v":1,"action":"apply","type":"annot.add","op":{"annots":[{"strokes":[[]` + strings.Repeat(",[]", count-1) + `]}]}}}`)
	}
	for name, payloads := range map[string][][]byte{
		"objects in one entry":     {start, annots(4_000_000)},
		"nulls in one entry":       {start, nulls},
		"lists in one entry":       {start, strokes(3_000_000)},
		"objects in the whole log": append([][]byte{start}, slicesOf(annots(40_000), 60)...),
		"lists in the whole log":   append([][]byte{start}, slicesOf(strokes(1_900_000), 5)...),
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			folder := leaveBehind(t, root, "")
			sealLog(t, folder, payloads)
			claimed := claimOne(t, root)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := claimed.Read("")
			runtime.ReadMemStats(&after)
			require.ErrorIs(t, err, ErrDamaged)
			require.Less(t, (after.TotalAlloc-before.TotalAlloc)>>20, uint64(2500), "MB, garbage included")
		})
	}
}

func TestLargeChangesThatOperationsAllowComeBack(t *testing.T) {
	pages := make([]doc.InsertedPage, 19_998)
	for i := range pages {
		pages[i] = doc.InsertedPage{ID: "p" + jsontext.Int(int64(i+100)).String(), SourcePage: doc.SourcePage{Index: i, Box: doc.A4}}
	}
	insert := insertion("s2", "p9")
	insert.Record.Op.(*doc.PagesInsert).Pages = pages
	highlights := make([]doc.PageAnnot, 20_000)
	for i := range highlights {
		highlights[i] = doc.PageAnnot{Page: "p7", Annot: doc.Annot{
			ID: "a1", Kind: doc.Highlight, Color: "#ffee00", Author: "Ada", NM: "dux-pdf-1", Quads: make([][8]float64, 5),
			Created: time.Date(2026, 12, 22, 10, 30, 0, 0, time.UTC), Modified: time.Date(2026, 12, 22, 10, 30, 0, 0, time.UTC),
		}}
	}
	want := []Entry{
		drawing(20_000), insert,
		{Record: doc.Record{Action: doc.ActionApply, Op: &doc.AnnotAdd{Annots: highlights}}},
	}
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		j := Open(root).Begin(testStart(), inMemory(basePDF), "", unexpected(t))
		for _, entry := range want {
			j.Append(entry, nil)
		}
		j.Close()
		got, err := readAgain(t, root, "")
		require.NoError(t, err)
		require.Equal(t, want, got.Entries)
	})
}

// What the reader refuses must never be written, or the whole document would be lost.
func TestAnEntryTheReaderRefusesIsNotWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		var failure error
		j := Open(root).Begin(testStart(), inMemory(basePDF), "", func(err error) { failure = err })
		defer j.Close()
		j.Append(title("a"), nil)
		j.Append(Entry{Record: doc.Record{Action: doc.ActionApply, Op: &doc.AnnotAdd{Annots: make([]doc.PageAnnot, 60_000)}}}, nil)
		synctest.Wait()
		require.ErrorIs(t, failure, ErrTooLarge)
		j.Close()
		got, err := readAgain(t, root, "")
		require.NoError(t, err)
		require.Equal(t, []Entry{title("a")}, got.Entries)
	})
}

func TestAClaimedFolderIsPrivateAgain(t *testing.T) {
	root := t.TempDir()
	folder := leaveBehind(t, root, "", title("a"))
	require.NoError(t, os.Chmod(folder, 0o755))
	claimOne(t, root)
	info, err := os.Stat(folder)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
}

func TestAHugePageIDDoesNotSpoilTheNextDocuments(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, err := doc.NewState(baseSource, []doc.Box{doc.A4}, doc.Meta{}, []string{"p4611686018427387904"})
		require.NoError(t, err)
		next, err := doc.NewState(baseSource, []doc.Box{doc.A4}, doc.Meta{}, nil)
		require.NoError(t, err)
		root := t.TempDir()
		start := testStart()
		start.Pages = []string{next.Pages[0].ID}
		j := Open(root).Begin(start, inMemory(basePDF), "", unexpected(t))
		j.Append(title("a"), nil)
		j.Close()
		_, err = readAgain(t, root, "")
		require.NoError(t, err)
	})
}

// closedReader answers late, when the document has closed its files.
type closedReader struct{ answer chan struct{} }

func (r closedReader) ReadAt([]byte, int64) (int, error) {
	<-r.answer
	return 0, os.ErrClosed
}

func TestAnInsertIsNotKeptWithoutItsFileAfterClosingGaveUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		j := Open(root).Begin(testStart(), inMemory(basePDF), "", unexpected(t))
		late := closedReader{make(chan struct{})}
		j.Append(title("a"), nil)
		j.Append(insertion("s2", "p9"), &Source{Reader: late, Size: 10})
		synctest.Wait()
		j.Close()
		close(late.answer)
		<-j.done
		got, err := readAgain(t, root, "")
		require.NoError(t, err)
		require.Equal(t, []Entry{title("a")}, got.Entries)
	})
}

type slowReader struct {
	takes time.Duration
	tries *atomic.Int64
}

func (r slowReader) ReadAt([]byte, int64) (int, error) {
	r.tries.Add(1)
	time.Sleep(r.takes) //nolint:forbidigo // the virtual clock of synctest, on a goroutine that must not wait for the others
	return 0, errors.New("the drive is gone")
}

func TestASlowFailureStopsTheRecordingForAMinuteAtMost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var tries atomic.Int64
		j := Open(t.TempDir()).Begin(testStart(), Source{Reader: slowReader{2 * time.Minute, &tries}, Size: 10}, "", func(error) {})
		defer j.Close()
		await.Pass(2*time.Minute + time.Second)
		require.Equal(t, int64(1), tries.Load())
		j.Append(title("a"), nil)
		await.Pass(50 * time.Second)
		require.Equal(t, int64(1), tries.Load(), "it isn't tried all the time either")
		await.Pass(10 * time.Second)
		require.Equal(t, int64(2), tries.Load())
		j.Remove()
		<-j.done
	})
}

func logsIn(t *testing.T, root string) [][]byte {
	t.Helper()
	logs, err := filepath.Glob(filepath.Join(root, "*", logFile))
	require.NoError(t, err)
	require.Len(t, logs, 1)
	return framesOf(t, filepath.Dir(logs[0]))
}

func TestADraftOverTheLimitsDoesNotHoldUpChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		failures := 0
		j := Open(root).Begin(testStart(), inMemory(basePDF), "", func(error) { failures++ })
		defer j.Close()
		j.Draft(1, []jsontext.Value{jsontext.Value(`"` + strings.Repeat("a", maxDraft) + `"`)})
		synctest.Wait()
		require.Equal(t, 1, failures)
		j.Append(title("b"), nil)
		synctest.Wait()
		require.Len(t, logsIn(t, root), 2)
		j.Remove()
	})
}

func TestAChangeThatIsTooLargeAfterASaveBringsNothingBack(t *testing.T) {
	huge := title(strings.Repeat("a", maxFrame))
	saved := Entry{Record: doc.Record{Action: doc.ActionSaved, Rev: 1}, Saved: &Saved{Path: "/home/me/a.pdf"}}
	for name, tt := range map[string]struct {
		do   func(j *Journal)
		back bool
	}{
		"right after the save": {func(j *Journal) { j.Append(title("a"), nil); j.Append(saved, nil); j.Clean(true); j.Append(huge, nil) }, false},
		"before a save and another change": {func(j *Journal) {
			j.Append(title("a"), nil)
			j.Append(huge, nil)
			j.Append(saved, nil)
			j.Clean(true)
			j.Append(title("b"), nil)
		}, false},
		"as the first change": {func(j *Journal) { j.Append(huge, nil) }, false},
		"after a small change": {func(j *Journal) {
			j.Append(saved, nil)
			j.Clean(true)
			j.Append(title("b"), nil)
			j.Append(huge, nil)
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				root := t.TempDir()
				j := Open(root).Begin(testStart(), inMemory(basePDF), "", func(error) {})
				tt.do(j)
				j.Close()
				claimed := Open(root).Claim(50)
				for _, folder := range claimed {
					folder.Release()
				}
				require.Equal(t, tt.back, len(claimed) == 1)
			})
		})
	}
}

// partlyRead gives its first chunk at once and the rest when it is allowed to.
type partlyRead struct {
	rest chan struct{}
	last atomic.Int64
}

func (r *partlyRead) ReadAt(p []byte, at int64) (int, error) {
	if at >= chunk {
		<-r.rest
	}
	r.last.Store(at)
	return len(p), nil
}

func TestRemovingStopsACopyThatIsRunning(t *testing.T) {
	for name, password := range map[string]string{"plain": "", "sealed": "secret"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				root := t.TempDir()
				source := &partlyRead{rest: make(chan struct{})}
				j := Open(root).Begin(testStart(), inMemory(basePDF), password, unexpected(t))
				j.Append(insertion("s2", "p9"), &Source{Reader: source, Size: 100 * chunk})
				synctest.Wait()
				go j.Remove()
				synctest.Wait()
				close(source.rest)
				<-j.done
				require.Less(t, source.last.Load(), int64(2*chunk))
				left, err := os.ReadDir(root)
				require.NoError(t, err)
				require.Empty(t, left)
			})
		})
	}
}

// A failed sync may leave a hole in the file although every write succeeded.
func TestWhatAFailedSyncLostIsWrittenAgain(t *testing.T) {
	root := t.TempDir()
	w := &writer{}
	require.NoError(t, w.create(t.Context(), root, testStart(), inMemory(basePDF), ""))
	require.NoError(t, w.append(title("a")))
	require.NoError(t, w.sync())
	kept := w.end
	require.NoError(t, w.append(title("b")))
	require.NoError(t, w.append(title("c")))

	// A pipe can't be synced.
	reader, pipe, err := os.Pipe()
	require.NoError(t, err)
	defer reader.Close()
	defer pipe.Close()
	log := w.log
	w.log = pipe
	require.Error(t, w.sync())
	w.log = log
	_, err = w.log.WriteAt(make([]byte, w.end-kept), kept)
	require.NoError(t, err)
	require.NoError(t, w.append(title("d")))

	require.NoError(t, w.sync())
	require.Empty(t, w.recent)
	require.NoError(t, w.close(false))
	got, err := readAgain(t, root, "")
	require.NoError(t, err)
	require.Equal(t, []Entry{title("a"), title("b"), title("c"), title("d")}, got.Entries)
}
