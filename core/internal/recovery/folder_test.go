package recovery

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEachFolderHasOneOwner(t *testing.T) {
	root := t.TempDir()
	const count = 20
	for range count {
		leaveBehind(t, root, "", title("a"))
	}
	clean := leaveBehind(t, root, "", title("a"))
	require.NoError(t, os.WriteFile(filepath.Join(clean, cleanFile), nil, 0o600))
	living := Open(root).Begin(testStart(), inMemory(basePDF), "", unexpected(t))
	defer living.Remove()

	var mu sync.Mutex
	owned := map[string]int{}
	var windows sync.WaitGroup
	for range 8 {
		windows.Go(func() {
			for _, folder := range Open(root).Claim(50) {
				mu.Lock()
				owned[folder.path]++
				mu.Unlock()
				t.Cleanup(folder.Release)
			}
		})
	}
	windows.Wait()
	require.Len(t, owned, count)
	for path, owners := range owned {
		require.Equal(t, 1, owners, path)
	}
	require.NoDirExists(t, clean)
}

func TestTheListIsShortAndStartsWithTheFewestTries(t *testing.T) {
	root := t.TempDir()
	var folders []string
	for i, tries := range []string{"2", "", "1", "", "broken"} {
		folder := leaveBehind(t, root, "", title("a"))
		folders = append(folders, folder)
		if tries != "" {
			require.NoError(t, os.WriteFile(filepath.Join(folder, triesFile), []byte(tries), 0o600))
		}
		created := time.Now().Add(-time.Duration(i) * time.Hour)
		require.NoError(t, os.Chtimes(filepath.Join(folder, lockFile), created, created))
	}
	paths := func(claimed []*Folder) (paths, ids []string) {
		for _, folder := range claimed {
			t.Cleanup(folder.Release)
			paths, ids = append(paths, folder.path), append(ids, folder.ID)
		}
		return paths, ids
	}
	dir := Open(root)
	first, ids := paths(dir.Claim(3))
	require.Equal(t, []string{folders[4], folders[3], folders[1]}, first)
	require.Equal(t, []string{"r1", "r2", "r3"}, ids)
	second, ids := paths(dir.Claim(50))
	require.Equal(t, []string{folders[2], folders[0]}, second, "what is claimed already isn't listed again")
	require.Equal(t, []string{"r4", "r5"}, ids)
	require.Empty(t, Open(filepath.Join(root, "missing")).Claim(50))
}

func TestTriesAreCountedUntilTheDocumentIsBack(t *testing.T) {
	root := t.TempDir()
	path := leaveBehind(t, root, "", title("a"))
	for tries := range MaxTries {
		folder := claimOne(t, root)
		require.Equal(t, tries, folder.Tries)
		require.NoError(t, folder.Try())
		require.NoError(t, folder.Untry())
		require.NoError(t, folder.Try())
		require.Equal(t, tries+1, folder.Tries)
		folder.Release()
	}
	folder := claimOne(t, root)
	require.ErrorIs(t, folder.Try(), ErrTries)
	require.NoError(t, folder.Fail("TRIES"))
	require.Empty(t, Open(root).Claim(50), "set aside")
	code, err := os.ReadFile(filepath.Join(path, failedFile))
	require.NoError(t, err)
	require.Equal(t, "TRIES", string(code))

	leaveBehind(t, root, "", title("a"))
	folder = claimOne(t, root)
	require.NoError(t, folder.Try())
	_, err = folder.Read("")
	require.NoError(t, err)
	synctest.Test(t, func(t *testing.T) {
		j := goOn(t, folder, "")
		require.NoError(t, folder.Settle())
		require.NoError(t, folder.Settle())
		j.Close()
	})
	require.Zero(t, claimOne(t, root).Tries)
}

func TestAFolderGivenUpIsDeleted(t *testing.T) {
	root := t.TempDir()
	leaveBehind(t, root, "", title("a"))
	require.NoError(t, claimOne(t, root).Remove())
	leaveBehind(t, root, "", title("a"))
	folder := claimOne(t, root)
	_, err := folder.Read("")
	require.NoError(t, err)
	goOn(t, folder, "").Remove()
	left, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Empty(t, left)
}

