package tiles

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
	"github.com/Conava/dux-pdf/core/internal/pdftest/enginetest"
	"github.com/Conava/dux-pdf/core/internal/typeset"
)

const lockHelperEnv = "TILES_TEST_LOCK_HELPER"

var compiled string

func TestMain(m *testing.M) {
	if base := os.Getenv(lockHelperEnv); base != "" {
		dir, err := OpenDir(base)
		if err != nil {
			panic(err)
		}
		os.Stdout.WriteString(dir.Path() + "\n")
		_, _ = io.Copy(io.Discard, os.Stdin) // until it is killed, or the test is gone
		return
	}
	own, _ := os.MkdirTemp("", "dpdf-tiles")
	compiled = pdftest.CompileCache(own)
	// Under the race detector starting takes 20 s, and no test should have to wait for that.
	if err := enginetest.Warm(compiled); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(own)
	os.Exit(code)
}

func TestStartRemovesOnlyTileFoldersWithoutALivingProcess(t *testing.T) {
	base := t.TempDir()
	other := exec.Command(os.Args[0])
	other.Env = append(os.Environ(), lockHelperEnv+"="+base)
	out, err := other.StdoutPipe()
	require.NoError(t, err)
	_, err = other.StdinPipe()
	require.NoError(t, err)
	require.NoError(t, other.Start())
	stop := sync.OnceFunc(func() { _ = other.Process.Kill(); _ = other.Wait() })
	defer stop()
	line, err := bufio.NewReader(out).ReadString('\n')
	require.NoError(t, err)
	living := line[:len(line)-1]
	require.NoError(t, os.WriteFile(filepath.Join(living, "1.ppm"), []byte("x"), 0o600))

	abandoned := filepath.Join(base, dirPrefix+"999999999")
	require.NoError(t, os.Mkdir(abandoned, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(abandoned, "7.ppm"), []byte("x"), 0o600))
	unrelated := filepath.Join(base, dirPrefix+"notes")
	require.NoError(t, os.Mkdir(unrelated, 0o700))

	// someone else may have guessed the name
	planted := filepath.Join(base, dirPrefix+strconv.Itoa(os.Getpid()))
	require.NoError(t, os.Mkdir(planted, 0o700))
	require.NoError(t, os.Chmod(planted, 0o777))

	mine, err := OpenDir(base)
	require.NoError(t, err)
	assert.NoDirExists(t, abandoned)
	assert.DirExists(t, planted, "nobody's folder but one's own is touched")
	assert.NotEqual(t, planted, mine.Path())
	assert.DirExists(t, unrelated)
	assert.FileExists(t, filepath.Join(living, "1.ppm"))
	info, err := os.Stat(mine.Path())
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	require.NoError(t, mine.Close())
	assert.NoDirExists(t, mine.Path())

	stop()
	mine, err = OpenDir(base)
	require.NoError(t, err)
	defer mine.Close()
	assert.NoDirExists(t, living, "the process that held it was killed")
}

func TestAPictureIsNotWrittenThroughALink(t *testing.T) {
	f := newFixture(t, pdftest.Text(1), false)
	victim := filepath.Join(t.TempDir(), "victim")
	require.NoError(t, os.WriteFile(victim, []byte("mine"), 0o600))
	require.NoError(t, os.Symlink(victim, filepath.Join(f.dir.Path(), "1.ppm"))) // the name of the first picture
	want := []Want{{Page: "0", Rev: 1, Fit: 320}}
	f.store.Want("d1", Pages, 1, 0, want, f.pages)
	assert.Equal(t, "EIO", f.next(t).Error)
	content, err := os.ReadFile(victim)
	require.NoError(t, err)
	assert.Equal(t, "mine", string(content))

	f.store.Want("d1", Pages, 2, 1, nil, f.pages)
	f.store.Want("d1", Pages, 3, 2, want, f.pages)
	assert.FileExists(t, f.next(t).Path, "a picture that could not be written is tried again")
}

type countingEngine struct {
	engine.Engine
	mu    sync.Mutex
	pages []int
	gate  chan struct{}
}

