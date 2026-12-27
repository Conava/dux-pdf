package backend

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/desktop"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

func previewsOf(t *testing.T, b *Backend) *previewModule {
	t.Helper()
	for _, m := range b.modules {
		if p, ok := m.(*previewModule); ok {
			return p
		}
	}
	t.Fatal("no preview module")
	return nil
}

// startPreviews starts a backend that gives up on no file and no list, however slow the machine is.
func startPreviews(t *testing.T) *Backend {
	t.Helper()
	b := startBackend(t)
	previewsOf(t, b).maker.GiveUp = func(string) <-chan time.Time { return nil }
	previewsOf(t, b).desk.Late = patient
	return b
}

func patient() func(int) <-chan time.Time {
	return func(int) <-chan time.Time { return nil }
}

// entryOf waits for the entry of path to have what is wanted, as facts are recorded after the answer to the opening.
func entryOf(t *testing.T, b *Backend, path string, want func(map[string]any) bool) map[string]any {
	t.Helper()
	var found map[string]any
	await.Until(t, func() bool {
		for _, item := range call(t, b, "recent.list", nil)["items"].([]any) {
			if entry := item.(map[string]any); entry["path"] == path && want(entry) {
				found = entry
				return true
			}
		}
		return false
	}, "the recent entry of "+path)
	return found
}

func facts(entry map[string]any) map[string]any {
	kept := map[string]any{}
	for _, name := range []string{"page", "pages", "shape", "locked"} {
		if value, ok := entry[name]; ok {
			kept[name] = value
		}
	}
	return kept
}

func wants(t *testing.T, b *Backend, seq int, files ...map[string]any) {
	t.Helper()
	list := []any{}
	for _, f := range files {
		list = append(list, f)
	}
	answer := call(t, b, "preview.set", map[string]any{"seq": seq, "height": 100, "files": list})
	require.Equal(t, map[string]any{"ok": true}, answer)
}

func first(path string) map[string]any { return map[string]any{"path": path} }

func asRead(path string) map[string]any { return map[string]any{"path": path, "read": true} }

func pictureSize(t *testing.T, event map[string]any) [2]int {
	t.Helper()
	data, err := os.ReadFile(event["file"].(string))
	require.NoError(t, err)
	fields := strings.Fields(string(data[:min(len(data), 32)]))
	require.Equal(t, "P6", fields[0])
	w, _ := strconv.Atoi(fields[1])
	h, _ := strconv.Atoi(fields[2])
	require.EqualValues(t, event["w"], w)
	require.EqualValues(t, event["h"], h)
	return [2]int{w, h}
}

// stateFiles are all files below the folders of the app, to see what a preview leaves behind.
func stateFiles(t *testing.T) []string {
	t.Helper()
	var found []string
	for _, name := range []string{"XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME"} {
		root := os.Getenv(name)
		require.NoError(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && !strings.HasSuffix(path, ".lock") {
				found = append(found, strings.TrimPrefix(path, root+"/"))
			}
			return err
		}))
	}
	slices.Sort(found)
	return found
}

func TestTheListHasThePageTheUserWasOnAndThePageCount(t *testing.T) {
	b := startPreviews(t)
	path := writeFixture(t, "report.pdf", pdftest.Text(5))
	opened := call(t, b, "doc.open", map[string]any{"path": path})

	entry := entryOf(t, b, path, func(e map[string]any) bool { return e["pages"] != nil })
	assert.Equal(t, map[string]any{"pages": 5.0, "shape": entry["shape"]}, facts(entry), "no page before one is known")
	assert.InDelta(t, 595.0/842, entry["shape"].(float64), 0.01)

	at := map[string]any{"docId": opened["docId"], "page": pageID(opened, 3), "y": 1.0, "zoom": 1.0}
	require.Equal(t, true, call(t, b, "position.set", at)["ok"])
	entry = entryOf(t, b, path, func(e map[string]any) bool { return e["page"] != nil })
	assert.Equal(t, map[string]any{"page": 4.0, "pages": 5.0, "shape": entry["shape"]}, facts(entry))

	// another program makes it shorter
	require.NoError(t, os.WriteFile(path, pdftest.Text(2), 0o600))
	entry = entryOf(t, b, path, func(map[string]any) bool { return true })
	assert.Empty(t, facts(entry), "what was known of the old file says nothing")
}

