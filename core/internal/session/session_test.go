package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/filelock"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/enginetest"
	"github.com/Conava/dux-pdf/core/internal/watch"
)

// Compiling PDFium takes 2 s, so the tests share the result.
var compiled string

func TestMain(m *testing.M) {
	Unhurried()
	filelock.Patience = time.Hour
	// A child of a test shares its parent's folder, and may not be able to remove one of its own.
	if compiled = os.Getenv(engineVariable); compiled != "" {
		os.Exit(m.Run())
	}
	own, _ := os.MkdirTemp("", "dpdf-session")
	compiled = pdftest.CompileCache(own)
	os.Setenv("XDG_RUNTIME_DIR", filepath.Join(own, "runtime"))
	// Most tests change files as another program would, and some replace what looks at files.
	addWatch = func(*watch.Watcher, func(), ...string) (func(), error) { return func() {}, nil }
	watch.Quiet = 100 * time.Millisecond
	code := m.Run()
	os.RemoveAll(own)
	os.Exit(code)
}

type events struct {
	mu   sync.Mutex
	list []map[string]any
}

func (e *events) publish(topic string, data any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	event := data.(map[string]any)
	event["topic"] = topic
	e.list = append(e.list, event)
}

func (e *events) all() []map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]map[string]any(nil), e.list...)
}

func testStore(t *testing.T) (*Store, *events) {
	t.Helper()
	sent := &events{}
	e := enginetest.Start(t, compiled)
	st := NewStore(Config{Engine: e, Publish: sent.publish, Author: func() string { return "Ada" }})
	t.Cleanup(func() {
		st.Shutdown()
	})
	return st, sent
}

// goroutine says whether there is one whose stack has all of parts, and that waits for something.
func goroutine(parts ...string) bool {
	stacks := make([]byte, 4<<20)
	for one := range strings.SplitSeq(string(stacks[:runtime.Stack(stacks, true)]), "\n\n") {
		header, _, _ := strings.Cut(one, "\n")
		found := !strings.Contains(header, "[running") && !strings.Contains(header, "[runnable")
		for _, part := range parts {
			found = found && strings.Contains(one, part)
		}
		if found {
			return true
		}
	}
	return false
}

func openData(t *testing.T, st *Store, data []byte) *Session {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.pdf")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	s, _, err := st.Open(t.Context(), path, "")
	require.NoError(t, err)
	return s
}

func code(err error) string {
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return fmt.Sprint(err)
}

type builder func(env doc.Env) (doc.Operation, error)

// In op %[1]s is the first page and %[2]s its first annotation in the file.
func operation(op string) builder {
	return func(env doc.Env) (doc.Operation, error) {
		page := env.State.Pages[0].ID
		return doc.Decode([]byte(strings.NewReplacer("PAGE", page, "ANNOT", page+"a0").Replace(op)), env)
	}
}

func highlight(kind doc.Kind) builder {
	return func(env doc.Env) (doc.Operation, error) {
		return doc.NewAnnotAdd(env, []doc.PageAnnot{{Page: env.State.Pages[0].ID, Annot: doc.Annot{
			Kind: kind, Color: "#ffff00", Quads: [][8]float64{{10, 20, 50, 20, 10, 10, 50, 10}},
		}}})
	}
}

var everyOperation = map[string]string{
	"annot.add":    `{"type":"annot.add","annots":[{"page":"PAGE","kind":"highlight","color":"#ffff00","quads":[[10,10,50,10,10,20,50,20]]}]}`,
	"annot.update": `{"type":"annot.update","id":"ANNOT","text":"new"}`,
	"annot.delete": `{"type":"annot.delete","ids":["ANNOT"]}`,
	"annot.clear":  `{"type":"annot.clear"}`,
	"pages.delete": `{"type":"pages.delete","pages":["PAGE"]}`,
	"pages.move":   `{"type":"pages.move","pages":["PAGE"],"before":null}`,
	"pages.rotate": `{"type":"pages.rotate","pages":["PAGE"],"by":90}`,
	"meta.set":     `{"type":"meta.set","title":"new"}`,
}

