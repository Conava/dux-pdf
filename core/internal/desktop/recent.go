package desktop

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/duxlabs-dev/dux-go/atomicfile"
	"github.com/duxlabs-dev/dux-go/log"
	"github.com/duxlabs-dev/dux-go/paths"

	"github.com/Conava/dux-pdf/core/internal/appname"
	"github.com/Conava/dux-pdf/core/internal/filelock"
	"github.com/Conava/dux-pdf/core/internal/pathname"
)

const (
	pdfMime = "application/pdf"
	// Far above any real list.
	maxRecentBytes = 32 << 20
	maxRecentItems = 100
	// A list waits this long for its files before it goes out without what they didn't tell.
	statLimit = 300 * time.Millisecond
)

var self = registration{name: appname.Name, exec: "'" + appname.Name + " %u'", mime: pdfMime}

type RecentItem struct {
	Path   string    `json:"path"`
	Title  string    `json:"title"`
	Folder string    `json:"folder"`
	Used   time.Time `json:"used"`
	Exists bool      `json:"exists"`
	// The following are left out when they aren't known.
	Page   int     `json:"page,omitempty"` // the page read last, counted from 1
	Pages  int     `json:"pages,omitempty"`
	Shape  float64 `json:"shape,omitempty"`
	Locked bool    `json:"locked,omitempty"`
}

func recentFile() string { return filepath.Join(paths.XDGDataHome(), "recently-used.xbel") }

func readCapped(file string, limit int64) ([]byte, error) {
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("%s: larger than %d bytes", file, limit)
	}
	return data, err
}

// atomicfile keeps the mode of an existing list and the target of a link.
func writePrivate(file string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	_, err := atomicfile.Save(file, data, atomicfile.Options{Mode: 0o600})
	return err
}

func editRecent(change func([]byte) ([]byte, error)) error {
	// Only our own windows take turns: other applications don't lock the list.
	return filelock.Do("recent", filelock.Patience, func() error {
		file := recentFile()
		data, err := readCapped(file, maxRecentBytes)
		if err != nil {
			return err
		}
		changed, err := change(data)
		if err != nil || bytes.Equal(data, changed) {
			return err
		}
		return writePrivate(file, changed)
	})
}

// A failure must not get in the way of opening the file.
func (m *Module) RecentAdd(path string) {
	if !filepath.IsAbs(path) {
		log.Warnf("recent files: not an absolute path: %q", path)
		return
	}
	err := editRecent(func(data []byte) ([]byte, error) {
		return addEntry(data, filepath.Clean(path), self, time.Now())
	})
	if err != nil {
		log.Warnf("recent files: add %q: %v", path, err)
		return
	}
	// The new one may have pushed others off the list.
	if m.Sweep != nil {
		m.Sweep()(nil)
	}
	m.RecentChanged()
}

func (m *Module) RemoveRecent(path string) error {
	return editRecent(func(data []byte) ([]byte, error) {
		return removeEntry(data, filepath.Clean(path))
	})
}

func (m *Module) Recent() ([]RecentItem, error) {
	swept := func(map[string]os.FileInfo) {}
	if m.Sweep != nil {
		swept = m.Sweep()
	}
	items, err := readRecent()
	if err != nil {
		swept(nil)
		return items, err
	}
	swept(m.describe(items))
	return items, nil
}

// RecentPaths are the files on the list, without a look at any of them.
func (m *Module) RecentPaths() []string {
	items, err := readRecent()
	if err != nil {
		log.Warnf("recent files: %v", err)
	}
	paths := make([]string, len(items))
	for i := range items {
		paths[i] = filepath.Clean(items[i].Path)
	}
	return paths
}

func readRecent() ([]RecentItem, error) {
	data, err := readCapped(recentFile(), maxRecentBytes)
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return []RecentItem{}, err
	}
	root, err := parseXbel(data)
	if err != nil {
		return nil, err
	}
	items := []RecentItem{}
	for _, b := range root.children {
		if item, ok := recentItem(b); ok {
			items = append(items, item)
		}
	}
	slices.SortStableFunc(items, func(a, b RecentItem) int { return b.Used.Compare(a.Used) })
	return items[:min(len(items), maxRecentItems)], nil
}

// A statCall is one stat that runs. Lists asking meanwhile wait for the same answer, until one of them has given
// up on it.
type statCall struct {
	waiting []func(statAnswer)
	gaveUp  bool
}

type statAnswer struct {
	info os.FileInfo
	err  error
}

func (a statAnswer) differs(b statAnswer) bool {
	if a.err != nil || b.err != nil {
		return (a.err == nil) != (b.err == nil)
	}
	return a.info.Size() != b.info.Size() || !a.info.ModTime().Equal(b.info.ModTime())
}

