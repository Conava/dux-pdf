package e2e

import (
	"bytes"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
	"github.com/Conava/dux-pdf/core/internal/pdfwrite"
	"github.com/Conava/dux-pdf/core/internal/recovery"
)

func (a *app) recoveryRoot() string { return filepath.Join(a.root, "state", "dpdf", "recovery") }

func (a *app) keptFolders() []string {
	a.t.Helper()
	entries, err := os.ReadDir(a.recoveryRoot())
	if !os.IsNotExist(err) {
		require.NoError(a.t, err)
	}
	var folders []string
	for _, entry := range entries {
		folders = append(folders, filepath.Join(a.recoveryRoot(), entry.Name()))
	}
	return folders
}

type onDisk struct {
	changes, saves int
	draft, clean   bool
}

// kept waits until the folder of the document that was opened from path has everything on disk.
func (a *app) kept(path, password string, want onDisk) string {
	a.t.Helper()
	var found string
	await.Until(a.t, func() bool {
		for _, folder := range a.keptFolders() {
			if now, start, ok := readCopy(a.t, folder, password); ok && start == path && now == want {
				found = folder
				return true
			}
		}
		return false
	}, fmt.Sprintf("%+v of %s on disk", want, path))
	return found
}

// readCopy leaves the folder itself alone, since the app has its lock.
func readCopy(t *testing.T, folder, password string) (found onDisk, start string, ok bool) {
	root, err := os.MkdirTemp(t.TempDir(), "copy")
	require.NoError(t, err)
	copied := filepath.Join(root, "f")
	if os.CopyFS(copied, os.DirFS(folder)) != nil {
		return found, "", false
	}
	found.clean = os.Remove(filepath.Join(copied, "clean")) == nil
	folders := recovery.Open(root).Claim(1)
	if len(folders) == 0 {
		return found, "", false
	}
	defer folders[0].Release()
	content, err := folders[0].Read(password)
	if err != nil {
		return found, "", false
	}
	for _, entry := range content.Entries {
		if entry.Record.Action == doc.ActionSaved {
			found.saves++
		} else {
			found.changes++
		}
	}
	found.draft = content.Draft != nil
	return found, string(content.Start.Path), true
}

// everything is all the app tells about a document that has a file.
func (a *app) everything(path string) map[string]any {
	a.t.Helper()
	d := a.must("doc.open", map[string]any{"path": path})
	require.Equal(a.t, true, d["existing"])
	delete(d, "existing")
	return a.withContent(d)
}

func (a *app) withContent(d map[string]any) map[string]any {
	a.t.Helper()
	all := maps.Clone(d)
	id := all["docId"]
	delete(all, "docId")
	pages := map[string]any{}
	for _, page := range all["pages"].([]any) {
		page := page.([]any)[0].(string)
		pages[page] = a.must("page.info", map[string]any{"docId": id, "page": page})
	}
	all["content"] = pages
	all["properties"] = a.must("doc.properties", map[string]any{"docId": id})
	all["text"] = a.must("text.copy", map[string]any{"docId": id, "all": true})["text"]
	return all
}

// history goes through everything that undo and redo reach, and back to where the document was.
func (a *app) history(path string) (states []map[string]any) {
	a.t.Helper()
	step := func(method string) bool {
		d := a.must("doc.open", map[string]any{"path": path})
		if d[map[string]string{"doc.undo": "canUndo", "doc.redo": "canRedo"}[method]] != true {
			return false
		}
		a.must(method, map[string]any{"docId": d["docId"], "baseRev": d["rev"]})
		return true
	}
	look := func() {
		state := a.everything(path)
		delete(state, "rev") // each step adds one
		states = append(states, state)
	}
	undone, redone := 0, 0
	for look(); step("doc.undo"); undone++ {
		look()
	}
	for ; step("doc.redo"); redone++ {
		look()
	}
	for ; redone > undone; redone-- {
		require.True(a.t, step("doc.undo"))
	}
	return states
}

func goingDown(states []map[string]any) []map[string]any {
	last := slices.IndexFunc(states, func(state map[string]any) bool { return state["canUndo"] == false })
	return states[:last+1]
}

