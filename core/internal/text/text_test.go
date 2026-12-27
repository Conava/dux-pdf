package text

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
	"github.com/Conava/dux-pdf/core/internal/pdftest/enginetest"
	"github.com/Conava/dux-pdf/core/internal/session"
)

// Compiling PDFium takes 2 s, so the tests share the result.
var compiled string

func TestMain(m *testing.M) {
	own, _ := os.MkdirTemp("", "dpdf-text")
	compiled = pdftest.CompileCache(own)
	code := m.Run()
	os.RemoveAll(own)
	os.Exit(code)
}

type noDoc struct{}

func (noDoc) Error() string { return "no such document" }
func (noDoc) Code() string  { return "NODOC" }

type fakeDocs struct {
	src      *engine.Source
	pages    []string
	rotation int
	samePage bool // every id is the first page of the source
}

func (f *fakeDocs) Pages(docID string) ([]string, error) {
	if docID != "d1" {
		return nil, noDoc{}
	}
	return f.pages, nil
}

func (f *fakeDocs) Resolve(docID, pageID string) (*engine.Source, doc.Page, error) {
	for i, id := range f.pages {
		if id == pageID && docID == "d1" {
			if f.samePage {
				i = 0
			}
			return f.src, doc.Page{ID: id, Index: i, Rotation: f.rotation}, nil
		}
	}
	return nil, doc.Page{}, noDoc{}
}

func open(t *testing.T, data []byte, pages int) (*Service, *fakeDocs) {
	t.Helper()
	return openThrough(t, data, pages, func(e engine.Engine) engine.Engine { return e })
}

// through sees every use of the engine.
func openThrough(t *testing.T, data []byte, pages int, through func(engine.Engine) engine.Engine) (*Service, *fakeDocs) {
	t.Helper()
	e := enginetest.Start(t, compiled)
	src, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), "")
	require.NoError(t, err)
	docs := &fakeDocs{src: src}
	for i := range pages {
		docs.pages = append(docs.pages, fmt.Sprintf("p%d", i+1))
	}
	s := New(through(e), docs)
	t.Cleanup(s.Close)
	return s, docs
}

// The first object is the catalog.
func buildPDF(objects ...string) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	var offsets []int
	for i, object := range objects {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return out.Bytes()
}

func stream(content string) string {
	return fmt.Sprintf("<</Length %d>>stream\n%s\nendstream", len(content), content)
}

// onePage has Helvetica as F1. mapped gives the characters some of its codes stand for, as
// "<41> <05D0>" pairs.
func onePage(boxes, content string, mapped ...string) []byte {
	cmap := fmt.Sprintf("begincmap\n1 begincodespacerange <00> <FF> endcodespacerange\n%d beginbfchar %s endbfchar\nendcmap",
		len(mapped), strings.Join(mapped, " "))
	toUnicode := ""
	if len(mapped) > 0 {
		toUnicode = "/ToUnicode 6 0 R"
	}
	return buildPDF("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R"+boxes+"/Resources<</Font<</F1 4 0 R>>>>/Contents 5 0 R>>",
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding"+toUnicode+">>",
		stream(content), stream(cmap))
}

func singlePage(content string) []byte { return onePage("/MediaBox[0 0 300 400]", content) }

func twoLines(first, second string) []byte {
	return singlePage(fmt.Sprintf("BT /F1 12 Tf 20 350 Td (%s) Tj 0 -14 Td (%s) Tj ET", first, second))
}

const (
	a4Height = 841.89
	// The footer of pdftest.Text starts at x 280 on the baseline y 30, its heading at x 56 on y 770. "Chapter"
	// in 22 pt Helvetica-Bold is 83.1 points wide.
	footerY    = a4Height - 33
	headingY   = a4Height - 777
	chapterEnd = 56 + 83.1
)

