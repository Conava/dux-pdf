package backend

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/filelock"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
	"github.com/Conava/dux-pdf/core/internal/recovery"
)

func keptFolders(t *testing.T) []string {
	t.Helper()
	folders, err := filepath.Glob(filepath.Join(os.Getenv("XDG_STATE_HOME"), "dpdf", "recovery", "[^.]*", "lock"))
	require.NoError(t, err)
	for i, lock := range folders {
		folders[i] = filepath.Dir(lock)
	}
	return folders
}

// again starts the app once more after it ended without a word, with the same folders.
func again(t *testing.T, b *Backend) *Backend {
	t.Helper()
	b.Close()
	// On a slow machine Close gives up on a journal, which goes on.
	for _, folder := range keptFolders(t) {
		await.Until(t, func() bool {
			lock, err := filelock.Hold(filepath.Join(folder, "lock"))
			if err == nil {
				lock.Close()
			}
			return err == nil || os.IsNotExist(err)
		}, "the folder to be free")
	}
	b, err := Start(context.Background(), "dpdf", "test")
	require.NoError(t, err)
	t.Cleanup(b.Close)
	return b
}

func shortSettleTime(t *testing.T, d time.Duration) {
	old := SettleTime
	SettleTime = d
	t.Cleanup(func() { SettleTime = old })
}

func ok(t *testing.T, b *Backend, method string, params map[string]any) map[string]any {
	t.Helper()
	answer := call(t, b, method, params)
	require.Equal(t, true, answer["ok"], "%s: %v", method, answer)
	return answer
}

// leftBehindDocument is a file with one unsaved change, and the file it was changed in.
func leftBehindDocument(t *testing.T, b *Backend, data []byte, password string, ops ...map[string]any) (path string) {
	t.Helper()
	before := len(keptFolders(t))
	path = changedDocument(t, b, data, password, ops...)
	await.Until(t, func() bool { return len(keptFolders(t)) > before }, "the folder of the changes")
	return path
}

func changedDocument(t *testing.T, b *Backend, data []byte, password string, ops ...map[string]any) (path string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "text.pdf")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	d := ok(t, b, "doc.open", map[string]any{"path": path, "password": password})
	ok(t, b, "doc.setMode", map[string]any{"docId": d["docId"], "mode": "edit"})
	rev := d["rev"]
	for _, op := range append(ops, map[string]any{"type": "meta.set", "title": "changed"}) {
		rev = ok(t, b, "doc.edit", map[string]any{"docId": d["docId"], "baseRev": rev, "op": op})["rev"]
	}
	return path
}

func listed(t *testing.T, b *Backend) []any {
	t.Helper()
	return ok(t, b, "recovery.list", nil)["documents"].([]any)
}

func recoveryCode(t *testing.T, b *Backend, method, id string) any {
	t.Helper()
	return call(t, b, method, map[string]any{"id": id})["code"]
}