func (a *app) listed() []map[string]any {
	a.t.Helper()
	list := []map[string]any{}
	for _, item := range a.must("recovery.list", nil)["documents"].([]any) {
		list = append(list, item.(map[string]any))
	}
	return list
}

// recover brings back the only document that waits.
func (a *app) recover(password string) map[string]any {
	a.t.Helper()
	list := a.listed()
	require.Len(a.t, list, 1)
	return a.must("recovery.open", map[string]any{"id": list[0]["id"], "password": password})
}

func textBox(page, text string) map[string]any {
	return map[string]any{"type": "annot.add", "annots": []any{map[string]any{
		"page": page, "kind": "textbox", "rect": []float64{80, 300, 200, 30}, "fontSize": 14, "color": "#cc0000", "text": text,
	}}}
}

func insertFile(after, path, password string) map[string]any {
	return map[string]any{"type": "pages.insert", "after": after, "from": map[string]any{"kind": "file", "path": path, "password": password}}
}

func title(text string) map[string]any { return map[string]any{"type": "meta.set", "title": text} }

func TestAfterAKillADocumentComesBackAsItWas(t *testing.T) {
	a := startApp(t)
	path := write(t, filepath.Join(a.root, "review.pdf"), pdftest.Annotations())
	extra := write(t, filepath.Join(a.root, "extra.pdf"), pdftest.Text(3))
	figure := write(t, filepath.Join(a.root, "figure.png"), picture(t))

	d := a.open(path)
	at := func(x float64) map[string]any { return map[string]any{"page": d.pages[0], "x": x, "y": 138.0} }
	a.change(d, "text.markup", map[string]any{"kind": "highlight", "color": "#33cc66", "from": at(62), "to": at(200), "unit": "word"})
	a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	a.edit(d, textBox(d.pages[0], "Text that was finished"))
	a.edit(d, title("A new title"))
	a.edit(d, insertFile(d.pages[0], figure, ""))
	a.edit(d, insertFile(d.pages[1], extra, ""))
	a.must("doc.save", map[string]any{"docId": d.id})
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	foreign, _ := a.findAnnot(d, "Check this line")
	a.edit(d, map[string]any{"type": "annot.update", "id": foreign, "text": "Checked"})
	a.edit(d, map[string]any{"type": "pages.rotate", "pages": []string{d.pages[1]}, "by": 90})
	a.edit(d, map[string]any{"type": "pages.delete", "pages": []string{d.pages[0]}})
	for _, method := range []string{"doc.undo", "doc.undo", "doc.redo"} {
		a.change(d, method, map[string]any{})
	}
	history := a.history(path)
	require.Len(t, history, 16, "7 steps back and 8 forth")
	before := a.everything(path)
	assert.Equal(t, []any{true, 6.0}, []any{before["dirty"], before["savedRev"]})
	a.must("doc.draft", map[string]any{"docId": d.id, "baseRev": before["rev"], "ops": []any{textBox(d.pages[1], "Not finished")}})
	a.kept(path, "", onDisk{changes: int(before["rev"].(float64)) - 1, saves: 1, draft: true})
	require.NoError(t, os.Remove(extra))
	require.NoError(t, os.Remove(figure))
	a.kill()

	b := startWindow(t, a.root)
	list := b.listed()
	require.Len(t, list, 1)
	assert.Equal(t, map[string]any{"id": "r1", "path": path, "title": "review.pdf", "locked": false}, list[0])
	back := b.must("recovery.open", map[string]any{"id": "r1"})
	assert.Equal(t, []any{false, false, "edit", true}, []any{back["existing"], back["draftLost"], back["mode"], back["dirty"]})
	assert.Empty(t, b.listed(), "it is open now")
	assert.Equal(t, before["rev"].(float64)+1, back["rev"], "the draft is one more step")
	d = opened(back)
	b.findAnnot(d, "Not finished")
	b.must("doc.undo", map[string]any{"docId": d.id, "baseRev": back["rev"]})

	after := b.everything(path)
	before["rev"], before["canRedo"] = before["rev"].(float64)+2, true
	assert.Equal(t, before, after)
	now, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, saved, now, "the file is as it was saved")

	// The draft took the place of the step to redo, as any change does.
	was, is := goingDown(history), goingDown(b.history(path))
	require.Len(t, is, len(was))
	for i := range was {
		if i == 0 {
			was[i]["canRedo"] = true
		}
		assert.Equal(t, was[i], is[i], "%d steps back", i)
	}
	b.must("doc.save", map[string]any{"docId": d.id})
	b.quit()
}