func TestSelectingAcrossTwoPagesGivesTheTextAndQuadsInBothDirections(t *testing.T) {
	s, _ := open(t, pdftest.Text(3), 3)
	ctx := context.Background()
	footer, heading := Point{"p1", 280.5, footerY}, Point{"p2", chapterEnd, headingY}

	for _, ends := range [][2]Point{{footer, heading}, {heading, footer}} {
		copied, err := s.Copy(ctx, "d1", ends[0], ends[1], Char)
		require.NoError(t, err)
		assert.Equal(t, "Page 1 of 3\nChapter", copied)

		pages, err := s.Select(ctx, "d1", ends[0], ends[1], Char)
		require.NoError(t, err)
		require.Len(t, pages, 2)
		assert.Equal(t, "p1", pages[0].Page)
		assert.Equal(t, "p2", pages[1].Page)
		require.Len(t, pages[0].Quads, 1)
		require.Len(t, pages[1].Quads, 1)
		q := pages[1].Quads[0]
		assert.InDelta(t, 56, q[0], 0.5, "left")
		assert.InDelta(t, chapterEnd, q[2], 0.5, "right")
		assert.InDelta(t, 56, q[4], 0.5, "bottom left x")
		assert.InDelta(t, headingY, (q[1]+q[5])/2, 4, "the quad lies on the heading")
		assert.Less(t, q[1], q[5], "top above bottom")
	}

	all, err := s.CopyAll(ctx, "d1")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(all, "Chapter 1\n"), all[:40])
	assert.Contains(t, all, "Page 1 of 3\nChapter 2\n")
	assert.True(t, strings.HasSuffix(all, "Page 3 of 3"), "every page")
}

func TestSelectingFollowsTheTextOnTurnedAndCroppedPages(t *testing.T) {
	t.Run("turned in the document", turnedInTheDocument)
	t.Run("cropped and turned in the file", croppedAndTurnedInTheFile)
}

func turnedInTheDocument(t *testing.T) {
	s, docs := open(t, pdftest.Text(2), 2)
	docs.rotation = 1
	// Turned a quarter clockwise, the point (x, y) of the upright page shows at (height-y, x).
	turned := func(page string, x, y float64) Point { return Point{page, a4Height - y, x} }
	ctx := context.Background()
	from, to := turned("p1", 280.5, footerY), turned("p2", chapterEnd, headingY)

	copied, err := s.Copy(ctx, "d1", from, to, Char)
	require.NoError(t, err)
	assert.Equal(t, "Page 1 of 2\nChapter", copied)

	pages, err := s.Select(ctx, "d1", from, to, Char)
	require.NoError(t, err)
	require.Len(t, pages, 2)
	q := pages[1].Quads[0]
	// The top of the text now points right, and it reads downward.
	assert.InDelta(t, 56, q[1], 0.5, "top left y")
	assert.InDelta(t, chapterEnd, q[3], 0.5, "top right y")
	assert.Greater(t, q[0], q[4], "the top of the text is right of its bottom")
}

func croppedAndTurnedInTheFile(t *testing.T) {
	s, docs := open(t, onePage("/MediaBox[0 0 600 800]/CropBox[100 200 400 600]/Rotate 90",
		"BT /F1 20 Tf 150 500 Td (Hello World) Tj ET"), 1)
	docs.rotation = 1
	// Turned by a half in all: the text starts at (250, 300) and runs to the left, upside down.
	// "Hello World" is 103.34 points wide in 20 pt Helvetica.
	from, to := Point{"p1", 249.5, 306}, Point{"p1", 146.7, 306}

	copied, err := s.Copy(context.Background(), "d1", from, to, Char)
	require.NoError(t, err)
	assert.Equal(t, "Hello World", copied)

	pages, err := s.Select(context.Background(), "d1", from, to, Char)
	require.NoError(t, err)
	require.Len(t, pages, 1)
	q := pages[0].Quads[0]
	assert.InDelta(t, 250, q[0], 0.5, "start")
	assert.InDelta(t, 146.66, q[2], 0.5, "end")
	assert.InDelta(t, 306, (q[1]+q[5])/2, 4)
	assert.Greater(t, q[1], q[5], "the top of the text is below its bottom")
}