func TestBrowseModeRefusesEveryChangeButTheHighlightOfASelection(t *testing.T) {
	st, sent := testStore(t)
	s := openData(t, st, pdftest.Annotations())
	onDisk, err := os.ReadFile(s.Snapshot().Path)
	require.NoError(t, err)
	before := s.Snapshot()

	for name, op := range everyOperation {
		built := false
		_, err := s.Mutate(t.Context(), Mutation{BaseRev: 1}, func(env doc.Env) (doc.Operation, error) {
			built = true
			return operation(op)(env)
		})
		assert.Equal(t, CodeBrowse, code(err), name)
		assert.False(t, built, "%s: refused before anything is read", name)
		if name != "annot.add" {
			_, err = s.Mutate(t.Context(), Mutation{BaseRev: 1, Highlight: true}, operation(op))
			assert.Equal(t, CodeBrowse, code(err), "%s passed off as a highlight", name)
		}
	}
	_, err = s.Mutate(t.Context(), Mutation{BaseRev: 1, Highlight: true}, highlight(doc.Underline))
	assert.Equal(t, CodeBrowse, code(err))
	_, err = s.Undo(1)
	assert.Equal(t, CodeBrowse, code(err))
	_, err = s.Redo(1)
	assert.Equal(t, CodeBrowse, code(err))
	assert.Equal(t, before, s.Snapshot())
	assert.Empty(t, sent.all())

	result, err := s.Mutate(t.Context(), Mutation{BaseRev: 1, Highlight: true}, highlight(doc.Highlight))
	require.NoError(t, err)
	assert.Equal(t, 2, result.Rev)
	assert.Len(t, result.Created, 1)
	now, err := os.ReadFile(s.Snapshot().Path)
	require.NoError(t, err)
	assert.Equal(t, onDisk, now)
}

func TestTheOneAnnotationEditedWhileBrowsing(t *testing.T) {
	st, sent := testStore(t)
	s := openData(t, st, pdftest.Annotations())
	one := s.Snapshot().State.Pages[0].ID + "a0"
	before := s.Snapshot()
	for name, op := range everyOperation {
		only := "ANOTHER"
		if name != "annot.update" && name != "annot.delete" {
			only = one
		}
		_, err := s.Mutate(t.Context(), Mutation{BaseRev: 1, Only: only}, operation(op))
		assert.Equal(t, CodeBrowse, code(err), name)
	}
	for name, op := range map[string]string{
		"two deleted":            `{"type":"annot.delete","ids":["ANNOT","PAGEa1"]}`,
		"another one with it":    `{"type":"annot.delete","ids":["PAGEa1"]}`,
		"a page's all":           `{"type":"annot.clear","page":"PAGE"}`,
		"another one is changed": `{"type":"annot.update","id":"PAGEa1","text":"new"}`,
	} {
		_, err := s.Mutate(t.Context(), Mutation{BaseRev: 1, Only: one}, operation(op))
		assert.Equal(t, CodeBrowse, code(err), name)
	}
	assert.Equal(t, before, s.Snapshot())
	assert.Empty(t, sent.all())

	change := func(op string) {
		t.Helper()
		_, err := s.Mutate(t.Context(), Mutation{BaseRev: s.Snapshot().Rev, Only: one}, operation(op))
		require.NoError(t, err)
	}
	change(everyOperation["annot.update"])
	change(everyOperation["annot.delete"])
	require.Len(t, s.Snapshot().State.Pages[0].Deleted, 2, "with its reply")
	for range 2 {
		_, err := s.Undo(s.Snapshot().Rev)
		require.NoError(t, err)
	}
	assert.Equal(t, before.State, s.Snapshot().State)
	_, err := s.Undo(s.Snapshot().Rev)
	assert.Equal(t, CodeBrowse, code(err))
	_, err = s.Redo(s.Snapshot().Rev)
	assert.NoError(t, err)
}

func TestUndoWhileBrowsingStopsWhereBrowsingBegan(t *testing.T) {
	st, sent := testStore(t)
	s := openData(t, st, pdftest.Text(3))
	require.NoError(t, s.SetMode(Edit))
	for _, title := range []string{"one", "two"} {
		_, err := s.Mutate(t.Context(), Mutation{BaseRev: s.Snapshot().Rev}, operation(`{"type":"meta.set","title":"`+title+`"}`))
		require.NoError(t, err)
	}
	_, err := s.Undo(3)
	require.NoError(t, err)
	require.NoError(t, s.SetMode(Browse))
	last := func() map[string]any { all := sent.all(); return all[len(all)-1] }
	assert.Equal(t, false, last()["canUndo"])
	assert.Equal(t, false, last()["canRedo"], "the undone edit stays undone")
	_, err = s.Redo(4)
	assert.Equal(t, CodeBrowse, code(err))

	_, err = s.Mutate(t.Context(), Mutation{BaseRev: 4, Highlight: true}, highlight(doc.Highlight))
	require.NoError(t, err)
	assert.Equal(t, true, last()["canUndo"])
	require.NoError(t, s.SetMode(Browse), "choosing the same mode again")
	_, err = s.Undo(5)
	require.NoError(t, err)
	assert.Equal(t, true, last()["canRedo"])
	assert.Equal(t, "one", s.Snapshot().State.Meta.Title)
	_, err = s.Undo(6)
	assert.Equal(t, CodeBrowse, code(err))
	_, err = s.Redo(6)
	require.NoError(t, err)

	require.NoError(t, s.SetMode(Edit))
	assert.Equal(t, true, last()["canUndo"])
}