type countingDoc struct {
	engine.Doc
	e *countingEngine
}

func (e *countingEngine) With(ctx context.Context, src *engine.Source, prio engine.Priority, fn func(engine.Doc) error) error {
	return e.Engine.With(ctx, src, prio, func(d engine.Doc) error { return fn(countingDoc{d, e}) })
}

func (d countingDoc) Render(r engine.RenderRequest, dst []byte) error {
	d.e.mu.Lock()
	d.e.pages = append(d.e.pages, r.Page)
	d.e.mu.Unlock()
	if d.e.gate != nil {
		<-d.e.gate
	}
	return d.Doc.Render(r, dst)
}

func (e *countingEngine) rendered() []int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]int(nil), e.pages...)
}

type fixture struct {
	store    *Store
	engine   *countingEngine
	dir      *Dir
	pictures chan Picture
	pages    func(id string) (Page, bool)
}

func newFixture(t *testing.T, data []byte, gated bool) *fixture {
	t.Helper()
	src, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), "")
	require.NoError(t, err)
	f := newFixtureOn(t, enginetest.Start(t, compiled), gated)
	f.pages = func(id string) (Page, bool) {
		index, err := strconv.Atoi(id)
		return Page{Rev: 1, Source: src, Index: index, Width: 595.276, Height: 841.89}, err == nil
	}
	return f
}

// newStubFixture draws nothing, so that a test can run in synctest, which PDFium can't.
func newStubFixture(t *testing.T, gated bool) *fixture {
	t.Helper()
	f := newFixtureOn(t, &stubEngine{trim: func(bool) {}}, gated)
	f.pages = anyPage
	return f
}

func newFixtureOn(t *testing.T, drawing engine.Engine, gated bool) *fixture {
	t.Helper()
	dir, err := OpenDir(t.TempDir())
	require.NoError(t, err)
	f := &fixture{engine: &countingEngine{Engine: drawing}, dir: dir, pictures: make(chan Picture, 1000)}
	if gated {
		f.engine.gate = make(chan struct{})
	}
	f.store = NewStore(dir, f.engine, func(_ string, pictures []Picture) {
		for _, p := range pictures {
			f.pictures <- p
		}
	})
	t.Cleanup(func() { assert.NoError(t, f.store.Close()) })
	return f
}

func (f *fixture) next(t *testing.T) Picture {
	t.Helper()
	return await.Next(t, f.pictures, "a picture")
}

func TestPagesThatLeftTheViewAreNotDrawn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newStubFixture(t, true)
		var many []Want
		for page := range 200 {
			many = append(many, Want{Page: strconv.Itoa(page), Rev: 1, Fit: 320})
		}
		f.store.Want("d1", Pages, 1, 0, many, f.pages)
		synctest.Wait()
		require.NotEmpty(t, f.engine.rendered(), "drawings are under way")
		f.store.Want("d1", Pages, 2, 1, []Want{{Page: "400", Rev: 1, Fit: 320}}, f.pages)
		f.store.Want("d1", Pages, 1, 0, many, f.pages) // arrives late and is older
		close(f.engine.gate)

		picture := f.next(t)
		assert.Equal(t, "400", picture.Page)
		assert.Equal(t, 320, picture.W)
		assert.FileExists(t, picture.Path)
		await.Pass(time.Second)
		rendered := f.engine.rendered()
		assert.Contains(t, rendered, 400)
		assert.LessOrEqual(t, len(rendered)-1, 4, "pages drawn for nothing: %v", rendered)
		assert.Empty(t, f.pictures, "a page nobody wants any more is not announced")
	})
}