const hyphenated = `BT /F1 12 Tf 20 350 Td (A hyphen-) Tj 0 -14 Td (ated word, don't break) Tj 0 -30 Td (Second paragraph) Tj ET`

func TestWordsAndLinesGrowFromThePointer(t *testing.T) {
	s, _ := open(t, singlePage(hyphenated), 1)
	ctx := context.Background()
	first, second := 400-354.0, 400-340.0
	cases := []struct {
		name     string
		from, to Point
		unit     Unit
		want     string
	}{
		{"a word broken over lines is whole", Point{"p1", 40, first}, Point{"p1", 40, first}, Word, "hyphenated"},
		{"an apostrophe stays inside its word", Point{"p1", 100, second}, Point{"p1", 100, second}, Word, "don't"},
		{"a line", Point{"p1", 100, second}, Point{"p1", 100, second}, Line, "ated word, don't break"},
		{"lines in reverse", Point{"p1", 30, 400 - 310.0}, Point{"p1", 30, second}, Line, "ated word, don't break\nSecond paragraph"},
		{"right of the text takes the line at that height", Point{"p1", 20, first}, Point{"p1", 280, first}, Char, "A hyphen"},
		{"a click selects nothing", Point{"p1", 40, first}, Point{"p1", 40, first}, Char, ""},
		{"all of it joins the broken word", Point{"p1", 0, 0}, Point{"p1", 299, 399}, Char, "A hyphenated word, don't break\nSecond paragraph"},
	}
	for _, c := range cases {
		copied, err := s.Copy(ctx, "d1", c.from, c.to, c.unit)
		require.NoError(t, err, c.name)
		assert.Equal(t, c.want, copied, c.name)
	}

	pages, err := s.Select(ctx, "d1", Point{"p1", 40, first}, Point{"p1", 40, first}, Word)
	require.NoError(t, err)
	assert.Len(t, pages[0].Quads, 2, "one quad for each line piece")
	empty, err := s.Select(ctx, "d1", Point{"p1", 40, first}, Point{"p1", 40, first}, Char)
	require.NoError(t, err)
	assert.Empty(t, empty)
}

func TestSelectionErrorsCarryTheirCode(t *testing.T) {
	s, _ := open(t, pdftest.Text(1), 1)
	at := Point{"p1", 1, 1}
	cases := map[string]error{}
	_, cases["NODOC"] = s.Select(context.Background(), "d9", at, at, Char)
	_, cases["NOTFOUND"] = s.Select(context.Background(), "d1", at, Point{"p9", 1, 1}, Char)
	_, cases["INVALID"] = s.Select(context.Background(), "d1", at, at, "paragraph")
	for code, err := range cases {
		var coded interface{ Code() string }
		if assert.ErrorAs(t, err, &coded, code) {
			assert.Equal(t, code, coded.Code())
		}
	}
}

type collector struct {
	mu     sync.Mutex
	events []Results
}

func (c *collector) add(r Results) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, r)
}

func (c *collector) all() []Results {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Results(nil), c.events...)
}

func (c *collector) wait(t *testing.T, id any) (matches []Match, last Results) {
	t.Helper()
	await.Until(t, func() bool {
		matches = nil
		for _, e := range c.all() {
			if e.SearchID == id {
				matches = append(matches, e.Items...)
				last = e
			}
		}
		return last.Done
	}, fmt.Sprintf("search %v to end", id))
	return matches, last
}

func pagesOf(matches []Match) []string {
	var pages []string
	for _, m := range matches {
		pages = append(pages, m.Page)
	}
	return pages
}