func TestAChangeBasedOnAnOldRevisionIsRefused(t *testing.T) {
	st, _ := testStore(t)
	s := openData(t, st, pdftest.Text(3))
	require.NoError(t, s.SetMode(Edit))
	_, err := s.Mutate(t.Context(), Mutation{BaseRev: 7}, operation(`{"type":"annot.delete","ids":["gone"]}`))
	assert.Equal(t, CodeStale, code(err), "before anything in the operation is looked at")

	// The document changes while the operation is being made.
	_, err = s.Mutate(t.Context(), Mutation{BaseRev: 1}, func(env doc.Env) (doc.Operation, error) {
		_, err := s.Mutate(t.Context(), Mutation{BaseRev: 1}, operation(everyOperation["pages.rotate"]))
		require.NoError(t, err)
		return operation(everyOperation["pages.delete"])(env)
	})
	assert.Equal(t, CodeStale, code(err))
	assert.Len(t, s.Snapshot().State.Pages, 3)
	assert.Equal(t, 2, s.Snapshot().Rev)
	_, err = s.Undo(1)
	assert.Equal(t, CodeStale, code(err))
}

func TestARestrictedDocumentCanNotBeChanged(t *testing.T) {
	st, sent := testStore(t)
	s := openData(t, st, pdftest.Locked())
	assert.Equal(t, CodeNotAllowed, code(s.SetMode(Edit)))
	_, err := s.Mutate(t.Context(), Mutation{BaseRev: 1, Highlight: true}, highlight(doc.Highlight))
	assert.Equal(t, CodeNotAllowed, code(err))
	_, err = s.Mutate(t.Context(), Mutation{BaseRev: 1, Only: "one"}, operation(everyOperation["annot.delete"]))
	assert.Equal(t, CodeNotAllowed, code(err))
	_, err = s.Undo(1)
	assert.Equal(t, CodeNotAllowed, code(err))
	assert.Empty(t, sent.all())
	assert.Equal(t, false, s.Document()["canEdit"])
	assert.Equal(t, "permissions", s.Document()["editBlock"])
}

// level is that of a certification, 0 for a plain signature.
func signed(level int, contents string) []byte { return signedIn("4 0 R", level, contents) }

