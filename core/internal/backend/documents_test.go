package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
	"github.com/Conava/dux-pdf/core/internal/session"
)

func writeFixture(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

func openFixture(t *testing.T, b *Backend, data []byte) map[string]any {
	t.Helper()
	answer := call(t, b, "doc.open", map[string]any{"path": writeFixture(t, "test.pdf", data)})
	require.Equal(t, true, answer["ok"], answer)
	return answer
}

func pageID(answer map[string]any, index int) string {
	return answer["pages"].([]any)[index].([]any)[0].(string)
}

func next(t *testing.T, from <-chan map[string]any) map[string]any {
	t.Helper()
	return await.Next(t, from, "an event")
}

// held lets no scan get on before release is closed, unless it is stopped.
type held struct {
	engine.Engine
	release chan struct{}
}

func (h held) With(ctx context.Context, src *engine.Source, prio engine.Priority, fn func(engine.Doc) error) error {
	if prio == engine.Background {
		select {
		case <-h.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return h.Engine.With(ctx, src, prio, fn)
}

// holdScans is for a test that must know that a scan has not finished.
func holdScans(t *testing.T, b *Backend) (release func()) {
	t.Helper()
	store := storeOf(t, b)
	real, open := store.Engine, make(chan struct{})
	store.Engine = held{real, open}
	release = sync.OnceFunc(func() { close(open) })
	t.Cleanup(func() {
		release()
		await.Until(t, func() bool { return !scanning() }, "the scans to end")
		store.Engine = real
	})
	return release
}

func storeOf(t *testing.T, b *Backend) *session.Store {
	t.Helper()
	for _, m := range b.modules {
		if d, ok := m.(*documentsModule); ok {
			return d.store
		}
	}
	t.Fatal("no documents module")
	return nil
}

func running(function string) bool {
	stacks := make([]byte, 4<<20)
	return strings.Contains(string(stacks[:runtime.Stack(stacks, true)]), function)
}

func scanning() bool { return running("session.(*Session).scan") }

// Every backend compiles PDFium anew, so these share one.
func TestDocuments(t *testing.T) {
	b := startBackend(t)
	for name, test := range map[string]func(*testing.T, *Backend){
		"aPasswordIsAskedForAndNeverRepeated":     aPasswordIsAskedForAndNeverRepeated,
		"modeSwitchesAnswerAfterTheirEvent":       modeSwitchesAnswerAfterTheirEvent,
		"outlineLeadsToPagesAndEnds":              outlineLeadsToPagesAndEnds,
		"aPageListsItsSafeLinksAndItsAnnotations": aPageListsItsSafeLinksAndItsAnnotations,
		"aScanFindsTheAnnotationsOfAllPages":      aScanFindsTheAnnotationsOfAllPages,
		"aScanCountsThePagesItCanNotRead":         aScanCountsThePagesItCanNotRead,
		"aStoppedScanSendsNothingMore":            aStoppedScanSendsNothingMore,
		"propertiesDescribeTheDocumentAndItsFile": propertiesDescribeTheDocumentAndItsFile,
		"readingGoesOnWhereItStopped":             readingGoesOnWhereItStopped,
		"aNewDocumentIsEmptyAndCanBeClosedAtOnce": aNewDocumentIsEmptyAndCanBeClosedAtOnce,
		"selectingCopyingAndSearching":            selectingCopyingAndSearching,
		"settingsAreReadAndChanged":               settingsAreReadAndChanged,
		"everySettingIsCheckedAndStored":          everySettingIsCheckedAndStored,
		"closingEndsScanAndDrawing":               closingEndsScanAndDrawing,
		"aLongDocumentOpensAtOnce":                aLongDocumentOpensAtOnce,
	} {
		t.Run(name, func(t *testing.T) { test(t, b) })
	}
}

func aPasswordIsAskedForAndNeverRepeated(t *testing.T, b *Backend) {
	logFile := filepath.Join(t.TempDir(), "log")
	require.NoError(t, log.SetLogFile(logFile))
	log.SetLevel("debug")
	t.Cleanup(func() {
		log.SetLevel("info")
		_ = log.SetLogFile("")
	})
	docs := events(t, b, "doc")
	path := writeFixture(t, "secret.pdf", pdftest.Password())
	const wrong = "wr0ng-passw0rd"

	missing := call(t, b, "doc.open", map[string]any{"path": path})
	assert.Equal(t, "PASSWORD", missing["code"])
	refused := call(t, b, "doc.open", map[string]any{"path": path, "password": wrong})
	assert.Equal(t, "PASSWORD", refused["code"])
	opened := call(t, b, "doc.open", map[string]any{"path": path, "password": pdftest.UserPassword})
	require.Equal(t, true, opened["ok"])
	assert.Equal(t, true, opened["encrypted"])
	assert.Equal(t, true, opened["canEdit"])
	call(t, b, "doc.setMode", map[string]any{"docId": opened["docId"], "mode": "edit"})
	event := next(t, docs)

	logged, err := os.ReadFile(logFile)
	require.NoError(t, err)
	require.Contains(t, string(logged), "PASSWORD")
	seen, err := json.Marshal([]any{missing, refused, opened, event, string(logged)})
	require.NoError(t, err)
	assert.NotContains(t, string(seen), wrong)
	assert.NotContains(t, string(seen), pdftest.UserPassword)
}

func modeSwitchesAnswerAfterTheirEvent(t *testing.T, b *Backend) {
	docs := events(t, b, "doc")
	opened := openFixture(t, b, pdftest.Text(3))
	assert.Equal(t, "browse", opened["mode"])
	assert.Equal(t, true, opened["canEdit"])

	set := func(mode string) map[string]any {
		return call(t, b, "doc.setMode", map[string]any{"docId": opened["docId"], "mode": mode})
	}
	assert.Equal(t, true, set("edit")["ok"])
	event := next(t, docs)
	assert.Equal(t, "edit", event["mode"])
	assert.Equal(t, opened["docId"], event["docId"])
	assert.NotContains(t, event, "pages")
	assert.Equal(t, "INVALID", set("draw")["code"])

	broken := openFixture(t, b, pdftest.BadXref())
	assert.Len(t, broken["pages"], 3)
	assert.Equal(t, true, call(t, b, "doc.setMode", map[string]any{"docId": broken["docId"], "mode": "edit"})["ok"], "a broken table is no hindrance")

	locked := openFixture(t, b, pdftest.Locked())
	assert.Equal(t, false, locked["canEdit"])
	assert.Equal(t, "permissions", locked["editBlock"])
	assert.Equal(t, "NOPERM", call(t, b, "doc.setMode", map[string]any{"docId": locked["docId"], "mode": "edit"})["code"])
}

func outlineLeadsToPagesAndEnds(t *testing.T, b *Backend) {
	opened := openFixture(t, b, pdftest.Links())
	items := call(t, b, "doc.outline", map[string]any{"docId": opened["docId"]})["items"].([]any)
	require.Len(t, items, 4)
	third := items[2].(map[string]any)
	assert.Equal(t, "Section 3", third["title"])
	assert.Equal(t, pageID(opened, 2), third["page"])
	assert.InDelta(t, 842-780, third["y"], 0.01)
	assert.Equal(t, 1.0, items[1].(map[string]any)["level"])
}

func aPageListsItsSafeLinksAndItsAnnotations(t *testing.T, b *Backend) {
	opened := openFixture(t, b, pdftest.Links())
	info := call(t, b, "page.info", map[string]any{"docId": opened["docId"], "page": pageID(opened, 0)})
	assert.Equal(t, 1.0, info["rev"])
	assert.Empty(t, info["annots"])
	links := info["links"].([]any)
	require.Len(t, links, 2, "neither the local file nor the program")
	inner := links[0].(map[string]any)
	assert.Equal(t, pageID(opened, 2), inner["page"])
	assert.InDelta(t, 62, inner["y"], 0.01)
	assert.Equal(t, []any{56.0, 128.0, 124.0, 18.0}, inner["rect"])
	assert.Equal(t, "https://example.org/page", links[1].(map[string]any)["uri"])

	reviewed := openFixture(t, b, pdftest.Annotations())
	annots := call(t, b, "page.info", map[string]any{"docId": reviewed["docId"], "page": pageID(reviewed, 0)})["annots"].([]any)
	var kinds []any
	for _, annot := range annots {
		kinds = append(kinds, annot.(map[string]any)["kind"])
	}
	assert.Equal(t, []any{"highlight", "note", "other", "other", "note"}, kinds, "the popup is no annotation of its own")
	note := annots[1].(map[string]any)
	assert.Equal(t, "A remark in the margin\nwith a second line", note["text"])
	assert.Equal(t, true, note["foreign"])
	assert.Equal(t, "2026-02-03T04:05:06Z", note["modified"])
	assert.Equal(t, []any{400.0, 132.0, 20.0, 20.0}, note["rect"])
	assert.Equal(t, "NOTFOUND", call(t, b, "page.info", map[string]any{"docId": reviewed["docId"], "page": "p0"})["code"])

	odd := openFixture(t, b, bytes.ReplaceAll(pdftest.Annotations(), []byte("/M(D:20260203040506Z)"), []byte("/M(D:99991231235959-01)")))
	annots = call(t, b, "page.info", map[string]any{"docId": odd["docId"], "page": pageID(odd, 0)})["annots"].([]any)
	require.Len(t, annots, 5)
	assert.NotContains(t, annots[0], "modified", "an odd date is left out")
}

func aScanFindsTheAnnotationsOfAllPages(t *testing.T, b *Backend) {
	found := events(t, b, "annots")
	opened := openFixture(t, b, pdftest.Annotations())
	assert.Equal(t, "INVALID", call(t, b, "annots.scan", map[string]any{"docId": opened["docId"]})["code"])
	call(t, b, "annots.scan", map[string]any{"docId": opened["docId"], "scanId": 7})
	count := 0
	for {
		event := next(t, found)
		assert.Equal(t, 7.0, event["scanId"])
		count += len(event["items"].([]any))
		if event["done"] == true {
			break
		}
	}
	assert.Equal(t, 5, count)
}

func aScanCountsThePagesItCanNotRead(t *testing.T, b *Backend) {
	found := events(t, b, "annots")
	opened := openFixture(t, b, pdftest.LongComments())
	call(t, b, "annots.scan", map[string]any{"docId": opened["docId"], "scanId": 1})
	event := next(t, found)
	count := len(event["items"].([]any))
	for event["done"] != true {
		assert.NotContains(t, event, "failed")
		event = next(t, found)
		count += len(event["items"].([]any))
	}
	assert.Equal(t, 1, count)
	assert.Equal(t, 2.0, event["failed"])
}

func aStoppedScanSendsNothingMore(t *testing.T, b *Backend) {
	found := events(t, b, "annots")
	// Without annotations the only event is the one at the end.
	opened := openFixture(t, b, pdftest.Text(3))
	release := holdScans(t, b)
	send := func(method string, scan any) {
		t.Helper()
		require.Equal(t, true, call(t, b, method, map[string]any{"docId": opened["docId"], "scanId": scan})["ok"])
	}
	assert.Equal(t, "INVALID", call(t, b, "annots.stop", map[string]any{"docId": opened["docId"]})["code"])
	send("annots.stop", 1)
	for _, id := range []any{1, []any{1}, map[string]any{"a": 1}} {
		send("annots.scan", id)
		send("annots.stop", id)
		await.Until(t, func() bool { return !scanning() }, "the stopped scan to end")
	}
	send("annots.scan", 2)
	send("annots.stop", 1)
	send("annots.stop", []any{2})
	release()
	assert.Equal(t, 2.0, next(t, found)["scanId"], "stopping another scan leaves this one alone")
}

func propertiesDescribeTheDocumentAndItsFile(t *testing.T, b *Backend) {
	opened := openFixture(t, b, pdftest.Text(3))
	answer := call(t, b, "doc.properties", map[string]any{"docId": opened["docId"]})
	assert.Equal(t, map[string]any{"title": "Test document", "author": "Test Author", "subject": "", "keywords": ""}, answer["meta"])
	file := answer["file"].(map[string]any)
	assert.Equal(t, "1.7", file["version"])
	assert.Equal(t, 3.0, file["pages"])
	assert.Equal(t, float64(len(pdftest.Text(3))), file["size"])
	assert.Equal(t, "2026-01-02T03:04:05Z", file["created"])
	assert.Equal(t, true, file["permissions"].(map[string]any)["print"])
}

func readingGoesOnWhereItStopped(t *testing.T, b *Backend) {
	path := writeFixture(t, "long.pdf", pdftest.Text(5))
	opened := call(t, b, "doc.open", map[string]any{"path": path})
	assert.NotContains(t, opened, "position")
	at := map[string]any{"docId": opened["docId"], "page": pageID(opened, 3), "y": 120.5, "zoom": 1.25}
	require.Equal(t, true, call(t, b, "position.set", at)["ok"])
	nowhere := map[string]any{"docId": opened["docId"], "page": "p0", "y": 1.0, "zoom": 1.0}
	assert.Equal(t, "NOTFOUND", call(t, b, "position.set", nowhere)["code"], "a page the document does not have")
	require.Equal(t, true, call(t, b, "doc.close", map[string]any{"docId": opened["docId"]})["ok"])

	again := call(t, b, "doc.open", map[string]any{"path": path})
	assert.NotEqual(t, opened["docId"], again["docId"])
	assert.Equal(t, map[string]any{"page": pageID(again, 3), "y": 120.5, "zoom": 1.25}, again["position"], "no fit was said")
	fitted := map[string]any{"docId": again["docId"], "page": pageID(again, 3), "y": 120.5, "zoom": 1.25, "fit": "page"}
	require.Equal(t, true, call(t, b, "position.set", fitted)["ok"])
	require.Equal(t, true, call(t, b, "doc.close", map[string]any{"docId": again["docId"]})["ok"])
	third := call(t, b, "doc.open", map[string]any{"path": path})
	assert.Equal(t, map[string]any{"page": pageID(third, 3), "y": 120.5, "zoom": 1.25, "fit": "page"}, third["position"])
	await.Until(t, func() bool {
		for _, item := range call(t, b, "recent.list", nil)["items"].([]any) {
			if item.(map[string]any)["path"] == path {
				return true
			}
		}
		return false
	}, "the file in the recent list")
}

func aNewDocumentIsEmptyAndCanBeClosedAtOnce(t *testing.T, b *Backend) {
	require.Equal(t, true, call(t, b, "settings.set", map[string]any{"author": "Ada\nLovelace"})["ok"])
	created := call(t, b, "doc.new", nil)
	assert.Equal(t, "edit", created["mode"])
	assert.Equal(t, "", created["path"])
	require.Len(t, created["pages"], 1)
	assert.InDelta(t, 595.28, created["pages"].([]any)[0].([]any)[1], 0.01)
	id := map[string]any{"docId": created["docId"]}
	assert.Equal(t, "AdaLovelace", call(t, b, "doc.properties", id)["meta"].(map[string]any)["author"])
	assert.Equal(t, true, call(t, b, "doc.close", id)["ok"])
}

func closingEndsScanAndDrawing(t *testing.T, b *Backend) {
	found, heard := listen(t, b, "annots")
	drawn := events(t, b, "tiles")
	path := writeFixture(t, "long.pdf", pdftest.Text(500))
	after := openFixture(t, b, pdftest.Text(1))
	release := holdScans(t, b)
	opened := call(t, b, "doc.open", map[string]any{"path": path})
	call(t, b, "annots.scan", map[string]any{"docId": opened["docId"], "scanId": "closed"})
	pages := make([]any, 40)
	for i := range pages {
		pages[i] = map[string]any{"page": pageID(opened, i), "rev": 1, "fit": 320, "tiles": [][]int{{0, 0}}}
	}
	call(t, b, "view.set", map[string]any{"docId": opened["docId"], "channel": "pages", "seq": 1, "scale": 2.0, "pages": pages})
	next(t, drawn)
	require.Equal(t, true, call(t, b, "doc.close", map[string]any{"docId": opened["docId"]})["ok"])

	// A scan that goes on now would reach its end and say so.
	release()
	pictures := filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "dpdf-tiles-*", "*")
	await.Until(t, func() bool {
		left, err := filepath.Glob(pictures)
		require.NoError(t, err)
		// The tiles store has its runners for good, so only their calls into the engine count.
		return len(left) == 0 && !scanning() && !running("engine.(*pool).run")
	}, "scan and drawing to end and their pictures to go")
	call(t, b, "annots.scan", map[string]any{"docId": after["docId"], "scanId": "after"})
	for event := next(t, found); ; event = next(t, found) {
		assert.Equal(t, "after", event["scanId"], "an event after the close")
		if event["done"] == true {
			break
		}
	}
	assert.Empty(t, heard())
}

// boxes counts the pages that are read for their size.
type boxes struct {
	engine.Engine
	read *atomic.Int64
}

type boxesDoc struct {
	engine.Doc
	read *atomic.Int64
}

func (d boxesDoc) Box(page int) (engine.PageBox, error) {
	d.read.Add(1)
	return d.Doc.Box(page)
}

func (e boxes) With(ctx context.Context, src *engine.Source, prio engine.Priority, fn func(engine.Doc) error) error {
	return e.Engine.With(ctx, src, prio, func(d engine.Doc) error { return fn(boxesDoc{d, e.read}) })
}

// Reading each page for its box and rotation takes seconds for a long document, so opening reads none.
func aLongDocumentOpensAtOnce(t *testing.T, b *Backend) {
	path := writeFixture(t, "long.pdf", pdftest.Text(500))
	store := storeOf(t, b)
	real, read := store.Engine, &atomic.Int64{}
	store.Engine = boxes{real, read}
	t.Cleanup(func() { store.Engine = real })
	opened := call(t, b, "doc.open", map[string]any{"path": path})
	require.Len(t, opened["pages"], 500)
	assert.Less(t, read.Load(), int64(5), "pages read while opening")
}

func selectingCopyingAndSearching(t *testing.T, b *Backend) {
	opened := openFixture(t, b, pdftest.Text(1))
	id, page := opened["docId"], pageID(opened, 0)
	// "Chapter 1" begins at x 56 on the baseline y 770 of an A4 page.
	heading := func(x float64) map[string]any { return map[string]any{"page": page, "x": x, "y": 65} }
	selection := map[string]any{"docId": id, "from": heading(56), "to": heading(60), "unit": "word", "seq": 7}

	selected := call(t, b, "text.select", selection)
	assert.Equal(t, true, selected["ok"])
	assert.EqualValues(t, 7, selected["seq"])
	assert.Equal(t, false, selected["empty"])
	pages := selected["pages"].([]any)
	require.Len(t, pages, 1)
	assert.Equal(t, page, pages[0].(map[string]any)["page"])
	assert.Len(t, pages[0].(map[string]any)["quads"].([]any)[0], 8)

	// page.info has the box of each line, the heading's among them.
	var atHeading [][]any
	for _, line := range call(t, b, "page.info", map[string]any{"docId": id, "page": page})["lines"].([]any) {
		box := line.([]any)
		if y := box[1].(float64); y <= 65 && 65 <= y+box[3].(float64) {
			atHeading = append(atHeading, box)
		}
	}
	require.Len(t, atHeading, 1)
	assert.InDelta(t, 56, atHeading[0][0], 0.5, "x")
	assert.InDelta(t, 83.1, atHeading[0][2], 25, "width")
	assert.InDelta(t, 22, atHeading[0][3], 8, "height")

	assert.Equal(t, "Chapter", call(t, b, "text.copy", selection)["text"])
	assert.Contains(t, call(t, b, "text.copy", map[string]any{"docId": id, "all": true})["text"], "Page 1 of 1")

	nothing := call(t, b, "text.select", map[string]any{"docId": id, "from": heading(56), "to": heading(56), "unit": "char", "seq": 8})
	assert.Equal(t, true, nothing["empty"])
	assert.Equal(t, []any{}, nothing["pages"])

	assert.Equal(t, "NODOC", call(t, b, "text.copy", map[string]any{"docId": "d999", "all": true})["code"])
	assert.Equal(t, "INVALID", call(t, b, "text.select", map[string]any{"docId": id, "from": 1})["code"])
	assert.Equal(t, "NODOC", call(t, b, "search.start", map[string]any{"docId": "d999", "query": "a", "searchId": 1})["code"])

	found := events(t, b, "search")
	started := call(t, b, "search.start", map[string]any{"docId": id, "query": "chapter", "searchId": 3, "fromPage": page})
	assert.Equal(t, true, started["ok"])
	var items []any
	for done := false; !done; {
		event := await.Next(t, found, "the search to finish")
		assert.Equal(t, id, event["docId"])
		assert.EqualValues(t, 3, event["searchId"])
		items = append(items, event["items"].([]any)...)
		done = event["done"].(bool)
	}
	assert.Len(t, items, 1)
	assert.Equal(t, true, call(t, b, "search.stop", map[string]any{"docId": id})["ok"])
}

func settingsAreReadAndChanged(t *testing.T, b *Backend) {
	assert.Equal(t, "tab", call(t, b, "settings.get", nil)["openIn"])
	require.Equal(t, true, call(t, b, "settings.set", map[string]any{"openIn": "window"})["ok"])
	answer := call(t, b, "settings.set", map[string]any{"author": "Ada"})
	assert.Equal(t, []any{"Ada", "window"}, []any{answer["author"], answer["openIn"]})
	assert.Contains(t, answer, "authorDefault")
	assert.Equal(t, "window", call(t, b, "settings.get", nil)["openIn"])
}

func everySettingIsCheckedAndStored(t *testing.T, b *Backend) {
	defaults := map[string]any{
		"openIn": "tab", "fit": "page", "theme": "auto", "colorSource": "auto", "preset": "purple", "font": "auto", "fontWeight": 400.0, "fontScale": 1.0,
		"corners": "auto", "radius": 50.0, "motion": "auto", "reduceMotion": false, "duration": 2.0, "spring": 1.0, "ripple": true,
	}
	file := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "dpdf", "config.json")
	stored := func() string {
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		return string(data)
	}
	shown := func() map[string]any {
		answer := call(t, b, "settings.get", nil)
		for _, other := range []string{"ok", "author", "authorDefault"} {
			require.Contains(t, answer, other)
			delete(answer, other)
		}
		return answer
	}
	author := call(t, b, "settings.get", nil)["authorDefault"]
	reset := maps.Clone(defaults)
	reset["author"] = author
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.WriteFile(file, []byte(`{"future":[1],"theme":7,"radius":"9","fontWeight":450.5,"ripple":null,"preset":"mauve"}`), 0o600))
	assert.Equal(t, defaults, shown(), "what can't be used counts as not set")
	require.Equal(t, true, call(t, b, "settings.set", reset)["ok"])
	assert.JSONEq(t, `{"future":[1]}`, stored(), "a default isn't stored")

	chosen := map[string]any{
		"openIn": "window", "fit": "width", "theme": "dark", "colorSource": "preset", "preset": "monochrome", "font": "builtin", "fontWeight": 900.0, "fontScale": 0.75,
		"corners": "custom", "radius": 0.0, "motion": "custom", "reduceMotion": true, "duration": -1.0, "spring": 2.0, "ripple": false,
	}
	require.Equal(t, true, call(t, b, "settings.set", chosen)["ok"])
	assert.Equal(t, chosen, shown())
	before := stored()

	for name, wrong := range map[string][]any{
		"author": {3, nil, []any{"Ada"}}, "openIn": {3, "elsewhere"}, "fit": {"none", 1}, "theme": {"", "Dark", true}, "colorSource": {"shell"}, "preset": {"mauve", nil},
		"font": {"custom"}, "fontWeight": {99, 901, 450.5, "400"}, "fontScale": {0.74, 1.51, "1"}, "corners": {true}, "radius": {-1, 101, 0.5, "50"},
		"motion": {"off"}, "reduceMotion": {0, "true", nil}, "duration": {-2, 5, 1.5}, "spring": {-1, 3}, "ripple": {1}, "opacity": {1},
	} {
		for _, value := range wrong {
			answer := call(t, b, "settings.set", map[string]any{"theme": "light", "radius": 20, name: value})
			assert.Equal(t, []any{"INVALID", name}, []any{answer["code"], answer["setting"]}, "%s: %v", name, value)
		}
	}
	assert.Equal(t, before, stored(), "a change with one wrong value stores nothing")
	require.Equal(t, true, call(t, b, "settings.set", reset)["ok"])
}