func TestSearchFindsAPhraseOverALineAndStartsAtTheCurrentPage(t *testing.T) {
	s, _ := open(t, pdftest.Text(3), 3)
	var events collector

	// Twice: the second time comes from what the first one kept.
	for _, id := range []int{1, 2} {
		require.NoError(t, s.Search("d1", "A Phrase  that runs over\nthe end of a LINE", id, "p2", events.add))
		matches, last := events.wait(t, id)

		assert.Equal(t, []string{"p2", "p3", "p1"}, pagesOf(matches))
		assert.Equal(t, 3, last.Total)
		assert.False(t, last.Limited)
		assert.Equal(t, "d1", last.DocID)
		require.NotEmpty(t, matches)
		assert.Len(t, matches[0].Quads, 2, "one quad per line")
		assert.Equal(t, "Here is ", matches[0].Before[len(matches[0].Before)-8:])
		assert.Equal(t, ", and more follows.", matches[0].After[:19])
		assert.Len(t, []rune(matches[0].Before), 40)
		assert.Len(t, []rune(matches[0].After), 40)
	}

	for id, query := range map[int]string{3: "absent", 4: "  \n"} {
		require.NoError(t, s.Search("d1", query, id, "p1", events.add))
		matches, last := events.wait(t, id)
		assert.Empty(t, matches, "%q", query)
		assert.Zero(t, last.Total, "%q", query)
	}
}

func TestSearchStopsAtTheLimit(t *testing.T) {
	s, _ := open(t, pdftest.Text(30), 30)
	var events collector

	require.NoError(t, s.Search("d1", "e", 1, "p1", events.add))
	matches, last := events.wait(t, 1)

	assert.Len(t, matches, maxMatches)
	assert.Equal(t, maxMatches, last.Total)
	assert.True(t, last.Limited)
}

func TestANewSearchStopsThePreviousOne(t *testing.T) {
	counting := &countingEngine{held: make(chan struct{})}
	s, _ := openThrough(t, pdftest.Text(200), 200, func(e engine.Engine) engine.Engine {
		counting.Engine = e
		return counting
	})
	var events collector
	counting.hold.Store(true)
	require.NoError(t, s.Search("d1", "page", "old", "p1", events.add))
	await.Until(t, func() bool { return counting.calls.Load() == 1 }, "the old search to read")

	require.NoError(t, s.Search("d1", "chapter", "new", "p1", events.add))
	_, last := events.wait(t, "new")
	close(counting.held)
	s.searches.Wait()

	assert.Equal(t, 200, last.Total)
	for _, e := range events.all() {
		assert.Equal(t, "new", e.SearchID)
	}
}

func TestStopAndCloseEndASearchAndDropTheText(t *testing.T) {
	s, _ := open(t, pdftest.Text(200), 200)
	var events collector
	require.NoError(t, s.Search("d1", "page", 1, "p1", events.add))
	await.Until(t, func() bool { return len(events.all()) > 0 }, "the first matches")

	s.Stop("d1")
	stopped := len(events.all())
	s.CloseDocument("d1")
	s.Close()

	assert.Len(t, events.all(), stopped)
	assert.Empty(t, s.texts)
	assert.Empty(t, s.recent)
	assert.Empty(t, s.open)
}

func TestNothingIsPublishedForAStoppedSearch(t *testing.T) {
	var events collector
	run := &search{cancel: func() {}, publish: events.add}

	run.stop()
	run.send(Results{Done: true})

	assert.Empty(t, events.all())
}

func TestACharacterOutsideTheBasicPlaneIsCopiedAndFound(t *testing.T) {
	// "A" stands for a character outside the basic plane, written as a surrogate pair.
	s, _ := open(t, onePage("/MediaBox[0 0 300 400]", "BT /F1 12 Tf 20 350 Td (BAB) Tj ET", "<41> <D835DC00>", "<42> <0062>"), 1)

	all, err := s.CopyAll(context.Background(), "d1")
	require.NoError(t, err)
	assert.Equal(t, "b\U0001d400b", all)

	var events collector
	require.NoError(t, s.Search("d1", "\U0001d400b", 1, "p1", events.add))
	matches, _ := events.wait(t, 1)
	assert.Len(t, matches, 1)
}

func TestCopyingStopsAtTheLimit(t *testing.T) {
	// One page of some 4 KB, as often as it takes.
	s, docs := open(t, pdftest.Text(1), maxCopyBytes/3000)
	docs.samePage = true

	_, err := s.CopyAll(context.Background(), "d1")

	var coded interface{ Code() string }
	require.ErrorAs(t, err, &coded)
	assert.Equal(t, "TOOLARGE", coded.Code())
}