func TestDamagedChangesAreSetAsideAndTheOthersComeBack(t *testing.T) {
	other := filepath.Join(t.TempDir(), "other.pdf")
	require.NoError(t, os.WriteFile(other, pdftest.Links(), 0o600))
	insert := map[string]any{"type": "pages.insert", "after": nil, "from": map[string]any{"kind": "file", "path": other}}
	change := func(name string, change func(data []byte) []byte) func(t *testing.T, folder string) {
		return func(t *testing.T, folder string) {
			data, err := os.ReadFile(filepath.Join(folder, name))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(folder, name), change(data), 0o600))
		}
	}
	replaceIn := func(name, old, new string) func(t *testing.T, folder string) {
		return change(name, func(data []byte) []byte {
			require.Contains(t, string(data), old)
			return []byte(replaced(string(data), old, new))
		})
	}
	for name, test := range map[string]struct {
		password string
		damage   func(t *testing.T, folder string)
	}{
		"a flipped bit in the log":   {damage: change("log", func(data []byte) []byte { data[60] ^= 1; return data })},
		"no log":                     {damage: func(t *testing.T, folder string) { require.NoError(t, os.Remove(filepath.Join(folder, "log"))) }},
		"no inserted file":           {damage: func(t *testing.T, folder string) { require.NoError(t, os.Remove(filepath.Join(folder, "s2.pdf"))) }},
		"an inserted file cut off":   {damage: change("s2.pdf", func(data []byte) []byte { return data[:len(data)-10] })},
		"a sealed one without end":   {password: pdftest.UserPassword, damage: change("s2.pdf", func([]byte) []byte { return nil })},
		"another file in its place":  {damage: change("s2.pdf", func([]byte) []byte { return pdftest.Text(9) })},
		"a flipped bit in one":       {damage: change("s2.pdf", func(data []byte) []byte { data[len(data)/2] ^= 1; return data })},
		"another opened file":        {damage: change("s1.pdf", func([]byte) []byte { return pdftest.Text(3) })},
		"an opened file that is odd": {damage: change("s1.pdf", func([]byte) []byte { return []byte("no PDF") })},
		"a format from the future":   {damage: replaceIn("about.json", `"format":1`, `"format":2`)},
		"unlocked by somebody else":  {password: pdftest.UserPassword, damage: replaceIn("about.json", `"locked":true`, `"locked":false`)},
	} {
		t.Run(name, func(t *testing.T) {
			b := startBackend(t)
			data := pdftest.Text(2)
			if test.password != "" {
				data = pdftest.Password()
			}
			leftBehindDocument(t, b, data, test.password, insert)
			b.Close()
			folders := keptFolders(t)
			require.Len(t, folders, 1)
			test.damage(t, folders[0])
			b = again(t, b)
			good := leftBehindDocument(t, b, pdftest.Text(1), "")
			b = again(t, b)

			list := listed(t, b)
			require.Len(t, list, 2)
			for _, item := range list {
				item := item.(map[string]any)
				answer := call(t, b, "recovery.open", map[string]any{"id": item["id"], "password": test.password})
				if item["path"] == good {
					assert.Equal(t, true, answer["ok"])
				} else {
					assert.Equal(t, "RECOVERY", answer["code"], answer)
					assert.Equal(t, "NODOC", recoveryCode(t, b, "recovery.open", item["id"].(string)))
				}
			}
			assert.Empty(t, listed(t, b))
			assert.FileExists(t, filepath.Join(folders[0], "failed"))
		})
	}
}

func replaced(text, old, new string) string {
	for i := range len(text) - len(old) + 1 {
		if text[i:i+len(old)] == old {
			return text[:i] + new + text[i+len(old):]
		}
	}
	return text
}

func TestChangesGivenUpLeaveNeitherAFolderNorADocument(t *testing.T) {
	first := startBackend(t)
	paths := map[string]string{}
	for _, when := range []string{"before", "during", "after"} {
		paths[when] = leftBehindDocument(t, first, pdftest.Text(1), "")
	}
	first.Close()
	// A document that was tried before waits for the one opened last, which leaves time to give it up.
	for _, folder := range keptFolders(t) {
		require.NoError(t, os.WriteFile(filepath.Join(folder, "tries"), []byte("1"), 0o600))
	}
	shortSettleTime(t, time.Hour)
	b := again(t, first)
	ids := map[string]string{}
	for _, item := range listed(t, b) {
		item := item.(map[string]any)
		for when, path := range paths {
			if item["path"] == path {
				ids[when] = item["id"].(string)
			}
		}
	}
	require.Len(t, ids, 3)

	ok(t, b, "recovery.discard", map[string]any{"id": ids["before"]})
	assert.Equal(t, "NODOC", recoveryCode(t, b, "recovery.open", ids["before"]))
	assert.Len(t, keptFolders(t), 2)

	opened := ok(t, b, "recovery.open", map[string]any{"id": ids["after"]})
	answered := make(chan any, 1)
	go func() { answered <- recoveryCode(t, b, "recovery.open", ids["during"]) }()
	await.Until(t, func() bool { return len(answered) > 0 || goroutine("(*recoveryModule).bringBack(", "[select") }, "it to wait")
	assert.Empty(t, answered, "it waits")
	ok(t, b, "recovery.discard", map[string]any{"id": ids["during"]})
	assert.Equal(t, "NODOC", await.Next(t, answered, "the answer to what was given up"))
	assert.Len(t, keptFolders(t), 1)

	ok(t, b, "recovery.discard", map[string]any{"id": ids["after"]})
	assert.Equal(t, "NODOC", call(t, b, "doc.close", map[string]any{"docId": opened["docId"]})["code"])
	// A journal that is slow to stop is left to finish by itself.
	await.Until(t, func() bool { return len(keptFolders(t)) == 0 }, "the last folder to go")
	ok(t, b, "recovery.discard", map[string]any{"id": ids["after"]})
	assert.Equal(t, "NODOC", recoveryCode(t, b, "recovery.discard", "r99"))
	assert.Empty(t, listed(t, b))
}

