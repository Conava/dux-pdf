package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// The values of Needed that have to be seen, and the boxes that are off.
var (
	neededShown = []string{"text", "dropdown", "list", "open list", "bare", "comb", "lines", "right", "tick", "as off", "radio b", "unsaid"}
	neededEmpty = []string{"as on", "radio a", "no", "zero", "false"}
)

func assertValuesSeen(t *testing.T, page shot, where string) {
	t.Helper()
	places := pdftest.NeededPlaces()
	for _, name := range neededShown {
		red, _, dark := page.colors(places[name])
		assert.Greater(t, dark, 15, "%s: %s", where, name)
		assert.Zero(t, red, "%s: the old look of %s", where, name)
	}
	for _, name := range []string{"stale", "good", "cleared", "label", "embedded"} {
		red, _, _ := page.colors(places[name])
		assert.Greater(t, red, 15, "%s: the look of %s stays", where, name)
	}
	for _, name := range neededEmpty {
		_, _, dark := page.colors(places[name])
		red, _, _ := page.colors(places[name])
		assert.Zero(t, dark+red, "%s: %s", where, name)
	}
}

// filePicture is what PDFium shows of a file that nothing is added to.
func filePicture(t *testing.T, st *Store, data []byte) shot {
	t.Helper()
	return filePictureOf(t, st, data, 0)
}

func filePictureOf(t *testing.T, st *Store, data []byte, page int) shot {
	t.Helper()
	src := openedSource(t, data, "")
	defer st.Engine.Forget(src)
	p := shot{width: 595, height: 842, pixels: make([]byte, 595*842*4)}
	require.NoError(t, st.Engine.With(t.Context(), src, engine.Interactive, func(d engine.Doc) error {
		return d.Render(engine.RenderRequest{Page: page, W: p.width, H: p.height, Width: p.width, Height: p.height}, p.pixels)
	}))
	return p
}

func TestAFormThatAsksTheViewerToDrawItsValues(t *testing.T) {
	st := saveStore(t)
	s := openForm(t, st, pdftest.Needed())

	t.Run("on screen, with nothing to save", func(t *testing.T) {
		assertValuesSeen(t, shownPage(t, st, s, 0), "screen")
		assert.False(t, s.Document()["dirty"].(bool))
		assert.False(t, s.Document()["canUndo"].(bool))
		assert.Equal(t, []string{"on"}, fieldOf(t, s, 0, "tick").Values)
		assert.Equal(t, []string{"Yes"}, fieldOf(t, s, 0, "as off").Values)
		assert.Empty(t, fieldOf(t, s, 0, "as on").Values)
		assert.Equal(t, []string{"b"}, fieldOf(t, s, 0, "radio").Values)
		for _, name := range []string{"no", "zero", "false"} {
			assert.Empty(t, fieldOf(t, s, 0, name).Values, name)
		}
	})

	fillIn(t, s, 0, "text", "Side Street")
	t.Run("on paper", func(t *testing.T) {
		printed, err := s.printed(t.Context(), s.Snapshot().State, engine.Sheet{Pages: []int{0}})
		require.NoError(t, err)
		path := filepath.Join(t.TempDir(), "printed.pdf")
		require.NoError(t, os.WriteFile(path, printed, 0o600))
		for _, name := range neededShown {
			r := pdftest.NeededPlaces()[name]
			assert.Greater(t, inked(t, path, 0, int(r[0]), 842-int(r[3]), int(r[2]-r[0]), int(r[3]-r[1])), 15, name)
		}
	})

	t.Run("in the saved file", func(t *testing.T) {
		saved := saveForm(t, s, "")
		assertValuesSeen(t, filePicture(t, st, contents(t, saved.Snapshot().Path)), "saved file")
		assertValuesSeen(t, shownPage(t, st, saved, 0), "opened again")
		assert.Equal(t, []string{"Side Street"}, fieldOf(t, saved, 0, "text").Values)

		fillIn(t, saved, 0, "tick")
		off := saveForm(t, saved, "")
		assert.Empty(t, fieldOf(t, off, 0, "tick").Values)
		_, _, dark := shownPage(t, st, off, 0).colors(pdftest.NeededPlaces()["tick"])
		assert.Zero(t, dark)
		fillIn(t, off, 0, "tick", "on")
		assert.Equal(t, []string{"on"}, fieldOf(t, saveForm(t, off, ""), 0, "tick").Values)
	})
}

// The file that the page goes into doesn't ask viewers to draw anything.
func TestAnInsertedPageKeepsTheValuesItsViewerHadToDraw(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	edit(t, s, insertion(t, pdftest.Needed(), s.Snapshot().State.Pages[0].ID, "1"))
	awaitForm(t, s, s.Snapshot().State.Pages[1].Source)
	saved := contents(t, save(t, s, SaveOptions{}).Path)

	p := filePictureOf(t, st, saved, 1)
	assertValuesSeen(t, p, "inserted")
}