func TestLinesAreTheLineBoxesOfAPageAsShown(t *testing.T) {
	s, docs := open(t, singlePage(hyphenated), 1)

	lines, err := s.Lines(context.Background(), "d1", "p1")
	require.NoError(t, err)
	require.Len(t, lines, 3)
	assert.InDelta(t, 20, lines[0][0], 0.5, "x")
	assert.InDelta(t, 400-354, lines[0][1]+lines[0][3]/2, 4, "the first line is at its baseline")
	assert.Greater(t, lines[0][2], 40.0, "width")
	assert.InDelta(t, 14, lines[0][3], 3, "height")

	docs.rotation = 1
	turned, err := s.Lines(context.Background(), "d1", "p1")
	require.NoError(t, err)
	assert.InDelta(t, lines[0][3], turned[0][2], 0.01, "turned, a line is as wide as it was high")
	assert.InDelta(t, lines[0][2], turned[0][3], 0.01)
}

func searchCount(t *testing.T, s *Service, query string) int {
	t.Helper()
	var events collector
	require.NoError(t, s.Search("d1", query, query, "p1", events.add))
	matches, _ := events.wait(t, query)
	return len(matches)
}

func TestHyphensAtALineEnd(t *testing.T) {
	cases := []struct {
		name          string
		first, second string
		copied        string
		found         []string
	}{
		{"before a capital it is a real one", "in Baden-", "Wurttemberg", "in Baden-Wurttemberg", []string{"Baden-Wurttemberg"}},
		{"in a lowercase word it is taken for a soft one", "a well-", "known fact", "a wellknown fact", []string{"wellknown", "well-known", "a well-known fact"}},
		{"a soft one joins the word", `a soft\255`, "ware", "a software", []string{"software"}},
	}
	for _, c := range cases {
		s, _ := open(t, twoLines(c.first, c.second), 1)

		copied, err := s.CopyAll(context.Background(), "d1")
		require.NoError(t, err, c.name)
		assert.Equal(t, c.copied, copied, c.name)
		for _, query := range c.found {
			assert.Equal(t, 1, searchCount(t, s, query), "%s: %q", c.name, query)
		}
	}
}

func TestAPhraseThatWrapsWithoutASpaceIsFoundAndCopiedWhole(t *testing.T) {
	s, _ := open(t, onePage("/MediaBox[0 0 300 400]", "BT /F1 12 Tf 20 350 Td (AB) Tj 0 -14 Td (BC) Tj ET",
		"<41> <4E2D>", "<42> <6587>", "<43> <672C>"), 1)

	copied, err := s.CopyAll(context.Background(), "d1")

	require.NoError(t, err)
	assert.Equal(t, "中文文本", copied)
	assert.Equal(t, 1, searchCount(t, s, "中文文本"))
}

func TestHebrewIsSelectedInReadingOrder(t *testing.T) {
	// Drawn from the left, so the last letter of the text comes first in the file.
	s, _ := open(t, onePage("/MediaBox[0 0 300 400]", "BT /F1 20 Tf 20 350 Td (fed cba) Tj ET",
		"<61> <05D0>", "<62> <05D1>", "<63> <05D2>", "<64> <05D3>", "<65> <05D4>", "<66> <05D5>", "<20> <0020>"), 1)
	at := func(x float64) Point { return Point{"p1", x, 44} }
	copied := func(from, to Point, unit Unit) string {
		text, err := s.Copy(context.Background(), "d1", from, to, unit)
		require.NoError(t, err)
		return text
	}

	assert.Equal(t, "אבג דהו", copied(at(1), at(299), Line))
	assert.Equal(t, "אבג", copied(at(80), at(80), Word), "the first word is on the right")
	assert.Equal(t, "דהו", copied(at(25), at(25), Word))
	assert.Equal(t, "אב", copied(at(85), at(64), Char))
	assert.Equal(t, 1, searchCount(t, s, "אבג"))
}