// Whatever moment it hits, nothing is left.
func TestChangesGivenUpWhileTheyAreBroughtBack(t *testing.T) {
	b := startBackend(t)
	for round := range 12 {
		leftBehindDocument(t, b, pdftest.Text(30), "")
		b = again(t, b)
		list := listed(t, b)
		require.Len(t, list, 1)
		id := list[0].(map[string]any)["id"].(string)
		answered := make(chan map[string]any, 1)
		go func() { answered <- call(t, b, "recovery.open", map[string]any{"id": id}) }()
		time.Sleep(time.Duration(round*3) * time.Millisecond) //nolint:forbidigo // picks a moment to give up, and each is right
		ok(t, b, "recovery.discard", map[string]any{"id": id})
		answer := await.Next(t, answered, "the answer")
		await.Until(t, func() bool { return len(keptFolders(t)) == 0 }, fmt.Sprintf("the folder of round %d to go", round))
		if answer["ok"] == true {
			assert.Equal(t, "NODOC", call(t, b, "doc.close", map[string]any{"docId": answer["docId"]})["code"])
		} else {
			assert.Equal(t, "NODOC", answer["code"])
		}
	}
}

func TestAWindowThatIsGoneTakesItsRequestBack(t *testing.T) {
	b := startBackend(t)
	leftBehindDocument(t, b, pdftest.Text(1), "")
	leftBehindDocument(t, b, pdftest.Text(1), "")
	b.Close()
	for _, folder := range keptFolders(t) {
		require.NoError(t, os.WriteFile(filepath.Join(folder, "tries"), []byte("1"), 0o600))
	}
	shortSettleTime(t, time.Hour)
	b = again(t, b)
	list := listed(t, b)
	require.Len(t, list, 2)
	ok(t, b, "recovery.open", map[string]any{"id": list[0].(map[string]any)["id"]})
	conn, err := net.Dial("unix", b.SocketPath())
	require.NoError(t, err)
	id := list[1].(map[string]any)["id"]
	_, err = fmt.Fprintf(conn, `{"id":1,"method":"recovery.open","params":{"id":%q}}`+"\n", id)
	require.NoError(t, err)
	await.Until(t, func() bool { return goroutine("(*recoveryModule).bringBack(", "[select") }, "the request to wait")
	conn.Close()
	await.Until(t, func() bool { return !running("(*recoveryModule).bringBack(") }, "the request to be taken back")

	assert.Equal(t, []any{list[1]}, listed(t, b), "it still waits")
	b = again(t, b)
	assert.Len(t, listed(t, b), 2, "a plain end keeps both")
}

func TestOneMessageWhenChangesCannotBeKept(t *testing.T) {
	b := startBackend(t)
	require.NoError(t, os.WriteFile(filepath.Join(os.Getenv("XDG_STATE_HOME"), "dpdf"), nil, 0o600))
	told, heard := listen(t, b, "recovery")
	for range 2 {
		path := changedDocument(t, b, pdftest.Text(1), "")
		d := ok(t, b, "doc.open", map[string]any{"path": path})
		assert.Equal(t, true, d["dirty"])
		ok(t, b, "doc.save", map[string]any{"docId": d["docId"]})
	}
	assert.Equal(t, map[string]any{"code": "EIO"}, next(t, told))
	// Both documents are closed, and every journal has ended.
	for _, s := range storeOf(t, b).Unsaved() {
		require.NoError(t, storeOf(t, b).Close(s.ID, true))
	}
	for _, id := range []string{"d1", "d2"} {
		_ = storeOf(t, b).Close(id, true)
	}
	await.Until(t, func() bool { return !running("recovery.(*Journal).run(") }, "the journals to end")
	assert.Empty(t, heard(), "another message")
}