// Changes that weren't saved come back at a start after an app that ended without the window's yes.
func TestNothingComesBackThatWasSavedOrGivenUp(t *testing.T) {
	type situation struct {
		path string
		d    *document
	}
	begin := func(t *testing.T) (*app, situation) {
		a := startApp(t)
		path := write(t, filepath.Join(a.root, "text.pdf"), pdftest.Text(2))
		d := a.open(path)
		a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
		a.edit(d, title("one"))
		return a, situation{path, d}
	}
	for name, test := range map[string]struct {
		do   func(a *app, s situation)
		back bool
	}{
		"saved": {do: func(a *app, s situation) {
			a.must("doc.save", map[string]any{"docId": s.d.id})
			a.kept(s.path, "", onDisk{changes: 1, saves: 1, clean: true})
			a.kill()
		}},
		"undone to the saved state": {do: func(a *app, s situation) {
			a.must("doc.save", map[string]any{"docId": s.d.id})
			a.edit(s.d, title("two"))
			a.change(s.d, "doc.undo", map[string]any{})
			a.kept(s.path, "", onDisk{changes: 3, saves: 1, clean: true})
			a.kill()
		}},
		"undone, but something is unfinished": {back: true, do: func(a *app, s situation) {
			a.change(s.d, "doc.undo", map[string]any{})
			a.must("doc.draft", map[string]any{"docId": s.d.id, "baseRev": s.d.rev, "ops": []any{textBox(s.d.pages[0], "x")}})
			a.kept(s.path, "", onDisk{changes: 2, draft: true})
			a.kill()
		}},
		"undone while something from before is unfinished": {do: func(a *app, s situation) {
			a.must("doc.draft", map[string]any{"docId": s.d.id, "baseRev": s.d.rev, "ops": []any{textBox(s.d.pages[0], "x")}})
			a.change(s.d, "doc.undo", map[string]any{})
			a.kept(s.path, "", onDisk{changes: 2, clean: true})
			a.kill()
		}},
		"the unfinished given up": {do: func(a *app, s situation) {
			a.change(s.d, "doc.undo", map[string]any{})
			a.must("doc.draft", map[string]any{"docId": s.d.id, "baseRev": s.d.rev, "ops": []any{textBox(s.d.pages[0], "x")}})
			a.kept(s.path, "", onDisk{changes: 2, draft: true})
			a.must("doc.draft", map[string]any{"docId": s.d.id, "baseRev": s.d.rev, "ops": []any{}})
			a.kept(s.path, "", onDisk{changes: 2, clean: true})
			a.kill()
		}},
		"closed": {do: func(a *app, s situation) {
			a.must("doc.close", map[string]any{"docId": s.d.id, "discard": true})
			assert.Empty(a.t, a.keptFolders())
			a.kill()
		}},
		"a confirmed quit": {do: func(a *app, s situation) {
			a.must("ui.quit", map[string]any{"confirmed": true, "discard": []any{s.d.id}})
			assert.Empty(a.t, a.keptFolders())
			a.hasEnded()
		}},
		"a plain end": {back: true, do: func(a *app, _ situation) { a.quit() }},
	} {
		t.Run(name, func(t *testing.T) {
			a, s := begin(t)
			test.do(a, s)
			b := startWindow(t, a.root)
			assert.Len(t, b.listed(), map[bool]int{true: 1}[test.back])
			if !test.back {
				assert.Empty(t, b.keptFolders())
			}
			b.quit()
		})
	}
}