// The signature field is object 4.
func signedIn(fields string, level int, contents string) []byte {
	reference := ""
	if level > 0 {
		reference = fmt.Sprintf("/Reference[<</Type/SigRef/TransformMethod/DocMDP/TransformParams<</Type/TransformParams/P %d/V/1.2>>>>]", level)
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	var offsets []int
	for i, object := range []string{
		"<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[" + fields + "]/SigFlags 3>>>>",
		"<</Type/Pages/Count 2/Kids[3 0 R 6 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Annots[4 0 R]>>",
		"<</Type/Annot/Subtype/Widget/FT/Sig/T(Sig)/Rect[0 0 0 0]/P 3 0 R/V 5 0 R>>",
		"<</Type/Sig/Filter/Adobe.PPKLite/SubFilter/adbe.pkcs7.detached/ByteRange" + pdftest.Unfitted + "/Contents<" + contents + ">" + reference + ">>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>",
	} {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 7\n0000000000 65535 f \n")
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<</Size 7/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", start)
	return pdftest.Fitted(b.Bytes())
}

func TestWhatBreaksASignatureNeedsAnAnswerOnce(t *testing.T) {
	const annot, meta, pages = "annot.add", "meta.set", "pages.rotate"
	for name, test := range map[string]struct {
		file []byte
		asks map[string]bool
	}{
		"unsigned field":              {signed(0, ""), map[string]bool{annot: false, meta: false, pages: false}},
		"signed":                      {signed(0, "3080"), map[string]bool{annot: false, meta: false, pages: true}},
		"signed below a parent field": {signedIn("<</T(form)/Kids[4 0 R]>>", 0, "3080"), map[string]bool{annot: false, meta: false, pages: true}},
		"unreadable form":             {signedIn("[1 2]", 0, ""), map[string]bool{annot: true, meta: true, pages: true}},
		"certified, no changes":       {signed(1, "3080"), map[string]bool{annot: true, meta: true, pages: true}},
		"certified, forms only":       {signed(2, "3080"), map[string]bool{annot: true, meta: true, pages: true}},
		"certified, with annotations": {signed(3, "3080"), map[string]bool{annot: false, meta: true, pages: true}},
	} {
		t.Run(name, func(t *testing.T) {
			for op, asks := range test.asks {
				st, sent := testStore(t)
				s := openData(t, st, test.file)
				require.NoError(t, s.SetMode(Edit))
				quiet := len(sent.all())
				rev := 1
				_, err := s.Mutate(t.Context(), Mutation{BaseRev: rev}, operation(everyOperation[op]))
				if asks {
					require.Equal(t, CodeSigned, code(err), op)
					var refused *Error
					require.ErrorAs(t, err, &refused)
					assert.Equal(t, EffectFile, refused.Effect)
					assert.Len(t, sent.all(), quiet)
					_, err = s.Mutate(t.Context(), Mutation{BaseRev: rev, ConfirmSigned: true}, operation(everyOperation[op]))
				}
				require.NoError(t, err, op)
				if asks {
					_, err = s.Mutate(t.Context(), Mutation{BaseRev: rev + 1}, operation(everyOperation[pages]))
					require.NoError(t, err, "%s: asked a second time", op)
				}
			}
		})
	}
}

func TestOneFileIsOneDocument(t *testing.T) {
	t.Run("two requests at once", func(t *testing.T) {
		st, _ := testStore(t)
		dir := t.TempDir()
		path, link := filepath.Join(dir, "a.pdf"), filepath.Join(dir, "link.pdf")
		require.NoError(t, os.WriteFile(path, pdftest.Text(3), 0o600))
		require.NoError(t, os.Symlink(path, link))
		ids := make([]string, 6)
		var group sync.WaitGroup
		for i := range ids {
			group.Go(func() {
				s, _, err := st.Open(context.Background(), []string{path, link}[i%2], "")
				if assert.NoError(t, err) {
					ids[i] = s.ID
				}
			})
		}
		group.Wait()
		for _, id := range ids {
			assert.Equal(t, ids[0], id)
		}
	})
	t.Run("a second name, the first one unreachable", func(t *testing.T) {
		st, _ := testStore(t)
		openData(t, st, pdftest.Links())
		s := openData(t, st, pdftest.Text(1))
		first := s.Snapshot().Path
		second, other := filepath.Join(t.TempDir(), "second.pdf"), filepath.Join(t.TempDir(), "other.pdf")
		require.NoError(t, os.Link(first, second))
		// stands in for a drive that is gone: asking for this name can't tell anything
		require.NoError(t, os.Remove(first))

		assert.True(t, s == st.At(second))
		assert.True(t, s == st.At(first))
		require.NoError(t, os.WriteFile(other, pdftest.Text(1), 0o600))
		assert.True(t, st.At(other) == nil)
		opened, existing, err := st.Open(t.Context(), second, "")
		require.NoError(t, err)
		assert.True(t, existing)
		assert.True(t, s == opened)
	})
}

func TestNothingIsSentOrChangedAfterClosing(t *testing.T) {
	st, sent := testStore(t)
	s := openData(t, st, pdftest.Text(500))
	require.NoError(t, s.SetMode(Edit))
	require.NoError(t, s.Scan("old"))
	require.NoError(t, s.Scan("new"))
	_, err := s.Mutate(t.Context(), Mutation{BaseRev: 1}, operation(everyOperation["pages.rotate"]))
	require.NoError(t, err)
	assert.Equal(t, CodeInvalid, code(st.Close(s.ID, false)))
	scanning, stop := context.WithCancel(s.ctx)
	defer stop()
	require.NoError(t, st.Close(s.ID, true))
	count := len(sent.all())
	st.running.Wait()
	s.sendScanned(scanning, "late", nil, new(int))
	assert.Len(t, sent.all(), count)
	for _, event := range sent.all() {
		assert.NotEqual(t, "old", event["scanId"])
	}
	_, err = s.Undo(2)
	assert.Equal(t, CodeNoDocument, code(err))
	assert.Equal(t, CodeNoDocument, code(s.Scan("late")))
	assert.Equal(t, CodeNoDocument, code(st.Close(s.ID, true)))
}

func TestAnOlderScanThatArrivesLateDoesNotEndTheNewerOne(t *testing.T) {
	st, sent := testStore(t)
	s := openData(t, st, pdftest.Text(500))
	finished := func() []any {
		var ids []any
		for _, event := range sent.all() {
			if event["done"] == true {
				ids = append(ids, event["scanId"])
			}
		}
		return ids
	}

	require.NoError(t, s.Scan(2.0))
	require.NoError(t, s.Scan(1.0))
	st.running.Wait()
	assert.Equal(t, []any{2.0}, finished())

	// With nothing running a lower number is a new scan, as from a list made anew.
	require.NoError(t, s.Scan(1.0))
	st.running.Wait()
	assert.Equal(t, []any{2.0, 1.0}, finished())

	require.NoError(t, s.Scan(3.0))
	s.StopScan(3.0)
	require.NoError(t, s.Scan(2.0))
	st.running.Wait()
	assert.Equal(t, []any{2.0, 1.0, 2.0}, finished())
}

func TestAFileOpensAnewWhileItsOldDocumentCloses(t *testing.T) {
	st, _ := testStore(t)
	old := openData(t, st, pdftest.Text(1))
	// This is the moment in Close when the document is given up and still listed.
	old.mu.Lock()
	old.closed = true
	old.mu.Unlock()
	s, existing, err := st.Open(t.Context(), old.Snapshot().Path, "")
	require.NoError(t, err)
	assert.False(t, existing)
	assert.NotEqual(t, old.ID, s.ID)
}

// first is added to the entries of the first page.
func pages(count int, first, all string, more ...string) []byte {
	var b, kids bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	var offsets []int
	add := func(object string) {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offsets), object)
	}
	for i := range count {
		fmt.Fprintf(&kids, "%d 0 R ", 5+i)
	}
	add("<</Type/Catalog/Pages 2 0 R>>")
	add(fmt.Sprintf("<</Type/Pages/Count %d/Kids[%s]>>", count, kids.String()))
	add(more[0])
	add(more[1])
	for i := range count {
		entries := all
		if i == 0 {
			entries += first
		}
		add("<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]" + entries + ">>")
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, start)
	return b.Bytes()
}

