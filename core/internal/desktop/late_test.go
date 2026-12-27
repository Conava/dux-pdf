package desktop

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

// lists is a module with files of known page counts, whose stats answer only when the test lets them, and whose lists
// are late only when the test says so.
type lists struct {
	m       *Module
	asked   chan struct{}
	release chan struct{}
	started chan chan time.Time
	events  chan string
}

func heldFiles(t *testing.T, names ...string) lists {
	t.Helper()
	sandbox(t)
	dir := t.TempDir()
	bus := ipc.NewEventBus()
	m := New(bus)
	t.Cleanup(m.Close)
	for i, name := range names {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte("%PDF-"), 0o600))
		m.RecentAdd(path)
		info, err := os.Stat(path)
		require.NoError(t, err)
		m.SetFacts(path, info, Facts{Pages: 3 + i})
	}
	l := lists{
		m: m, asked: make(chan struct{}, 100), release: make(chan struct{}),
		started: make(chan chan time.Time, 100), events: make(chan string, 100),
	}
	m.Stat = func(path string) (os.FileInfo, error) {
		l.asked <- struct{}{}
		<-l.release
		return os.Stat(path)
	}
	m.Late = func() func(int) <-chan time.Time {
		late := make(chan time.Time, 1)
		l.started <- late
		return func(int) <-chan time.Time { return late }
	}

	ctx, cancel := context.WithCancel(context.Background())
	near, far := net.Pipe()
	t.Cleanup(func() { cancel(); near.Close(); far.Close() })
	bus.NewSubscriber(ctx, ipc.NewConnWriter(near)).Subscribe(RecentTopic)
	go func() {
		for scanner := bufio.NewScanner(far); scanner.Scan(); {
			l.events <- scanner.Text()
		}
	}()
	return l
}

func (l lists) list(t *testing.T) <-chan []RecentItem {
	done := make(chan []RecentItem, 1)
	go func() {
		items, err := l.m.Recent()
		assert.NoError(t, err)
		done <- items
	}()
	return done
}

func pages(items []RecentItem) []int {
	found := []int{}
	for _, item := range items {
		found = append(found, item.Pages)
	}
	return found
}

func (l lists) answered(t *testing.T) {
	t.Helper()
	await.Until(t, func() bool {
		l.m.mu.Lock()
		defer l.m.mu.Unlock()
		return len(l.m.statting) == 0
	}, "every stat to have answered")
}

func TestAListAskedWhileAnotherRunsGetsTheFactsToo(t *testing.T) {
	l := heldFiles(t, "a.pdf")

	first := l.list(t)
	await.Next(t, l.started, "the first list to wait")
	second := l.list(t)
	await.Next(t, l.started, "the second list to wait")
	close(l.release)

	assert.Equal(t, []int{3}, pages(await.Next(t, first, "the first list")))
	assert.Equal(t, []int{3}, pages(await.Next(t, second, "the second list")))
}

func TestFilesThatAnswerAfterTheListAreAnnouncedOnce(t *testing.T) {
	l := heldFiles(t, "a.pdf", "b.pdf")
	window := make(chan time.Time)
	windows := make(chan struct{}, 10)
	l.m.Gather = func() <-chan time.Time {
		windows <- struct{}{}
		return window
	}

	short := l.list(t)
	await.Next(t, l.started, "the list to wait") <- time.Time{}
	assert.Equal(t, []int{0, 0}, pages(await.Next(t, short, "the list")))
	close(l.release)
	await.Next(t, windows, "the late answers to be gathered")
	l.answered(t)
	window <- time.Time{}

	assert.Contains(t, await.Next(t, l.events, "word that the list changed"), `"`+RecentTopic+`"`)
	assert.Empty(t, windows, "one word for both files")

	// A drive that stays slow: the next list is late again, but knows what was learnt, and nothing new follows.
	release := make(chan struct{})
	l.m.Stat = func(path string) (os.FileInfo, error) { <-release; return os.Stat(path) }
	again := l.list(t)
	await.Next(t, l.started, "the list to wait") <- time.Time{}
	assert.Equal(t, []int{4, 3}, pages(await.Next(t, again, "the list")))
	close(release)
	l.answered(t)
	l.m.mu.Lock()
	defer l.m.mu.Unlock()
	assert.False(t, l.m.telling, "an answer that changes nothing is not announced")
}

func TestNothingIsAnnouncedAfterClose(t *testing.T) {
	l := heldFiles(t, "a.pdf")

	short := l.list(t)
	await.Next(t, l.started, "the list to wait") <- time.Time{}
	await.Next(t, short, "the list")
	l.m.Close()
	close(l.release)
	l.answered(t)

	l.m.mu.Lock()
	defer l.m.mu.Unlock()
	assert.False(t, l.m.telling)
}
