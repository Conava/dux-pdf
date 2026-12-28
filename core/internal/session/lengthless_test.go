package session

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// wordsShown are those that PDFium finds on a page, in any order.
func wordsShown(t *testing.T, st *Store, data []byte, page int) []string {
	t.Helper()
	src := openedSource(t, data, "")
	defer st.Engine.Forget(src)
	return wordsOf(t, st, src, page)
}

func wordsOf(t *testing.T, st *Store, src *engine.Source, page int) []string {
	t.Helper()
	words := strings.Fields(strings.Join(textOf(t, st, src, page), " "))
	slices.Sort(words)
	return words
}

func wordsOfPage(page int) []string {
	var words []string
	for _, content := range pdftest.LengthlessContents()[page] {
		words = append(words, content[strings.Index(content, "(")+1:strings.Index(content, ")")])
	}
	slices.Sort(words)
	return words
}

// decoded are the content streams of a page, of a file that states their lengths.
func decoded(t *testing.T, data []byte, page int) []string {
	t.Helper()
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	require.NoError(t, err)
	conf.Cmd = model.LISTINFO
	ctx, err := api.ReadContext(context.Background(), bytes.NewReader(data), conf)
	require.NoError(t, err)
	require.NoError(t, ctx.EnsurePageCount())
	d, _, _, err := ctx.PageDict(context.Background(), page+1, false)
	require.NoError(t, err)
	list, err := ctx.DereferenceArray(d["Contents"])
	require.NoError(t, err)
	var streams []string
	for _, entry := range list {
		stream, _, err := ctx.DereferenceStreamDict(entry)
		require.NoError(t, err)
		require.NoError(t, stream.DecodeWithLimit(1<<20))
		streams = append(streams, string(stream.Content))
	}
	return streams
}

// assertNoneAdded checks a file written anew, which has an ordinary table. A cross-reference stream in it is one that
// was added for reading the opened file.
func assertNoneAdded(t *testing.T, data []byte) {
	t.Helper()
	assert.NotContains(t, string(data), "/XRef")
}

// assertWhole checks that the page at of a new file has all of the page of LengthlessText.
func assertWhole(t *testing.T, st *Store, data []byte, at, page int) {
	t.Helper()
	assert.Equal(t, wordsOfPage(page), wordsShown(t, st, data, at), "text of page %d", at+1)
	assert.Equal(t, pdftest.LengthlessContents()[page], decoded(t, data, at), "streams of page %d", at+1)
}

// The data of some of its streams ends in a line break, which mustn't be taken for the one behind it.
func TestNothingOfAFileWithoutStreamLengthsIsLost(t *testing.T) {
	for _, bits := range []int{128, 256} {
		for _, xrefStreams := range []bool{false, true} {
			t.Run(fmt.Sprintf("AES-%d, cross-reference streams %v", bits, xrefStreams), func(t *testing.T) {
				open := pdftest.LengthlessText(model.PermissionsAll, bits, xrefStreams)

				t.Run("shown", func(t *testing.T) {
					st := saveStore(t)
					s := openData(t, st, open)
					for page := range 2 {
						assert.Equal(t, wordsOfPage(page), wordsOf(t, st, s.Source(s.base), page))
					}
				})
				t.Run("added to", func(t *testing.T) {
					st := saveStore(t)
					s := openEditing(t, st, open, "")
					edit(t, s, addHighlight)
					saved := contents(t, save(t, s, SaveOptions{}).Path)
					require.Equal(t, open, saved[:min(len(open), len(saved))])
					for page := range 2 {
						assert.Equal(t, wordsOfPage(page), wordsShown(t, st, saved, page))
					}
				})
				t.Run("written anew", func(t *testing.T) {
					st := saveStore(t)
					s := openEditing(t, st, open, "")
					edit(t, s, `{"type":"pages.move","pages":["P1"],"before":"P0"}`)
					saved := contents(t, save(t, s, SaveOptions{}).Path)
					assertNoneAdded(t, saved)
					assertWhole(t, st, saved, 0, 1)
					assertWhole(t, st, saved, 1, 0)
				})
				t.Run("inserted", func(t *testing.T) {
					st := saveStore(t)
					s := openEditing(t, st, pdftest.Text(1), "")
					edit(t, s, insertion(t, open, s.Snapshot().State.Pages[0].ID, "1-2"))
					saved := contents(t, save(t, s, SaveOptions{}).Path)
					assertNoneAdded(t, saved)
					assertWhole(t, st, saved, 1, 0)
					assertWhole(t, st, saved, 2, 1)
				})
				t.Run("unlocked", func(t *testing.T) {
					st := saveStore(t)
					s := openData(t, st, pdftest.LengthlessText(model.PermissionsPrint, bits, xrefStreams))
					unlocked, _, err := st.Unlock(t.Context(), s.ID, UnlockOptions{Copy: true})
					require.NoError(t, err)
					saved := contents(t, unlocked.Snapshot().Path)
					assertNoneAdded(t, saved)
					assertWhole(t, st, saved, 0, 0)
					assertWhole(t, st, saved, 1, 1)
				})
			})
		}
	}
}