func TestAFileChangedAfterTheCrashIsNotReplacedWithoutAQuestion(t *testing.T) {
	b := startBackend(t)
	path := leftBehindDocument(t, b, pdftest.Text(2), "")
	b.Close()
	require.NoError(t, os.WriteFile(path, pdftest.Links(), 0o600))
	b = again(t, b)
	d := ok(t, b, "recovery.open", map[string]any{"id": listed(t, b)[0].(map[string]any)["id"]})
	assert.Len(t, d["pages"], 2, "from the copy")

	again := ok(t, b, "recovery.open", map[string]any{"id": "r1"})
	assert.Equal(t, true, again["existing"], "the first answer may have been lost")
	d["existing"] = true
	assert.Equal(t, d, again)

	assert.Equal(t, "CHANGED", call(t, b, "doc.save", map[string]any{"docId": d["docId"]})["code"])
	now, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, pdftest.Links(), now)
	ok(t, b, "doc.save", map[string]any{"docId": d["docId"], "overwrite": true})
	ok(t, b, "doc.close", map[string]any{"docId": d["docId"]})
	assert.Equal(t, "NODOC", recoveryCode(t, b, "recovery.open", "r1"))
}

func TestTheLastTryLeavesOutWhatWasUnfinished(t *testing.T) {
	box := func(page any, text string) map[string]any {
		return map[string]any{"type": "annot.add", "annots": []any{map[string]any{
			"page": page, "kind": "textbox", "rect": []any{80, 300, 200, 30}, "fontSize": 14, "color": "#cc0000", "text": text,
		}}}
	}
	for name, test := range map[string]struct {
		tries, text string
		lost        bool
	}{
		"second": {tries: "1", text: "x"},
		"third":  {tries: "2", text: "x", lost: true},
		"it can't be drawn, as no font has the character": {tries: "0", text: "a\U0010fffd", lost: true},
	} {
		t.Run(name, func(t *testing.T) {
			b := startBackend(t)
			path := leftBehindDocument(t, b, pdftest.Text(1), "")
			d := ok(t, b, "doc.open", map[string]any{"path": path})
			draft := map[string]any{"docId": d["docId"], "baseRev": 2, "ops": []any{box(d["pages"].([]any)[0].([]any)[0], test.text)}}
			assert.Equal(t, "STALE", call(t, b, "doc.draft", map[string]any{"docId": d["docId"], "baseRev": 1, "ops": draft["ops"]})["code"])
			assert.Equal(t, "INVALID", call(t, b, "doc.draft", map[string]any{"docId": d["docId"], "baseRev": 2, "ops": "x"})["code"])
			ok(t, b, "doc.draft", draft)
			b.Close()
			folder := keptFolders(t)[0]
			require.NoError(t, os.WriteFile(filepath.Join(folder, "tries"), []byte(test.tries), 0o600))

			b = again(t, b)
			back := ok(t, b, "recovery.open", map[string]any{"id": listed(t, b)[0].(map[string]any)["id"]})
			assert.Equal(t, test.lost, back["draftLost"])
			assert.Equal(t, map[bool]float64{true: 2, false: 3}[test.lost], back["rev"])
			b.Close()
			assert.NoFileExists(t, filepath.Join(folder, "draft"), "it is a step of its own or given up")
		})
	}
}

func TestTheTriesAreForgottenOnceADocumentHasBeenOpenForAWhile(t *testing.T) {
	for name, settle := range map[string]time.Duration{"not yet": time.Hour, "then": time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			shortSettleTime(t, settle)
			b := startBackend(t)
			leftBehindDocument(t, b, pdftest.Text(1), "")
			b = again(t, b)
			ok(t, b, "recovery.open", map[string]any{"id": listed(t, b)[0].(map[string]any)["id"]})
			tries := filepath.Join(keptFolders(t)[0], "tries")
			if settle == time.Hour {
				assert.FileExists(t, tries)
				return
			}
			await.Until(t, func() bool {
				_, err := os.Stat(tries)
				return os.IsNotExist(err)
			}, "the count to be forgotten")
		})
	}
}