func TestWhatNobodyNeedsIsDeletedAtAStart(t *testing.T) {
	const day = 24 * time.Hour
	setAside := func(t *testing.T, root string, age time.Duration, size int64) string {
		folder := leaveBehind(t, root, "")
		require.NoError(t, os.Truncate(filepath.Join(folder, "s1.pdf"), size))
		require.NoError(t, os.WriteFile(filepath.Join(folder, failedFile), []byte("DAMAGED"), 0o600))
		at := time.Now().Add(-age)
		require.NoError(t, os.Chtimes(filepath.Join(folder, failedFile), at, at))
		return folder
	}
	left := func(t *testing.T, root string) []string {
		require.Empty(t, Open(root).Claim(50))
		entries, err := os.ReadDir(root)
		require.NoError(t, err)
		var paths []string
		for _, entry := range entries {
			paths = append(paths, filepath.Join(root, entry.Name()))
		}
		return paths
	}
	sorted := func(paths ...string) []string { slices.Sort(paths); return paths }

	t.Run("set aside for long", func(t *testing.T) {
		root := t.TempDir()
		setAside(t, root, 31*day, 10)
		kept := setAside(t, root, 29*day, 10)
		require.Equal(t, []string{kept}, left(t, root))
	})
	t.Run("the clock is far ahead", func(t *testing.T) {
		root := t.TempDir()
		kept := setAside(t, root, 1000*day, 10)
		require.Equal(t, []string{kept}, left(t, root))
		require.Equal(t, []string{kept}, left(t, root), "its month starts over")
	})
	t.Run("set aside while the clock was ahead", func(t *testing.T) {
		root := t.TempDir()
		kept := setAside(t, root, -1000*day, 10)
		// File times can be a little behind the clock.
		began := time.Now().Add(-time.Second)
		require.Equal(t, []string{kept}, left(t, root))
		info, err := os.Stat(filepath.Join(kept, failedFile))
		require.NoError(t, err)
		require.True(t, info.ModTime().After(began) && !info.ModTime().After(time.Now()), "its month starts now")
	})
	for name, age := range map[string]time.Duration{"ahead": 1000 * day, "put back": -1000 * day} {
		t.Run("the order stays when the clock was "+name, func(t *testing.T) {
			root := t.TempDir()
			oldest := setAside(t, root, age+2*day, 10)
			middle := setAside(t, root, age+day, 10)
			newest := setAside(t, root, age, 10)
			require.Len(t, left(t, root), 3)
			// Now too large together, so only the newest stays.
			for _, folder := range []string{oldest, middle, newest} {
				require.NoError(t, os.Truncate(filepath.Join(folder, "s1.pdf"), 600<<20))
			}
			require.Equal(t, []string{newest}, left(t, root))
		})
	}
	t.Run("set aside and large together", func(t *testing.T) {
		root := t.TempDir()
		kept := []string{setAside(t, root, 2*day, 400<<20), setAside(t, root, day, 500<<20)}
		setAside(t, root, 3*day, 400<<20)
		setAside(t, root, 4*day, 10)
		require.Equal(t, sorted(kept...), left(t, root))
	})
	t.Run("the newest one stays at any size", func(t *testing.T) {
		root := t.TempDir()
		setAside(t, root, 2*day, 10)
		kept := setAside(t, root, day, 1100<<20)
		require.Equal(t, []string{kept}, left(t, root))
	})
	// On the virtual clock, which stands still here, so each age is exact.
	t.Run("unfinished", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			root := t.TempDir()
			unfinished := func(name string, age time.Duration) string {
				path := filepath.Join(root, name)
				require.NoError(t, os.Mkdir(path, 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(path, "s1.pdf"), nil, 0o600))
				at := time.Now().Add(-age)
				require.NoError(t, os.Chtimes(path, at, at))
				return path
			}
			unfinished(newPrefix+"a", 2*time.Minute)
			unfinished(gonePrefix+"b", 2*time.Minute)
			young := unfinished(newPrefix+"c", unfinishedAge-time.Second)
			busy := unfinished(newPrefix+"d", time.Second)
			lock, err := hold(busy)
			require.NoError(t, err)
			defer lock.Close()
			at := time.Now().Add(-time.Hour)
			require.NoError(t, os.Chtimes(busy, at, at))
			require.Equal(t, sorted(young, busy), left(t, root))
		})
	})
}