func TestAPictureIsDrawnOnceAndAnnouncedWhenTheWindowMayNotHaveIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newStubFixture(t, true)
		want := []Want{{Page: "1", Rev: 1, Fit: 320}}
		f.store.Want("d1", Pages, 1, 0, want, f.pages)
		f.store.Want("d1", Sidebar, 1, 0, want, f.pages)
		close(f.engine.gate)
		first := f.next(t)

		f.store.Want("d1", Pages, 2, 1, want, f.pages)
		f.store.Want("d1", Pages, 3, 2, nil, f.pages)
		f.store.Want("d1", Pages, 4, 3, want, f.pages)
		assert.Equal(t, first, f.next(t), "wanted again after it was not")

		// List 6 overtakes list 5.
		f.store.Want("d1", Pages, 6, 5, want, f.pages)
		f.store.Want("d1", Pages, 5, 4, nil, f.pages)
		assert.Equal(t, first, f.next(t), "the sender dropped the picture with list 5")
		f.store.Want("d1", Pages, 7, 6, want, f.pages)
		await.Pass(time.Second)
		assert.Empty(t, f.pictures)
		assert.Equal(t, []int{1}, f.engine.rendered())
	})
}

func TestTileFilesStayWithinTheLimitAndWantedOnesStay(t *testing.T) {
	f := newFixture(t, pdftest.Text(40), false)
	f.store.limit = 6 << 20
	tile := func(page int) []Want {
		return []Want{{Page: strconv.Itoa(page), Rev: 1, Scale: 2.5}}
	}
	f.store.Want("d1", Sidebar, 1, 0, tile(39), f.pages)
	kept := f.next(t)
	for page := range 6 {
		f.store.Want("d1", Pages, page+1, page, tile(page), f.pages)
		assert.FileExists(t, f.next(t).Path)
	}
	assert.FileExists(t, kept.Path)
	files, err := os.ReadDir(f.dir.Path())
	require.NoError(t, err)
	assert.Len(t, files, 2, "6 MB hold two tiles of 3 MB")

	f.store.CloseDocument("d1")
	files, err = os.ReadDir(f.dir.Path())
	require.NoError(t, err)
	assert.Empty(t, files)
}

func TestAPageThatCannotBeDrawnIsReportedAndNotTriedAgain(t *testing.T) {
	f := newFixture(t, pdftest.Text(2), false)
	want := []Want{{Page: "7", Rev: 1, Fit: 320}, {Page: "7", Rev: 1, Scale: 2}}
	f.store.Want("d1", Pages, 1, 0, want, f.pages)
	for range want {
		assert.Equal(t, engine.CodeDamaged, f.next(t).Error, "one failed drawing answers for every picture of the page")
	}
	drawn := len(f.engine.rendered())
	f.store.Want("d1", Pages, 2, 1, nil, f.pages)
	f.store.Want("d1", Pages, 3, 2, want, f.pages)
	assert.Equal(t, engine.CodeDamaged, f.next(t).Error)
	assert.Len(t, f.engine.rendered(), drawn)
}

func TestClosingTheOnlyDocumentLetsTheEngineRest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var trimmed []bool
		s, pictures := newStubStore(t, &stubEngine{trim: func(hidden bool) { trimmed = append(trimmed, hidden) }})
		s.Want("d1", Pages, 1, 0, []Want{{Page: "0", Rev: 1, Fit: 320}}, anyPage)
		<-pictures
		s.CloseDocument("d1")
		s.Want("d2", Pages, 1, 0, nil, anyPage)
		await.Pass(2 * hiddenAfter)
		assert.Equal(t, []bool{true}, trimmed)
	})
}

func TestAHiddenWindowKeepsOnlyWhatItShowedLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newStubFixture(t, false)
		for page := range 3 {
			f.store.Want("d1", Pages, page+1, page, []Want{{Page: strconv.Itoa(page), Rev: 1, Fit: 320}}, f.pages)
			f.next(t)
		}
		f.store.Want("d1", Pages, 4, 3, nil, f.pages)
		await.Pass(2 * hiddenAfter)
		files, err := os.ReadDir(f.dir.Path())
		require.NoError(t, err)
		require.Len(t, files, 1)

		f.store.Want("d1", Pages, 5, 4, []Want{{Page: "2", Rev: 1, Fit: 320}}, f.pages)
		assert.FileExists(t, f.next(t).Path)
		assert.Equal(t, []int{0, 1, 2}, f.engine.rendered(), "the last page is shown again without drawing it")
	})
}

func TestAClosedDocumentDoesNotComeBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newStubFixture(t, false)
		page := func(id string) []Want { return []Want{{Page: id, Rev: 1, Fit: 320}} }
		f.store.Want("d1", Pages, 1, 0, page("0"), f.pages)
		f.next(t)
		// a list that was on its way when the document closed
		f.store.Want("d1", Pages, 2, 1, page("1"), func(id string) (Page, bool) {
			p, ok := f.pages(id)
			f.store.CloseDocument("d1")
			return p, ok
		})
		f.store.Want("d1", Pages, 3, 2, page("0"), f.pages)
		await.Pass(time.Second)
		assert.Equal(t, []int{0}, f.engine.rendered())
		assert.Empty(t, f.pictures)
		files, err := os.ReadDir(f.dir.Path())
		require.NoError(t, err)
		assert.Empty(t, files)
	})
}

// A drawing that hang picks waits for release and then fails with TIMEOUT.
type stubEngine struct {
	engine.Engine
	hang    func(r engine.RenderRequest) bool
	release chan struct{}
	trim    func(hidden bool)
	hanging atomic.Int32
	full    atomic.Int32
}

type stubDoc struct {
	engine.Doc
	e *stubEngine
}

const damagedPage = 90

func (e *stubEngine) With(_ context.Context, _ *engine.Source, _ engine.Priority, fn func(engine.Doc) error) error {
	return fn(stubDoc{e: e})
}

func (e *stubEngine) Trim(hidden bool) { e.trim(hidden) }

func (d stubDoc) Render(r engine.RenderRequest, _ []byte) error {
	switch {
	case d.e.full.Add(-1) >= 0:
		return engine.ErrNoMemory
	case d.e.hang != nil && d.e.hang(r):
		d.e.hanging.Add(1)
		defer d.e.hanging.Add(-1)
		<-d.e.release
		return engine.ErrTimeout
	case r.Page == damagedPage && !standIn(r):
		_, err := engine.NewSource(strings.NewReader("no PDF"), 6, "")
		return err
	}
	return nil
}

func standIn(r engine.RenderRequest) bool { return r.W == 320 }

func newStubStore(t *testing.T, e *stubEngine) (*Store, chan Picture) {
	t.Helper()
	dir, err := OpenDir(t.TempDir())
	require.NoError(t, err)
	pictures := make(chan Picture, 2*maxWants) // so that a list never waits for the test
	s := NewStore(dir, e, func(_ string, done []Picture) {
		for _, p := range done {
			pictures <- p
		}
	})
	t.Cleanup(func() { assert.NoError(t, s.Close()) })
	return s, pictures
}

func anyPage(id string) (Page, bool) {
	index, err := strconv.Atoi(id)
	return Page{Rev: 1, Index: index, Width: 595, Height: 842}, err == nil
}

func picturesOf(pages ...int) (wants []Want) {
	for _, page := range pages {
		id := strconv.Itoa(page)
		wants = append(wants, Want{Page: id, Rev: 1, Fit: 320})
		for row := range 4 {
			wants = append(wants, Want{Page: id, Rev: 1, Scale: 5, Row: row})
		}
	}
	return wants
}