// describe asks for each file on its own, as a drive that doesn't answer must not hold up the list. Such a file is
// listed with what its last answer said, or as there, and announced once it answers. It returns those that answered,
// nil for one that can't be reached.
func (m *Module) describe(items []RecentItem) map[string]os.FileInfo {
	seen := map[string]os.FileInfo{}
	type answer struct {
		index int
		statAnswer
	}
	answers := make(chan answer, len(items))
	got := make([]bool, len(items))
	listed := map[string]bool{}
	for _, item := range items {
		listed[item.Path] = true
	}
	waiting := 0
	for i := range items {
		path := items[i].Path
		items[i].Exists = true
		m.mu.Lock()
		call := m.statting[path]
		// One that was given up on isn't waited for again, and no second stat is added to it.
		if call != nil && call.gaveUp {
			m.mu.Unlock()
			continue
		}
		start := call == nil
		if start {
			call = &statCall{}
			m.statting[path] = call
		}
		call.waiting = append(call.waiting, func(a statAnswer) { answers <- answer{i, a} })
		m.mu.Unlock()
		waiting++
		if start {
			go m.stat(path, call)
		}
	}
	known := m.positions.all()
	apply := func(i int, a statAnswer) {
		item := &items[i]
		got[i] = true
		item.Exists = a.err == nil
		if j := indexOf(known, item.Path); a.err == nil && j >= 0 && known[j].Facts.of(a.info) {
			item.tell(known[j])
		}
	}
	late := m.Late()
wait:
	for ; waiting > 0; waiting-- {
		select {
		case a := <-answers:
			apply(a.index, a.statAnswer)
			path := filepath.Clean(items[a.index].Path)
			seen[path] = a.info
			if a.err != nil {
				seen[path] = nil
			}
		case <-late(waiting):
			break wait
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	maps.DeleteFunc(m.answered, func(path string, _ statAnswer) bool { return !listed[path] })
	for i := range items {
		if got[i] {
			continue
		}
		if call := m.statting[items[i].Path]; call != nil {
			call.gaveUp = true
		}
		// Also an answer that came in just now, which nothing else would announce.
		if a, ok := m.answered[items[i].Path]; ok {
			apply(i, a)
		}
	}
	return seen
}

func (m *Module) stat(path string, call *statCall) {
	info, err := m.Stat(path)
	a := statAnswer{info, err}
	m.mu.Lock()
	delete(m.statting, path)
	before, had := m.answered[path]
	m.answered[path] = a
	// Only news is announced, or a drive that stays slow would have the list read again and again.
	tell := call.gaveUp && (!had || a.differs(before)) && !m.telling && !m.closed
	m.telling = m.telling || tell
	waiting := call.waiting
	m.mu.Unlock()
	for _, answer := range waiting {
		answer(a)
	}
	if tell {
		go m.tellLate()
	}
}

// tellLate says once that the list changed, for all files that answer within one window.
func (m *Module) tellLate() {
	<-m.Gather()
	m.mu.Lock()
	m.telling = false
	closed := m.closed
	m.mu.Unlock()
	if !closed {
		m.RecentChanged()
	}
}

func (item *RecentItem) tell(known savedPosition) {
	item.Pages, item.Shape, item.Locked = known.Facts.Pages, known.Facts.Shape, known.Facts.Locked
	if !item.Locked && known.Zoom > 0 && known.Page < item.Pages {
		item.Page = known.Page + 1
	}
}

func recentItem(b *element) (RecentItem, bool) {
	path, err := pathname.FromAddress(b.attr("href"))
	if err != nil || b.name != "bookmark" {
		return RecentItem{}, false
	}
	mime, private, ours := "", false, false
	if meta := b.metadata(); meta != nil {
		if t := meta.child("mime-type"); t != nil {
			mime = t.attr("type")
		}
		private = meta.child("private") != nil
		if list := meta.child("applications"); list != nil {
			ours = slices.ContainsFunc(list.children, func(e *element) bool { return e.attr("name") == self.name })
		}
	}
	isPDF := mime == pdfMime || (mime == "" && strings.EqualFold(filepath.Ext(path), ".pdf"))
	// A private entry is meant only for the applications registered in it.
	if !isPDF || (private && !ours) {
		return RecentItem{}, false
	}
	item := RecentItem{Path: path, Title: filepath.Base(path), Folder: filepath.Dir(path)}
	if t := b.child("title"); t != nil {
		if title := strings.TrimSpace(string(t.text)); title != "" {
			item.Title = title
		}
	}
	item.Title, item.Folder = printable(item.Title), printable(item.Folder)
	for _, name := range []string{"added", "modified", "visited"} {
		if when, err := time.Parse(time.RFC3339Nano, b.attr(name)); err == nil && when.After(item.Used) {
			item.Used = when
		}
	}
	return item, true
}

// Other applications write this text.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}
