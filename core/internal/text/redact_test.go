package text

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
)

type redactedDocs struct {
	*fakeDocs
	redacted *doc.Redacted
}

func (r *redactedDocs) Resolve(docID, pageID string) (*engine.Source, doc.Page, error) {
	src, page, err := r.fakeDocs.Resolve(docID, pageID)
	page.Redacted = r.redacted
	return src, page, err
}

func TestRedactedTextIsNotSelectedCopiedOrFound(t *testing.T) {
	s, plain := open(t, twoLines("Call Quavondrel tomorrow", "about Quavondrel again"), 1)
	docs := &redactedDocs{fakeDocs: plain}
	s.docs = docs
	from, to := Point{"p1", 0, 0}, Point{"p1", 300, 400}
	whole := func() (string, []PageQuads, [][4]float64) {
		t.Helper()
		copied, err := s.Copy(t.Context(), "d1", from, to, Char)
		require.NoError(t, err)
		all, err := s.CopyAll(t.Context(), "d1")
		require.NoError(t, err)
		require.Equal(t, copied, strings.TrimSpace(all))
		quads, err := s.Select(t.Context(), "d1", from, to, Char)
		require.NoError(t, err)
		lines, err := s.Lines(t.Context(), "d1", "p1")
		require.NoError(t, err)
		return copied, quads, lines
	}
	before, quads, _ := whole()
	require.Equal(t, "Call Quavondrel tomorrow\nabout Quavondrel again", before)
	require.Equal(t, 2, searchCount(t, s, "Quavondrel"))

	docs.redacted = &doc.Redacted{Areas: [][4]float64{{42, 345, 105, 365}, {10, 330, 300, 343}}}
	after, left, lines := whole()
	assert.Equal(t, "Call tomorrow", after)
	assert.Len(t, left[0].Quads, 1)
	assert.Equal(t, quads[0].Quads[0], left[0].Quads[0], "the line goes on behind the gap")
	assert.Len(t, lines, 1)
	assert.Zero(t, searchCount(t, s, "quavondrel"))
	assert.Equal(t, 1, searchCount(t, s, "tomorrow"))
	word, err := s.Copy(t.Context(), "d1", Point{"p1", 70, 48}, Point{"p1", 70, 48}, Word)
	require.NoError(t, err)
	assert.Contains(t, []string{"Call", "tomorrow"}, word, "the nearest that is left")

	docs.redacted = nil
	undone, _, _ := whole()
	assert.Equal(t, before, undone)
}