func TestANewDocumentThatWasNeverSavedComesBack(t *testing.T) {
	a := startApp(t)
	d := opened(a.must("doc.new", nil))
	a.edit(d, textBox(d.pages[0], "Only here"))
	events := a.subscribe("doc")
	a.edit(d, title("Unsaved"))
	event := next(t, events)
	before := a.withContent(map[string]any{"docId": d.id, "pages": []any{[]any{d.pages[0]}}})
	a.kept("", "", onDisk{changes: 2})
	a.kill()

	b := startWindow(t, a.root)
	list := b.listed()
	require.Len(t, list, 1)
	assert.Equal(t, map[string]any{"id": "r1", "path": "", "title": "", "locked": false}, list[0])
	back := b.must("recovery.open", map[string]any{"id": "r1"})
	for _, key := range []string{"rev", "savedRev", "dirty", "canUndo", "canRedo", "mode", "title", "path"} {
		assert.Equal(t, event[key], back[key], key)
	}
	after := b.withContent(map[string]any{"docId": back["docId"], "pages": []any{[]any{d.pages[0]}}})
	assert.Equal(t, before, after)
	path := filepath.Join(a.root, "new.pdf")
	b.must("doc.save", map[string]any{"docId": back["docId"], "path": path})
	b.must("doc.close", map[string]any{"docId": back["docId"]})
	b.findAnnot(b.open(path), "Only here")
	b.quit()
}

func TestAProtectedDocumentComesBackWithItsPasswords(t *testing.T) {
	const second = "the-other-password"
	a := startApp(t)
	path := write(t, filepath.Join(a.root, "secret.pdf"), pdftest.Password())
	locked, err := pdfwrite.Encrypt(t.Context(), pdftest.Links(), second)
	require.NoError(t, err)
	inserted := write(t, filepath.Join(a.root, "inserted-locked.pdf"), locked)
	plain := write(t, filepath.Join(a.root, "inserted-plain.pdf"), pdftest.Text(2))

	d := opened(a.must("doc.open", map[string]any{"path": path, "password": pdftest.UserPassword}))
	a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	a.edit(d, textBox(d.pages[0], "Confidential remark"))
	a.edit(d, insertFile(d.pages[0], plain, ""))
	a.edit(d, insertFile(d.pages[1], inserted, second))
	before := a.everything(path)
	a.must("doc.draft", map[string]any{"docId": d.id, "baseRev": d.rev, "ops": []any{textBox(d.pages[1], "Confidential draft")}})
	a.kept(path, pdftest.UserPassword, onDisk{changes: 3, draft: true})
	nothingReadable := func() {
		t.Helper()
		secrets := []string{"Confidential", pdftest.UserPassword, second, "inserted-", "/Type/Page"}
		require.NoError(t, filepath.WalkDir(a.recoveryRoot(), func(file string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := os.ReadFile(file)
			for _, secret := range secrets {
				if filepath.Base(file) == "s1.pdf" && secret == "/Type/Page" {
					continue // the opened file, which protects itself
				}
				assert.False(t, bytes.Contains(data, []byte(secret)), "%s has %q", file, secret)
			}
			return err
		}))
	}
	nothingReadable()
	a.kill()

	b := startWindow(t, a.root)
	list := b.listed()
	require.Len(t, list, 1)
	assert.Equal(t, true, list[0]["locked"])
	for _, test := range []struct {
		password, name string
		wrong          bool
	}{
		{"", "secret.pdf", false},
		{"guess", "secret.pdf", true},
		{pdftest.UserPassword, "inserted-locked.pdf", false},
		{"guess", "inserted-locked.pdf", true},
		{pdftest.UserPassword, "inserted-locked.pdf", true},
	} {
		answer := b.call("recovery.open", map[string]any{"id": "r1", "password": test.password})
		assert.Equal(t, []any{"PASSWORD", test.name, test.wrong}, []any{answer["code"], answer["name"], answer["wrong"]}, "%+v", test)
	}
	require.Len(t, b.listed(), 1)
	back := b.must("recovery.open", map[string]any{"id": "r1", "password": second})
	assert.Equal(t, false, back["draftLost"])
	b.findAnnot(opened(back), "Confidential draft")
	b.must("doc.undo", map[string]any{"docId": back["docId"], "baseRev": back["rev"]})
	after := b.everything(path)
	before["rev"], before["canRedo"] = before["rev"].(float64)+2, true
	assert.Equal(t, before, after)
	nothingReadable()
	log := b.stderr.String()
	for _, secret := range []string{"Confidential", pdftest.UserPassword, second, "inserted-"} {
		assert.NotContains(t, log, secret)
	}
	b.must("doc.save", map[string]any{"docId": back["docId"]})
	b.must("doc.close", map[string]any{"docId": back["docId"]})
	assert.Equal(t, "PASSWORD", b.call("doc.open", map[string]any{"path": path})["code"], "still protected")
	b.quit()
}