func TestDrawingsThatHangDoNotHoldUpAnotherDocument(t *testing.T) {
	tests := map[string]struct {
		pages []int
		hang  func(r engine.RenderRequest) bool
		most  int
	}{
		"one page":                            {[]int{0}, func(r engine.RenderRequest) bool { return r.Page == 0 }, 1},
		"many pages":                          {[]int{0, 1, 2, 3}, func(r engine.RenderRequest) bool { return r.Page < 4 }, runners},
		"tiles of a page that has a stand-in": {[]int{0}, func(r engine.RenderRequest) bool { return r.Page == 0 && !standIn(r) }, runners},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := &stubEngine{hang: test.hang, release: make(chan struct{}), trim: func(bool) {}}
				s, pictures := newStubStore(t, e)
				shows := func(doc, page string) {
					t.Helper()
					s.Want(doc, Pages, 1, 0, []Want{{Page: page, Rev: 1, Fit: 320}}, anyPage)
					await.Pass(200 * time.Millisecond)
					drawn := false
					for len(pictures) > 0 {
						drawn = (<-pictures).Page == page || drawn
					}
					assert.True(t, drawn, "%s was held up", doc)
				}
				s.Want("hung", Pages, 1, 0, picturesOf(test.pages...), anyPage)
				synctest.Wait()
				assert.EqualValues(t, test.most, e.hanging.Load())
				shows("other", "50")

				// Once they timed out, the document gets one runner in all.
				close(e.release)
				synctest.Wait()
				e.release = make(chan struct{})
				e.hang = func(r engine.RenderRequest) bool { return r.Page >= 10 && r.Page < 20 }
				s.Want("hung", Pages, 2, 1, picturesOf(10, 11, 12), anyPage)
				synctest.Wait()
				assert.EqualValues(t, 1, e.hanging.Load())
				shows("third", "51")
				close(e.release)
			})
		})
	}
}

func TestAnEditedPageMayUseSeveralRunnersAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &stubEngine{release: make(chan struct{}), trim: func(bool) {}}
		s, _ := newStubStore(t, e)
		s.Want("d1", Pages, 1, 0, picturesOf(0), anyPage)
		synctest.Wait()
		e.hang = func(engine.RenderRequest) bool { return true }
		wants := picturesOf(0)
		for i := range wants {
			wants[i].Rev = 2
		}
		s.Want("d1", Pages, 2, 1, wants, func(id string) (Page, bool) {
			p, ok := anyPage(id)
			p.Rev = 2
			return p, ok
		})
		synctest.Wait()
		assert.EqualValues(t, runners, e.hanging.Load())
		close(e.release)
	})
}

func TestAPictureThatIsReadyStaysWhenTheRestOfThePageFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, pictures := newStubStore(t, &stubEngine{trim: func(bool) {}})
		wants := picturesOf(damagedPage)
		s.Want("d1", Pages, 1, 0, wants, anyPage)
		await.Pass(time.Second)
		for len(pictures) > 0 {
			<-pictures
		}
		s.Want("d1", Sidebar, 1, 0, wants, anyPage)
		await.Pass(time.Second)
		for range wants {
			p := <-pictures
			assert.Equal(t, p.Fit > 0, p.Error == "", "%+v", p)
		}
	})
}

// The fonts are freed before the engine returns memory, and the engine hears that the window is back only after that.
func TestWhatTheEngineIsToldWhenTheWindowHidesAndReturns(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	layout := func() *byte {
		r, err := typeset.Layout("Text", 12, 100)
		if !assert.NoError(t, err) { // it also runs where require can't end the test
			return nil
		}
		return &r.Path[0]
	}
	before := layout()
	require.Same(t, before, layout(), "a result is kept")
	freed, finish := make(chan bool, 1), make(chan struct{})
	var mu sync.Mutex
	var hidden []bool
	e := &stubEngine{trim: func(now bool) {
		if now {
			freed <- layout() != before
			<-finish
		}
		mu.Lock()
		defer mu.Unlock()
		hidden = append(hidden, now)
	}}
	s, pictures := newStubStore(t, e)
	k := []Want{{Page: "0", Rev: 1, Fit: 320}}
	s.Want("d1", Pages, 1, 0, k, anyPage)
	<-pictures
	s.Want("d1", Pages, 2, 1, nil, anyPage)
	assert.True(t, <-freed, "fonts not freed first")
	back := make(chan struct{})
	go func() { s.Want("d1", Pages, 3, 2, k, anyPage); close(back) }()
	await.Until(t, func() bool { s.mu.Lock(); defer s.mu.Unlock(); return !s.hidden }, "the window to be back")
	// Nothing shows that the call now waits its turn. A machine too slow for the pause lets a wrong order pass, never
	// a right one fail.
	time.Sleep(20 * time.Millisecond) //nolint:forbidigo // only lets a wrong call overtake
	close(finish)
	await.Next(t, back, "the window to return")
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []bool{true, false}, hidden)
}

