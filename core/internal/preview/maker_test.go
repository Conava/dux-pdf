package preview

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

// fakeEngine draws one white page. draw is asked first, with the number of the call.
type fakeEngine struct {
	engine.Engine
	calls atomic.Int32
	draw  func(call int32) error
}

type onePage struct{ engine.Doc }

func (onePage) Pages() ([]engine.PageBox, error) {
	return []engine.PageBox{{Width: 100, Height: 100}}, nil
}
func (onePage) Render(engine.RenderRequest, []byte) error { return nil }

func (e *fakeEngine) With(_ context.Context, _ *engine.Source, _ engine.Priority, fn func(engine.Doc) error) error {
	call := e.calls.Add(1)
	if e.draw != nil {
		if err := e.draw(call); err != nil {
			return err
		}
	}
	return fn(onePage{})
}

func (e *fakeEngine) Forget(*engine.Source) {}

func maker(t *testing.T, e *fakeEngine) (*Maker, <-chan Result) {
	t.Helper()
	results := make(chan Result, 16)
	m := New(Config{
		Engine:   e,
		Cache:    NewFolderCache(t.TempDir(), 1<<24),
		ReadPage: func(string) int { return 0 },
		Learned:  func(string, os.FileInfo, Facts) {},
		Publish:  func(r Result) { results <- r },
	})
	t.Cleanup(m.Close)
	return m, results
}

func file(t *testing.T, name string, data []byte) Want {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return Want{Path: path}
}

func TestAFileWithTooManyEntriesNeverReachesPDFium(t *testing.T) {
	e := &fakeEngine{}
	m, results := maker(t, e)
	data := pdftest.WideRows(5<<20, 1_200_000, 8)
	want := file(t, "entries.pdf", data)

	m.Set(1, 100, []Want{want})
	assert.Equal(t, "TOOLARGE", await.Next(t, results, "the refusal").Error)

	// The same size and time count as the same file, which isn't counted again.
	info, err := os.Stat(want.Path)
	require.NoError(t, err)
	other := pdftest.Text(1)
	require.NoError(t, os.WriteFile(want.Path, append(other, make([]byte, len(data)-len(other))...), 0o600))
	require.NoError(t, os.Chtimes(want.Path, info.ModTime(), info.ModTime()))
	m.Set(2, 200, []Want{want})

	assert.Equal(t, "TOOLARGE", await.Next(t, results, "the remembered refusal").Error)
	assert.Zero(t, e.calls.Load())
}

func TestAFileThatTookTooMuchMemoryIsNotDrawnAgain(t *testing.T) {
	e := &fakeEngine{draw: func(int32) error { return engine.ErrNoMemory }}
	m, results := maker(t, e)
	want := file(t, "a.pdf", pdftest.Text(1))

	for seq := range 2 {
		m.Set(seq+1, 100, []Want{want})
		assert.Equal(t, "EIO", await.Next(t, results, "the failure").Error)
	}

	assert.EqualValues(t, 1, e.calls.Load())
}

// held makes the first drawing wait until release is closed.
func held() (e *fakeEngine, entered, release chan struct{}) {
	entered, release = make(chan struct{}), make(chan struct{})
	e = &fakeEngine{draw: func(call int32) error {
		if call == 1 {
			close(entered)
			<-release
		}
		return nil
	}}
	return e, entered, release
}

func TestAPreviewWantedAgainWhileItIsStillDrawnIsMade(t *testing.T) {
	e, entered, release := held()
	m, results := maker(t, e)
	want := file(t, "a.pdf", pdftest.Text(1))
	m.Set(1, 100, []Want{want})
	await.Next(t, entered, "the drawing")

	m.Set(2, 100, nil)
	m.Set(3, 100, []Want{want})
	close(release)

	assert.NotEmpty(t, await.Next(t, results, "the preview").File)
}

func TestAPreviewWantedAgainWhenItIsToldIsToldAgain(t *testing.T) {
	m, _ := maker(t, &fakeEngine{})
	want := file(t, "a.pdf", pdftest.Text(1))
	results := make(chan Result, 2)
	m.Publish = func(r Result) {
		m.Set(2, 100, []Want{want})
		results <- r
	}

	m.Set(1, 100, []Want{want})

	for range 2 {
		assert.NotEmpty(t, await.Next(t, results, "the preview").File)
	}
}

func TestAHeightThatChangesWhileDrawingGivesTheNewSize(t *testing.T) {
	e, entered, release := held()
	m, results := maker(t, e)
	want := file(t, "a.pdf", pdftest.Text(1))
	m.Set(1, 100, []Want{want})
	await.Next(t, entered, "the drawing")

	m.Set(2, 200, []Want{want})
	close(release)

	assert.Equal(t, 200, await.Next(t, results, "the preview").H)
}

func TestAnOpeningThatWasCancelledIsWaitedForNotReportedAsDead(t *testing.T) {
	m, results := maker(t, &fakeEngine{})
	want := file(t, "slow.pdf", pdftest.Text(1))
	asked, answer := make(chan struct{}, 8), make(chan struct{})
	waits := make(chan struct{}, 8)
	var opens atomic.Int32
	open := m.Open
	m.Open = func(path string) (*os.File, os.FileInfo, error) {
		if opens.Add(1) == 1 {
			asked <- struct{}{}
			<-answer
		}
		return open(path)
	}
	m.GiveUp = func(string) <-chan time.Time {
		waits <- struct{}{}
		return nil
	}
	m.Set(1, 100, []Want{want})
	await.Next(t, asked, "the opening")
	await.Next(t, waits, "the first wait")

	m.Set(2, 100, nil)
	m.Set(3, 100, []Want{want})
	select {
	case <-waits:
	case r := <-results:
		t.Fatalf("answered %q before the drive did", r.Error)
	}
	close(answer)

	assert.NotEmpty(t, await.Next(t, results, "the preview").File)
}

func TestADriveThatTimedOutIsNotAskedAgain(t *testing.T) {
	m, results := maker(t, &fakeEngine{})
	answer := make(chan struct{})
	t.Cleanup(func() { close(answer) })
	var opens atomic.Int32
	m.Open = func(string) (*os.File, os.FileInfo, error) {
		opens.Add(1)
		<-answer
		return nil, nil, os.ErrNotExist
	}
	late := make(chan time.Time, 1)
	late <- time.Time{}
	m.GiveUp = func(string) <-chan time.Time { return late }

	for seq := range 2 {
		m.Set(seq+1, 100, []Want{{Path: "/dead.pdf"}})
		assert.Equal(t, engine.CodeTimeout, await.Next(t, results, "the dead one").Error)
	}

	// The first opening may not have run yet, but a second one never starts.
	assert.LessOrEqual(t, opens.Load(), int32(1))
}