func TestADocumentThatKillsTheAppIsSetAsideAfterThreeTries(t *testing.T) {
	a := startApp(t)
	bad := write(t, filepath.Join(a.root, "bad.pdf"), pdftest.Text(1))
	d := a.open(bad)
	a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	a.edit(d, title("bad"))
	a.must("doc.draft", map[string]any{"docId": d.id, "baseRev": d.rev, "ops": []any{textBox(d.pages[0], "the cause")}})
	a.kept(bad, "", onDisk{changes: 1, draft: true})
	a.kill()

	for try := 1; try <= 3; try++ {
		b := startWindow(t, a.root)
		back := b.recover("")
		assert.Equal(t, 3.0, back["rev"], "try %d: with what was unfinished, once", try)
		b.kept(bad, "", onDisk{changes: int(back["rev"].(float64)) - 1})
		b.kill()
	}

	b := startWindow(t, a.root)
	good := write(t, filepath.Join(a.root, "good.pdf"), pdftest.Text(1))
	d = b.open(good)
	b.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	b.edit(d, title("good"))
	b.kept(good, "", onDisk{changes: 1})
	b.kill()

	b = startWindow(t, a.root)
	list := b.listed()
	require.Len(t, list, 2)
	assert.Equal(t, []any{good, bad}, []any{list[0]["path"], list[1]["path"]}, "the fewest tries first")
	assert.Equal(t, "RECOVERY", b.call("recovery.open", map[string]any{"id": list[1]["id"]})["code"])
	b.must("recovery.open", map[string]any{"id": list[0]["id"]})
	assert.Len(t, b.keptFolders(), 2, "what was set aside is still there")
	b.kill()

	b = startWindow(t, a.root)
	list = b.listed()
	require.Len(t, list, 1)
	assert.Equal(t, good, list[0]["path"])
	b.quit()
}

func TestTheDocumentsOfTwoKilledWindowsComeBackInOne(t *testing.T) {
	one := startApp(t)
	two := startWindow(t, one.root)
	before := map[string]map[string]any{}
	for name, a := range map[string]*app{"one": one, "two": two} {
		path := write(t, filepath.Join(one.root, name+".pdf"), pdftest.Annotations())
		d := a.open(path)
		a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
		a.edit(d, textBox(d.pages[0], "written in "+name))
		a.edit(d, title(name))
		a.kept(path, "", onDisk{changes: 2})
		before[path] = a.everything(path)
	}
	assert.Empty(t, two.listed(), "the other window lives")
	one.kill()
	two.kill()

	b := startWindow(t, one.root)
	list := b.listed()
	require.Len(t, list, 2)
	for _, item := range list {
		b.must("recovery.open", map[string]any{"id": item["id"]})
	}
	for path, wanted := range before {
		assert.Equal(t, wanted, b.everything(path))
	}
	b.quit()
}