func TestAProtectedFileIsListedAsSuch(t *testing.T) {
	b := startPreviews(t)
	path := writeFixture(t, "secret.pdf", pdftest.Password())
	answer := call(t, b, "doc.open", map[string]any{"path": path, "password": pdftest.UserPassword})
	require.Equal(t, true, answer["ok"], answer)

	entry := entryOf(t, b, path, func(e map[string]any) bool { return e["locked"] != nil })

	assert.Equal(t, true, entry["locked"])
}

func TestPreviewsShowTheFirstPageAndThePageReadLast(t *testing.T) {
	b := startPreviews(t)
	path := writeFixture(t, "mixed.pdf", pdftest.Mixed())
	made := events(t, b, "previews")

	wants(t, b, 1, first(path))
	event := await.Next(t, made, "the first page")
	assert.Equal(t, path, event["path"])
	assert.Nil(t, event["read"])
	size := pictureSize(t, event)
	assert.Equal(t, 100, size[1])

	// as remembered from reading it, without the app having it open now
	previewsOf(t, b).desk.SetPosition(path, desktop.Position{Page: 1, Zoom: 1})
	wants(t, b, 2, asRead(path))
	event = await.Next(t, made, "the page read last")
	assert.Equal(t, true, event["read"])
	assert.NotEqual(t, size, pictureSize(t, event), "page 2 of the fixture has another shape")
}

func TestAPreviewIsNotAnOpening(t *testing.T) {
	b := startPreviews(t)
	path := writeFixture(t, "seen.pdf", pdftest.Text(7))
	made := events(t, b, "previews")

	wants(t, b, 1, first(path))
	require.Nil(t, await.Next(t, made, "the preview")["error"])

	assert.Empty(t, call(t, b, "recent.list", nil)["items"])
	_, ok := previewsOf(t, b).desk.Position(path)
	assert.False(t, ok, "no position")
	b.Close()
	assert.Equal(t, []string{"dpdf/positions.json"}, stateFiles(t), "only the page count, and no journal")
}

func TestAPreviewedFileCountsItsPagesForTheNextList(t *testing.T) {
	b := startPreviews(t)
	path := writeFixture(t, "other.pdf", pdftest.Text(7))
	previewsOf(t, b).desk.RecentAdd(path)
	made := events(t, b, "previews")
	assert.Empty(t, facts(entryOf(t, b, path, func(map[string]any) bool { return true })), "an entry from before")

	wants(t, b, 1, first(path))
	require.Nil(t, await.Next(t, made, "the preview")["error"])

	entry := entryOf(t, b, path, func(e map[string]any) bool { return e["pages"] != nil })
	assert.Equal(t, map[string]any{"pages": 7.0, "shape": entry["shape"]}, facts(entry))
}

func TestFilesWithoutAPreviewSayWhy(t *testing.T) {
	b := startPreviews(t)
	made := events(t, b, "previews")
	dir := t.TempDir()
	cases := []struct {
		name string
		data []byte
		code string
	}{
		{"gone.pdf", nil, "NOTFOUND"},
		{"secret.pdf", pdftest.Password(), "PASSWORD"},
		{"text.pdf", pdftest.NotAPDF(), "NOTPDF"},
		{"cut.pdf", []byte("%PDF-1.7\nnothing else"), "DAMAGED"},
	}
	for i, c := range cases {
		path := filepath.Join(dir, c.name)
		if c.data != nil {
			require.NoError(t, os.WriteFile(path, c.data, 0o600))
		}
		wants(t, b, i+1, first(path))
		event := await.Next(t, made, c.name)
		assert.Equal(t, map[string]any{"path": path, "error": c.code}, event, c.name)
	}
	secret := filepath.Join(dir, "secret.pdf")
	previewsOf(t, b).desk.RecentAdd(secret)
	assert.Equal(t, true, entryOf(t, b, secret, func(e map[string]any) bool { return e["locked"] != nil })["locked"])
	assert.Empty(t, previewFiles(t, b), "and no picture of any of them")
}

func previewFiles(t *testing.T, b *Backend) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(b.tileFolder, "preview-*"))
	require.NoError(t, err)
	return found
}