func TestOnlyAnEndThatNobodyAskedForCountsAsACrash(t *testing.T) {
	shortSettleTime(t, time.Hour)
	for name, test := range map[string]struct {
		end  func(b *Backend)
		back bool
	}{
		"a plain end":           {(*Backend).Close, true},
		"the interface crashed": {(*Backend).UIExited, false},
	} {
		t.Run(name, func(t *testing.T) {
			b := startBackend(t)
			leftBehindDocument(t, b, pdftest.Text(1), "")
			for range recovery.MaxTries {
				b = again(t, b)
				ok(t, b, "recovery.open", map[string]any{"id": listed(t, b)[0].(map[string]any)["id"]})
				test.end(b)
			}
			b = again(t, b)
			answer := call(t, b, "recovery.open", map[string]any{"id": listed(t, b)[0].(map[string]any)["id"]})
			assert.Equal(t, test.back, answer["ok"], answer)
		})
	}
}

func TestQuittingLeavesWhatStillWaits(t *testing.T) {
	b := startBackend(t)
	path := leftBehindDocument(t, b, pdftest.Password(), pdftest.UserPassword)
	b = again(t, b)
	require.Len(t, listed(t, b), 1)
	opened := leftBehindDocument(t, b, pdftest.Text(1), "")
	d := ok(t, b, "doc.open", map[string]any{"path": opened})
	require.Len(t, keptFolders(t), 2)
	quit := b.modules[0].(*desktopModule)
	ended := make(chan struct{})
	quit.terminate = func() { close(ended) }
	answer := call(t, b, "ui.quit", map[string]any{"confirmed": true})
	require.Equal(t, "UNSAVED", answer["code"])
	assert.Len(t, answer["documents"], 1, "only what is open is a question")
	ok(t, b, "ui.quit", map[string]any{"confirmed": true, "discard": []any{d["docId"]}})
	<-ended
	b = again(t, b)
	list := listed(t, b)
	require.Len(t, list, 1)
	assert.Equal(t, path, list[0].(map[string]any)["path"])
}

// The test runs again in a namespace of its own, where it may mount a small disk.
func TestChangesComeBackFromAFullDisk(t *testing.T) {
	const inside = "DPDF_TEST_SMALL_DISK"
	if os.Getenv(inside) == "" {
		child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v", "-test.timeout=5m")
		child.Env = append(os.Environ(), inside+"=1")
		child.SysProcAttr = &syscall.SysProcAttr{
			Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
			UidMappings: []syscall.SysProcIDMap{{HostID: os.Getuid(), Size: 1}},
			GidMappings: []syscall.SysProcIDMap{{HostID: os.Getgid(), Size: 1}},
		}
		out, err := child.CombinedOutput()
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOSPC) {
			t.Skip("no user namespaces here")
		}
		require.NoError(t, err, "%s", out)
		return
	}

	b := startBackend(t)
	disk := filepath.Join(os.Getenv("XDG_STATE_HOME"), "dpdf", "recovery")
	require.NoError(t, os.MkdirAll(disk, 0o700))
	require.NoError(t, syscall.Mount("tmpfs", disk, "tmpfs", 0, "size=1m"))
	t.Cleanup(func() { _ = syscall.Unmount(disk, syscall.MNT_DETACH) })
	leftBehindDocument(t, b, pdftest.Text(1), "")
	b.Close()
	require.ErrorIs(t, os.WriteFile(filepath.Join(disk, "full"), make([]byte, 2<<20), 0o600), syscall.ENOSPC)
	b = again(t, b)
	told := events(t, b, "recovery")

	d := ok(t, b, "recovery.open", map[string]any{"id": listed(t, b)[0].(map[string]any)["id"]})
	assert.Equal(t, []any{2.0, true}, []any{d["rev"], d["dirty"]})
	long := map[string]any{"type": "meta.set", "title": strings.Repeat("x", 10_000)}
	ok(t, b, "doc.edit", map[string]any{"docId": d["docId"], "baseRev": 2, "op": long})
	assert.Equal(t, map[string]any{"code": "NOSPACE"}, next(t, told))
	ok(t, b, "doc.save", map[string]any{"docId": d["docId"], "path": filepath.Join(t.TempDir(), "elsewhere.pdf")})
}
