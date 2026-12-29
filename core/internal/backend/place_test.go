package backend

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/desktop"
	"github.com/Conava/dux-pdf/core/internal/filelock"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

// Requests are handled side by side, so a position sent on its own can lose against the close that follows it.
func TestClosingADocumentKeepsThePlaceItIsGiven(t *testing.T) {
	b := startBackend(t)
	path := writeFixture(t, "long.pdf", pdftest.Text(5))
	opened := call(t, b, "doc.open", map[string]any{"path": path})
	changed := events(t, b, "recent")

	closed := call(t, b, "doc.close", map[string]any{"docId": opened["docId"], "place": map[string]any{
		"page": pageID(opened, 3), "y": 12.0, "zoom": 1.25, "fit": "page",
	}})

	require.Equal(t, true, closed["ok"], closed)
	at, ok := previewsOf(t, b).desk.Position(path)
	require.True(t, ok)
	assert.Equal(t, desktop.Position{Page: 3, Y: 12, Zoom: 1.25, Fit: "page"}, at)
	await.Next(t, changed, "word that the list changed")
}

func TestQuittingKeepsThePlaceItIsGiven(t *testing.T) {
	b := startBackend(t)
	path := writeFixture(t, "long.pdf", pdftest.Text(5))
	opened := call(t, b, "doc.open", map[string]any{"path": path})
	saved := make(chan desktop.Position, 1)
	desktopOf(t, b).terminate = func() {
		at, _ := storedPosition(path)
		saved <- at
	}

	quit := call(t, b, "ui.quit", map[string]any{"confirmed": true, "places": []any{map[string]any{
		"docId": opened["docId"], "page": pageID(opened, 2), "y": 3.0, "zoom": 2.0, "fit": "width",
	}}})

	require.Equal(t, true, quit["ok"], quit)
	assert.Equal(t, desktop.Position{Page: 2, Y: 3, Zoom: 2, Fit: "width"}, await.Next(t, saved, "the end of the app"))
}

// Another window holding the list keeps the file from being added, for as long as it likes.
func TestAFileAddedLaterToTheRecentListIsAnnounced(t *testing.T) {
	b := startBackend(t)
	path := writeFixture(t, "a.pdf", pdftest.Text(1))
	changed := events(t, b, "recent")
	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- filelock.Do("recent", filelock.Patience, func() error { close(held); <-release; return nil })
	}()
	await.Next(t, held, "the list to be locked")
	require.Equal(t, true, call(t, b, "doc.open", map[string]any{"path": path})["ok"])
	require.Empty(t, call(t, b, "recent.list", nil)["items"])

	close(release)

	require.NoError(t, await.Next(t, done, "the list to be free"))
	listed := func() bool { return len(call(t, b, "recent.list", nil)["items"].([]any)) == 1 }
	for !listed() {
		await.Next(t, changed, "word that the list changed")
	}
}