// hang makes opening the files with "dead" in their name wait until the test ends, like on a drive that doesn't answer.
func hang(t *testing.T, b *Backend, giveUp <-chan time.Time) <-chan string {
	t.Helper()
	maker := previewsOf(t, b).maker
	answers := make(chan struct{})
	t.Cleanup(func() { close(answers) })
	asked := make(chan string, 8)
	open := maker.Open
	maker.Open = func(path string) (*os.File, os.FileInfo, error) {
		if strings.Contains(path, "dead") {
			asked <- path
			<-answers
			return nil, nil, context.Canceled
		}
		return open(path)
	}
	maker.GiveUp = func(string) <-chan time.Time { return giveUp }
	return asked
}

func TestADriveThatDoesNotAnswerHoldsUpNoOtherPreview(t *testing.T) {
	b := startPreviews(t)
	late := make(chan time.Time, 1)
	late <- time.Time{}
	hang(t, b, late)
	made := events(t, b, "previews")
	good := writeFixture(t, "good.pdf", pdftest.Text(1))

	wants(t, b, 1, first("/dead/a.pdf"), first(good))

	assert.Equal(t, map[string]any{"path": "/dead/a.pdf", "error": "TIMEOUT"}, await.Next(t, made, "the dead one"))
	assert.Equal(t, good, await.Next(t, made, "the good one")["path"])
}

func TestLeavingThePageStopsThePreviews(t *testing.T) {
	b := startPreviews(t)
	asked := hang(t, b, nil)
	made := events(t, b, "previews")
	waiting := writeFixture(t, "waiting.pdf", pdftest.Text(1))
	later := writeFixture(t, "later.pdf", pdftest.Text(1))
	wants(t, b, 2, first("/dead/b.pdf"), first(waiting))
	await.Next(t, asked, "the preview that hangs")

	wants(t, b, 3)
	wants(t, b, 1, first(waiting)) // a request that was overtaken
	wants(t, b, 4, first(later))

	assert.Equal(t, later, await.Next(t, made, "the preview asked for afterwards")["path"])
	assert.Len(t, previewFiles(t, b), 1, "the one that was waiting is not drawn")
}

func TestNoPictureStaysWhenTheAppEnds(t *testing.T) {
	b := startPreviews(t)
	made := events(t, b, "previews")
	wants(t, b, 1, first(writeFixture(t, "a.pdf", pdftest.Text(1))))
	picture := await.Next(t, made, "the preview")["file"].(string)
	require.FileExists(t, picture)

	b.Close()

	assert.NoDirExists(t, filepath.Dir(picture))
}

func TestRemovingAFileFromTheListDropsItsPreview(t *testing.T) {
	b := startPreviews(t)
	made := events(t, b, "previews")
	path := writeFixture(t, "a.pdf", pdftest.Text(1))
	wants(t, b, 1, first(path))
	picture := await.Next(t, made, "the preview")["file"].(string)

	require.Equal(t, true, call(t, b, "recent.remove", map[string]any{"path": path})["ok"])

	assert.NoFileExists(t, picture)
}

func TestShowInFolderIsOnlyForListedFiles(t *testing.T) {
	bin, seen := t.TempDir(), filepath.Join(t.TempDir(), "shown")
	require.NoError(t, os.WriteFile(filepath.Join(bin, "xdg-open"), []byte("#!/bin/sh\nprintf %s \"$1\" > '"+seen+"'\n"), 0o700))
	t.Setenv("PATH", bin)
	b := startPreviews(t)
	path := writeFixture(t, "a.pdf", pdftest.Text(1))
	code := func() string {
		client, err := ipc.Dial(b.SocketPath())
		require.NoError(t, err)
		defer client.Close()
		resp, err := client.Call(ipc.Request{ID: 1, Method: "recent.show", Params: map[string]any{"path": path}})
		require.NoError(t, err)
		code, _ := (*resp.Result).(map[string]any)["code"].(string)
		return code
	}

	previewsOf(t, b).desk.RecentAdd(writeFixture(t, "listed.pdf", pdftest.Text(1)))
	assert.Equal(t, "NOTFOUND", code(), "not on the list, which has another file")
	previewsOf(t, b).desk.RecentAdd(path)
	assert.Empty(t, code())

	shown, err := os.ReadFile(seen)
	require.NoError(t, err)
	assert.Equal(t, filepath.Dir(path), string(shown))
}