// Wherever a save is cut off, the file is the old or the new one and no change is lost.
func TestAKillInTheMiddleOfASave(t *testing.T) {
	// The race detector makes a save about ten times as slow, so fewer pages take as long to write.
	pages := 200
	if pdftest.RaceDetector {
		pages = 40
	}
	for _, wait := range []time.Duration{0, 40, 120} {
		t.Run((wait * time.Millisecond).String(), func(t *testing.T) {
			a := startApp(t)
			original := pdftest.Text(pages)
			path := write(t, filepath.Join(a.root, "text.pdf"), original)
			d := a.open(path)
			a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
			a.edit(d, textBox(d.pages[0], "Never lost"))
			a.edit(d, map[string]any{"type": "pages.delete", "pages": []string{d.pages[1]}})
			before := a.everything(path)
			a.kept(path, "", onDisk{changes: 2})
			_, err := a.conn.Write([]byte(`{"id":99,"method":"doc.save","params":{"docId":"` + d.id + `"}}` + "\n"))
			require.NoError(t, err)
			time.Sleep(wait * time.Millisecond) //nolint:forbidigo // picks a moment to kill, and each is right
			a.kill()

			now, err := os.ReadFile(path)
			require.NoError(t, err)
			written := !bytes.Equal(original, now)
			b := startWindow(t, a.root)
			list := b.listed()
			t.Logf("file written: %v, comes back: %d", written, len(list))
			if len(list) == 0 {
				require.True(t, written, "neither saved nor kept")
				b.findAnnot(b.open(path), "Never lost")
				b.quit()
				return
			}
			back := b.recover("")
			after := b.everything(path)
			for _, all := range []map[string]any{before, after} {
				delete(all["properties"].(map[string]any)["file"].(map[string]any), "size")
			}
			if after["dirty"] == true {
				assert.Equal(t, before, after)
			}
			answer := b.call("doc.save", map[string]any{"docId": back["docId"]})
			if written && after["dirty"] == true {
				assert.Equal(t, "CHANGED", answer["code"], "asks before it replaces what is there")
				b.must("doc.save", map[string]any{"docId": back["docId"], "overwrite": true})
			} else {
				assert.Equal(t, true, answer["ok"])
			}
			b.quit()
		})
	}
}

// The file is written first and the log then, so a kill in between leaves changes that the file has already.
func TestAKillBetweenTheFileAndTheLogAsksBeforeTheNextSave(t *testing.T) {
	a := startApp(t)
	path := write(t, filepath.Join(a.root, "text.pdf"), pdftest.Text(2))
	d := a.open(path)
	a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	a.edit(d, textBox(d.pages[0], "In both"))
	before := a.everything(path)
	folder := a.kept(path, "", onDisk{changes: 1})
	log, err := os.ReadFile(filepath.Join(folder, "log"))
	require.NoError(t, err)
	a.must("doc.save", map[string]any{"docId": d.id})
	a.kept(path, "", onDisk{changes: 1, saves: 1, clean: true})
	a.kill()
	require.NoError(t, os.WriteFile(filepath.Join(folder, "log"), log, 0o600))
	require.NoError(t, os.Remove(filepath.Join(folder, "clean")))
	saved, err := os.ReadFile(path)
	require.NoError(t, err)

	b := startWindow(t, a.root)
	back := b.recover("")
	after := b.everything(path)
	for _, all := range []map[string]any{before, after} {
		delete(all["properties"].(map[string]any)["file"].(map[string]any), "size")
	}
	assert.Equal(t, before, after)
	assert.Equal(t, "CHANGED", b.call("doc.save", map[string]any{"docId": back["docId"]})["code"])
	now, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, saved, now)
	b.must("doc.save", map[string]any{"docId": back["docId"], "overwrite": true})
	b.quit()
}

func TestAKillWhileEditingCostsOnlyTheLastChanges(t *testing.T) {
	a := startApp(t)
	path := write(t, filepath.Join(a.root, "text.pdf"), pdftest.Text(1))
	d := a.open(path)
	a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	a.edit(d, title("0"))
	a.kept(path, "", onDisk{changes: 1})
	titles := map[float64]string{d.rev: "0"}
	// The kill comes while the edits after this one are written.
	const written = 30
	var onDiskRev float64
	for i := 1; i < 60; i++ {
		if i%5 == 4 {
			a.change(d, "doc.undo", map[string]any{})
			titles[d.rev] = strconv.Itoa(i - 2)
			continue
		}
		a.edit(d, title(strconv.Itoa(i)))
		titles[d.rev] = strconv.Itoa(i)
		if i == written {
			a.kept(path, "", onDisk{changes: written + 1})
			onDiskRev = d.rev
		}
	}
	a.kill()

	b := startWindow(t, a.root)
	back := b.recover("")
	rev := back["rev"].(float64)
	t.Logf("%v of %v changes are back", rev-1, d.rev-1)
	assert.Equal(t, titles[rev], b.everything(path)["properties"].(map[string]any)["meta"].(map[string]any)["title"])
	assert.GreaterOrEqual(t, rev, onDiskRev, "what was on disk is back")
	b.quit()
}