func TestWhatIsDrawnForAWant(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, pictures := newStubStore(t, &stubEngine{trim: func(bool) {}})
		sizes := map[string][2]float64{"page": {1000, 1500}, "tall": {100, 1000}, "thin": {500, 1}}
		resolve := func(id string) (Page, bool) {
			size, ok := sizes[id]
			return Page{Rev: 1, Width: size[0], Height: size[1]}, ok
		}
		drawn := map[Want][2]int{
			{Page: "page", Rev: 1, Scale: 2}:                 {1024, 1024},
			{Page: "page", Rev: 1, Scale: 2, Col: 1, Row: 2}: {976, 952},
			{Page: "page", Rev: 1, Fit: 160}:                 {160, 240},
			{Page: "page", Rev: 1, Fit: 1280}:                {1280, 1920},
			{Page: "tall", Rev: 1, Fit: 320}:                 {128, 1280},
			{Page: "thin", Rev: 1, Scale: 0.2}:               {100, 1},
		}
		wants := []Want{
			{Page: "page", Rev: 1, Scale: 2, Col: 2},
			{Page: "page", Rev: 1, Scale: 2, Row: 3},
			{Page: "page", Rev: 1, Scale: 2, Col: -1},
			{Page: "page", Rev: 1, Scale: 2, Row: -1},
			{Page: "page", Rev: 1, Scale: 1.024, Col: 1}, // the page is exactly one tile wide
			{Page: "page", Rev: 1, Scale: 200},
			{Page: "page", Rev: 1, Scale: -1},
			{Page: "page", Rev: 1},
			{Page: "page", Rev: 1, Fit: 100},
			{Page: "page", Rev: 2, Fit: 320}, // the window is ahead
			{Page: "gone", Rev: 1, Fit: 320},
		}
		for want := range drawn {
			wants = append(wants, want)
		}
		s.Want("d1", Pages, 1, 0, wants, resolve)
		await.Pass(time.Second)
		got := map[Want][2]int{}
		for len(pictures) > 0 {
			p := <-pictures
			assert.Empty(t, p.Error, "%+v", p)
			got[p.Want] = [2]int{p.W, p.H}
		}
		assert.Equal(t, drawn, got)

		var many []Want
		for page := range maxWants + 1 {
			many = append(many, Want{Page: strconv.Itoa(page), Rev: 1, Scale: 0.001})
		}
		s.Want("d2", Pages, 1, 0, many, anyPage)
		await.Pass(time.Minute)
		assert.Len(t, pictures, maxWants, "a list is bounded")
	})
}

func TestAPictureThatNeverFindsMemoryIsAskedForLessAndLess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &stubEngine{trim: func(bool) {}}
		e.full.Store(1000)
		s, _ := newStubStore(t, e)
		want := picturesOf(0)[:1]
		const lists = 30
		for seq := range lists {
			s.Want("d1", Pages, seq+1, seq, want, anyPage)
			await.Pass(time.Minute / lists)
		}
		assert.EqualValues(t, 10, 1000-e.full.Load(), "after 0, 1, 3, 7, 15, 23, 31, 39, 47 and 55 seconds")
		s.Want("d1", Pages, lists+1, lists, nil, anyPage)
		await.Pass(time.Minute)
		assert.EqualValues(t, 10, 1000-e.full.Load(), "nobody wants it any more")
	})
}

func TestAPictureThatFoundNoMemoryIsDrawnLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &stubEngine{trim: func(bool) {}}
		e.full.Store(3)
		s, pictures := newStubStore(t, e)
		wants := picturesOf(0)
		s.Want("d1", Pages, 1, 0, wants, anyPage)
		await.Pass(5 * time.Second)
		assert.Len(t, pictures, len(wants))
		for len(pictures) > 0 {
			assert.Empty(t, (<-pictures).Error)
		}
	})
}
