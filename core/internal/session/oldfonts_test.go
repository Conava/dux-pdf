package session

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// shownBy is all that a page leads to, without the numbers of the objects.
func shownBy(t *testing.T, data []byte, page int) string {
	t.Helper()
	file, err := api.ReadContext(t.Context(), bytes.NewReader(data), model.NewStatelessConfiguration())
	require.NoError(t, err)
	require.NoError(t, file.EnsurePageCount())
	d, _, _, err := file.PageDict(t.Context(), page+1, false)
	require.NoError(t, err)
	var out strings.Builder
	var walk func(o types.Object)
	walk = func(o types.Object) {
		o, err := file.Dereference(o)
		require.NoError(t, err)
		switch o := o.(type) {
		case types.StreamDict:
			require.NoError(t, o.DecodeWithLimit(64<<20))
			delete(o.Dict, "Length")
			walk(o.Dict)
			fmt.Fprintf(&out, "stream %q\n", o.Content)
		case types.Dict:
			for _, key := range slices.Sorted(maps.Keys(o)) {
				if key != "Parent" {
					fmt.Fprintf(&out, "/%s ", key)
					walk(o[key])
				}
			}
		case types.Array:
			for _, entry := range o {
				walk(entry)
			}
		default:
			fmt.Fprintf(&out, "%v\n", o)
		}
	}
	walk(d)
	return out.String()
}

func TestTextStaysReadableWithTheFontsOfOldPrograms(t *testing.T) {
	for _, kind := range []pdftest.OldFont{
		pdftest.TeXBitmaps, pdftest.CountedBitmaps, pdftest.VariantNames, pdftest.DotSections, pdftest.OldMoves, pdftest.DefinedSystem,
		pdftest.OneByteCodes, pdftest.SmoothState, pdftest.BorrowedFont,
	} {
		t.Run(string(kind), func(t *testing.T) {
			var results []string
			for _, secret := range []string{"Quavon", "bcdghj"} {
				st := saveStore(t)
				s := openEditing(t, st, pdftest.OldFonts(kind, secret), "")
				// PDFium keeps what a font borrowed from the first page that it read.
				looks := shownPage(t, st, s, 1)
				before := [][]string{textOf(t, st, s.Source(s.base), 0), textOf(t, st, s.Source(s.base), 1)}
				mark(t, s, 0, pdftest.OldFontsArea)
				found := apply(t, s)
				require.Len(t, found.Pages, 1)
				saved := saveRedacted(t, s)
				source := saved.Source(saved.base)
				assert.Equal(t, looks, shownPage(t, st, saved, 1), "the other page looks different")
				data := contents(t, saved.Snapshot().Path)
				results = append(results, shownBy(t, data, 1))
				if kind == pdftest.CountedBitmaps {
					continue // the numbers would tell which letters are gone
				}
				assert.Equal(t, []string{pdftest.OldFontsSecond}, before[1])
				assert.Equal(t, before[1], textOf(t, st, source, 1))
				if kind == pdftest.BorrowedFont {
					continue // the redacted page is a picture
				}
				assert.False(t, found.Pages[0].Picture)
				assert.Equal(t, strings.Fields(strings.ReplaceAll(before[0][0], secret, "")), strings.Fields(strings.Join(textOf(t, st, source, 0), " ")))
			}
			assert.Equal(t, results[0], results[1], "the font tells about the letters that are gone")
		})
	}
}

// A new font has one list, so one that finds something else on each page has to stay as it is, with all of its letters. The
// other pages could lose what it takes from them.
func TestAFontThatTakesSomethingElseFromEachPageIsRefused(t *testing.T) {
	for kind, data := range map[string][]byte{
		string(pdftest.OtherBorrowed):     pdftest.OldFonts(pdftest.OtherBorrowed, "Quavon"),
		string(pdftest.BorrowedByOthers):  pdftest.OldFonts(pdftest.BorrowedByOthers, "Quavon"),
		string(pdftest.UnreadableDrawing): pdftest.BorrowedLists(pdftest.UnreadableDrawing),
		string(pdftest.OtherColors):       pdftest.BorrowedLists(pdftest.OtherColors),
		string(pdftest.FormWithoutFont):   pdftest.BorrowedLists(pdftest.FormWithoutFont),
		string(pdftest.FontWithoutImage):  pdftest.BorrowedLists(pdftest.FontWithoutImage),
		string(pdftest.FormInLetter):      pdftest.BorrowedLists(pdftest.FormInLetter),
		string(pdftest.FormOnTwoPages):    pdftest.BorrowedLists(pdftest.FormOnTwoPages),
	} {
		t.Run(kind, func(t *testing.T) {
			s := openEditing(t, saveStore(t), data, "")
			mark(t, s, 0, pdftest.BorrowedArea)
			_, err := s.CheckRedaction(t.Context())
			require.Equal(t, CodeRedact, code(err))
		})
	}
}

func TestOtherPagesKeepWhatAFontTakesFromTheirLists(t *testing.T) {
	for _, kind := range []pdftest.Borrowed{pdftest.ListedLate, pdftest.FaxDrawing} {
		t.Run(string(kind), func(t *testing.T) {
			data := pdftest.BorrowedLists(kind)
			s := openEditing(t, saveStore(t), data, "")
			mark(t, s, 0, pdftest.BorrowedArea)
			apply(t, s)
			saved := contents(t, saveRedacted(t, s).Snapshot().Path)
			for page := 1; page < 3; page++ {
				shown := func(data []byte) shot {
					// PDFium keeps what a font borrowed from the first page that it read.
					st := saveStore(t)
					return shownPage(t, st, openEditing(t, st, data, ""), page)
				}
				assert.Equal(t, shown(data), shown(saved), "page %d", page+1)
			}
		})
	}
}

// The meaning of <0020> would go to the <20> that stays.
func TestAFontWithTwoCodesOfTheSameNumberIsRefused(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.TwoLengths("Quavon"), "")
	require.Contains(t, strings.Join(textOf(t, st, s.Source(s.base), 0), " "), "Quavon")
	mark(t, s, 0, pdftest.TwoLengthsArea)
	_, err := s.CheckRedaction(t.Context())
	require.Equal(t, CodeRedact, code(err))
}