func TestPagesReadBeforeAreNotKeptWithoutLimit(t *testing.T) {
	pdftest.TooSlowWithRace(t)
	st, _ := testStore(t)
	s := openData(t, st, pages(6, "", "/Annots["+strings.Repeat("4 0 R ", 25)+"]",
		"("+strings.Repeat("A", 1<<20)+")", "<</Subtype/Text/Contents 3 0 R/Rect[0 0 9 9]>>"))
	for _, page := range s.Snapshot().State.Pages {
		info, err := s.PageInfo(t.Context(), page.ID)
		require.NoError(t, err)
		require.Len(t, info.Annots, 25)
	}
	kept := 0
	for _, page := range s.sources[s.base].pages {
		kept += page.size()
	}
	assert.LessOrEqual(t, kept, maxKept)
	assert.NotZero(t, kept)
}

func TestLinksToOtherPagesReadOnlyTheirBoxes(t *testing.T) {
	st, _ := testStore(t)
	var links strings.Builder
	for i := range 50 {
		fmt.Fprintf(&links, "<</Subtype/Link/Rect[0 0 9 9]/Dest[%d 0 R/XYZ 0 150 0]>>", 6+i)
	}
	s := openData(t, st, pages(60, "/Annots["+links.String()+"]", "/CropBox[0 0 200 180]", "null", "null"))
	info, err := s.PageInfo(t.Context(), s.Snapshot().State.Pages[0].ID)
	require.NoError(t, err)
	require.Len(t, info.Links, 50)
	for _, link := range info.Links {
		assert.InDelta(t, 30, link.Y, 0.01)
	}
	assert.Len(t, s.sources[s.base].pages, 1)
}

func TestThePageListTellsHowAPageIsTurned(t *testing.T) {
	st, sent := testStore(t)
	s := openData(t, st, pdftest.Text(1))
	require.NoError(t, s.SetMode(Edit))
	page := s.Snapshot().State.Pages[0]
	turn := `{"type":"pages.rotate","pages":["PAGE"],"by":180}`
	_, err := s.Mutate(t.Context(), Mutation{BaseRev: 1}, operation(turn))
	require.NoError(t, err)
	turned := [][5]any{{page.ID, page.Box.Width, page.Box.Height, 2, 2}}
	assert.Equal(t, turned, s.Document()["pages"])
	assert.Equal(t, turned, sent.all()[1]["pages"])
	_, err = s.Undo(2)
	require.NoError(t, err)
	assert.Equal(t, [][5]any{{page.ID, page.Box.Width, page.Box.Height, 1, 0}}, s.Document()["pages"])
}
