package session

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// onPaper prints every page and pictures what the printer is handed, a pixel for each point.
func onPaper(t *testing.T, st *Store, s *Session) (pages []shot) {
	t.Helper()
	state, err := s.printable(t.Context())
	require.NoError(t, err)
	sheet := engine.Sheet{Scale: 1, PerSheet: 1}
	for i := range state.Pages {
		sheet.Pages = append(sheet.Pages, i)
	}
	data, err := s.printed(t.Context(), state, sheet)
	require.NoError(t, err)
	src, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), "")
	require.NoError(t, err)
	defer st.Engine.Forget(src)
	require.NoError(t, st.Engine.With(context.Background(), src, engine.Interactive, func(d engine.Doc) error {
		boxes, err := d.Pages()
		if err != nil {
			return err
		}
		for i, box := range boxes {
			p := shot{width: int(box.Width + 0.5), height: int(box.Height + 0.5)}
			p.pixels = make([]byte, p.width*p.height*4)
			if err := d.Render(engine.RenderRequest{Page: i, W: p.width, H: p.height, Width: p.width, Height: p.height}, p.pixels); err != nil {
				return err
			}
			pages = append(pages, p)
		}
		return nil
	}))
	return pages
}

// differing counts the points that aren't alike, and says where they are: left, top, right, bottom.
func differing(a, b shot) (count int, within [4]int) {
	within = [4]int{a.width, a.height, 0, 0}
	for at := 0; at < len(a.pixels); at += 4 {
		for c := range 3 {
			if d := int(a.pixels[at+c]) - int(b.pixels[at+c]); d > 48 || d < -48 {
				x, y := at/4%a.width, at/4/a.width
				within = [4]int{min(within[0], x), min(within[1], y), max(within[2], x+1), max(within[3], y+1)}
				count++
				break
			}
		}
	}
	return count, within
}

// asOnScreen prints the document and compares every page with its picture in the window. skip are rectangles in user
// space of the first page where the two are meant to differ.
func asOnScreen(t *testing.T, st *Store, s *Session, skip ...[4]float64) {
	t.Helper()
	paper := onPaper(t, st, s)
	require.Len(t, paper, len(s.Snapshot().State.Pages))
	for i, printed := range paper {
		screen := shownPage(t, st, s, i)
		require.Equal(t, [2]int{screen.width, screen.height}, [2]int{printed.width, printed.height}, "page %d", i+1)
		if i == 0 {
			for _, r := range skip {
				for y := printed.height - int(r[3]) - 1; y <= printed.height-int(r[1]); y++ {
					from, to := (y*printed.width+int(r[0])-1)*4, (y*printed.width+int(r[2])+1)*4
					copy(printed.pixels[from:to], screen.pixels[from:to])
				}
			}
		}
		count, within := differing(screen, printed)
		assert.Zero(t, count, "page %d differs within %v", i+1, within)
	}
}

func TestPrintingLeavesOutRepliesAsTheScreenDoes(t *testing.T) {
	for name, ops := range map[string][]string{
		"as opened": nil,
		"with what was added": {
			addHighlight,
			`{"type":"annot.add","annots":[{"page":"P0","kind":"note","color":"#ffd54a","text":"new","rect":[200,500,20,20]}]}`,
		},
		"turned": {rotateFirst},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, pdftest.Review(), "")
			for _, op := range ops {
				edit(t, s, op)
			}
			asOnScreen(t, st, s)
		})
	}
}

// Popups, comment threads, and the annotations of other programs, also on turned and cropped pages.
func TestPrintingOtherFilesLooksAsOnScreen(t *testing.T) {
	for name, data := range map[string][]byte{
		"a thread with a popup": pdftest.Threads(), "a comment in the list itself": pdftest.DirectComment(),
		"annotations": pdftest.Annotations(), "links": pdftest.Links(), "turned and cropped pages": pdftest.Mixed(),
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			asOnScreen(t, st, openEditing(t, st, data, ""))
		})
	}
}

// Like other viewers, only what is marked for printing goes on paper, also if it isn't shown on screen.
func TestPrintingFollowsTheFlagsOfAnnotations(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Flagged(), "")
	screen, paper := shownPage(t, st, s, 0), onPaper(t, st, s)[0]
	for name, want := range map[string]struct{ shown, printed bool }{
		"marked for printing": {true, true},
		"not marked":          {true, false},
		"hidden":              {false, false},
		"for print only":      {false, true},
		"not shown":           {false, false},
	} {
		place := pdftest.FlaggedPlaces()[name]
		red, _, _ := screen.colors(place)
		assert.Equal(t, want.shown, red > 0, "%s on screen", name)
		red, _, _ = paper.colors(place)
		assert.Equal(t, want.printed, red > 0, "%s on paper", name)
	}
}

func TestPrintingAFormShowsItsValues(t *testing.T) {
	printOnly := pdftest.FormUnseen()[1].Rect
	for name, data := range map[string][]byte{"with looks": pdftest.Form(), "without looks": pdftest.BareForm()} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			asOnScreen(t, st, openForm(t, st, data), printOnly)
		})
	}
	t.Run("filled in", func(t *testing.T) {
		st := saveStore(t)
		s := openForm(t, st, pdftest.Questionnaire(0))
		answerAll(t, s)
		asOnScreen(t, st, s)
	})
	t.Run("filled in and copied", func(t *testing.T) {
		st := saveStore(t)
		s := openForm(t, st, pdftest.Questionnaire(0))
		answerAll(t, s)
		page := s.Snapshot().State.Pages[0]
		require.NoError(t, s.SetMode(Edit))
		edit(t, s, copyOp(t, page.ID, page))
		asOnScreen(t, st, s)
	})
}

func TestPrintingASignedForm(t *testing.T) {
	t.Run("filled in", func(t *testing.T) {
		st := saveStore(t)
		s := openForm(t, st, contents(t, "../pdfwrite/testdata/signed-form.pdf"))
		answerAll(t, s)
		asOnScreen(t, st, s)
	})
	// Saving adds no look to a signed file, since the signature may forbid it.
	t.Run("a value the file has no look for", func(t *testing.T) {
		st := saveStore(t)
		data := changedForm(t, pdftest.Questionnaire(1), "/T(fixed)/DA(/F1 12 Tf 0 g)/FT/Tx/Ff 1", "/T(fixed)/FT/Tx/Ff 1/V(value)")
		s := openForm(t, st, data)
		require.Greater(t, shownPage(t, st, s, 0).ink("fixed"), 20)
		assert.Greater(t, onPaper(t, st, s)[0].ink("fixed"), 20)
		asOnScreen(t, st, s)
	})
}