func (s *Service) waiting(docID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open[docID].next != nil
}

type countingEngine struct {
	engine.Engine
	calls atomic.Int32
	hold  atomic.Bool // the next call waits for held
	held  chan struct{}
}

func (c *countingEngine) With(ctx context.Context, src *engine.Source, prio engine.Priority, fn func(engine.Doc) error) error {
	c.calls.Add(1)
	if c.hold.CompareAndSwap(true, false) {
		<-c.held
	}
	return c.Engine.With(ctx, src, prio, fn)
}

func TestSelectingManyPagesReadsEachOnce(t *testing.T) {
	counting := &countingEngine{}
	s, _ := openThrough(t, pdftest.Text(120), 120, func(e engine.Engine) engine.Engine {
		counting.Engine = e
		return counting
	})
	ctx := context.Background()
	from, to := Point{"p1", 0, 0}, Point{"p120", 500, 800}

	first, err := s.Select(ctx, "d1", from, to, Char)
	require.NoError(t, err)
	require.EqualValues(t, 120, counting.calls.Load())

	again, err := s.Select(ctx, "d1", from, to, Char)
	require.NoError(t, err)
	_, err = s.Copy(ctx, "d1", from, to, Char)
	require.NoError(t, err)

	assert.EqualValues(t, 120, counting.calls.Load())
	assert.Equal(t, first, again)
}

func TestANewerSelectionReplacesTheOneStillWaiting(t *testing.T) {
	counting := &countingEngine{held: make(chan struct{})}
	s, _ := openThrough(t, pdftest.Text(3), 3, func(e engine.Engine) engine.Engine {
		counting.Engine = e
		return counting
	})
	_, err := s.Select(context.Background(), "d1", Point{"p3", 0, 0}, Point{"p3", 500, 800}, Char)
	require.NoError(t, err)
	before := counting.calls.Load()
	counting.hold.Store(true)
	selectTo := func(page string) <-chan error {
		done := make(chan error, 1)
		go func() {
			_, err := s.Select(context.Background(), "d1", Point{"p1", 0, 0}, Point{page, 500, 800}, Char)
			done <- err
		}()
		return done
	}

	running := selectTo("p2")
	await.Until(t, func() bool { return counting.calls.Load() == before+1 }, "the first selection to read")
	waiting := selectTo("p3")
	await.Until(t, func() bool { return s.waiting("d1") }, "the second selection to wait")

	// One page is answered at once, whatever else is going on.
	_, err = s.Select(context.Background(), "d1", Point{"p3", 0, 0}, Point{"p3", 500, 800}, Char)
	require.NoError(t, err)

	newest := selectTo("p3")
	assert.ErrorIs(t, await.Next(t, waiting, "the waiting selection to be replaced"), context.Canceled)
	close(counting.held)
	assert.NoError(t, await.Next(t, running, "the first selection"))
	assert.NoError(t, await.Next(t, newest, "the newest selection"))
}

func TestKeptTextAndBoxesStayWithinTheirLimits(t *testing.T) {
	many, _ := open(t, pdftest.Text(60), 60)
	ctx := context.Background()
	for i := range 60 {
		id := fmt.Sprintf("p%d", i+1)
		_, err := many.Select(ctx, "d1", Point{id, 0, 0}, Point{id, 500, 800}, Char)
		require.NoError(t, err)
	}
	assert.Len(t, many.recent, keptIndexes, "only recent pages keep their boxes")
	assert.Len(t, many.texts, 60)

	s, _ := open(t, pdftest.Text(20), 20)
	s.maxIndexRunes, s.maxTextBytes = 10_000, 30_000

	for i := range 20 {
		id := fmt.Sprintf("p%d", i+1)
		_, err := s.Select(ctx, "d1", Point{id, 0, 0}, Point{id, 500, 800}, Char)
		require.NoError(t, err)
	}
	all, err := s.CopyAll(ctx, "d1")

	require.NoError(t, err)
	assert.Contains(t, all, "Page 20 of 20")
	assert.LessOrEqual(t, s.indexRunes, 10_000)
	assert.LessOrEqual(t, s.textBytes, 30_000)
	assert.NotEmpty(t, s.texts)
	assert.Less(t, len(s.texts), 20)
}

func TestAnOlderSearchThatArrivesLateDoesNotEndTheNewerOne(t *testing.T) {
	s, _ := open(t, pdftest.Text(100), 100)
	var events collector

	late := make(chan struct{})
	require.NoError(t, s.Search("d1", "chapter", 2.0, "p1", func(r Results) {
		<-late // the search is not done before the older one has arrived
		events.add(r)
	}))
	require.NoError(t, s.Search("d1", "chapte", 1.0, "p1", events.add))
	close(late)

	_, last := events.wait(t, 2.0)
	assert.Equal(t, 100, last.Total)
	for _, e := range events.all() {
		assert.Equal(t, 2.0, e.SearchID)
	}

	// With nothing running a lower number is a new search, as from a search bar made anew.
	require.NoError(t, s.Search("d1", "chapter", 1.0, "p1", events.add))
	events.wait(t, 1.0)
}

func TestClosingLeavesNoSearchThatCannotBeStopped(t *testing.T) {
	counting := &countingEngine{held: make(chan struct{})}
	s, _ := openThrough(t, pdftest.Text(200), 200, func(e engine.Engine) engine.Engine {
		counting.Engine = e
		return counting
	})
	blocked, held := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(held) })
	t.Cleanup(release) // a failure must not leave closing to wait for the publish
	var once sync.Once
	require.NoError(t, s.Search("d1", "page", 1.0, "p1", func(Results) {
		once.Do(func() { close(blocked) })
		<-held
	}))
	await.Next(t, blocked, "the first matches")

	// Closing now waits for that publish, and another search comes in between.
	closed := make(chan struct{})
	go func() { s.CloseDocument("d1"); close(closed) }()
	await.Until(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.open["d1"] == nil
	}, "the document to be taken off")
	var events collector
	calls := counting.calls.Load()
	counting.hold.Store(true)
	require.NoError(t, s.Search("d1", "chapter", 2.0, "p1", events.add))
	await.Until(t, func() bool { return counting.calls.Load() > calls }, "the second search to read")
	release()
	await.Next(t, closed, "the document to close")

	s.Stop("d1")
	after := len(events.all())
	close(counting.held)
	s.searches.Wait()
	assert.Len(t, events.all(), after)
}

func TestASourceTheDocumentLetsGoIsForgotten(t *testing.T) {
	e := enginetest.Start(t, compiled)
	var s *Service
	store := session.NewStore(session.Config{
		Engine: e, Publish: func(string, any) {}, Author: func() string { return "" },
		Dropped: func(src *engine.Source) { s.ForgetSource(src) },
	})
	t.Cleanup(store.Shutdown)
	s = New(e, store)
	t.Cleanup(s.Close)
	path := filepath.Join(t.TempDir(), "insert.pdf")
	require.NoError(t, os.WriteFile(path, pdftest.Text(1), 0o600))
	ctx := context.Background()
	document, err := store.New(ctx)
	require.NoError(t, err)
	edit := func(rev int, op string) session.Result {
		result, err := document.Edit(ctx, session.Mutation{BaseRev: rev}, []byte(op))
		require.NoError(t, err)
		return result
	}

	inserted := edit(1, fmt.Sprintf(`{"type":"pages.insert","after":null,"from":{"kind":"file","path":%q}}`, path))
	copied, err := s.CopyAll(ctx, document.ID)
	require.NoError(t, err)
	require.Contains(t, copied, "Chapter 1")
	require.Len(t, s.texts, 2)

	// After the undo only redo holds the insert, and the next change drops that.
	undone, err := document.Undo(inserted.Rev)
	require.NoError(t, err)
	edit(undone.Rev, `{"type":"meta.set","title":"Other"}`)

	assert.Len(t, s.texts, 1, "the blank page's")
	assert.Empty(t, s.recent)
}
