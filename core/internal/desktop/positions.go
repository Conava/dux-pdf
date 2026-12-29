package desktop

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/duxlabs-dev/dux-go/paths"

	"github.com/Conava/dux-pdf/core/internal/appname"
	"github.com/Conava/dux-pdf/core/internal/filelock"
	"github.com/Conava/dux-pdf/core/internal/pathname"
)

const (
	maxPositions     = 500
	maxPositionBytes = 8 << 20
	writeInterval    = 2 * time.Second
)

// Page is an index, because page ids don't outlive the process.
type Position struct {
	Page int     `json:"page"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
	// Fit is "width" or "page" when the zoom followed the window, "none" for a chosen zoom, and empty in entries of
	// older versions.
	Fit string `json:"fit,omitempty"`
}

// On disk Path is a file URI, because JSON would replace bytes that are not UTF-8.
type savedPosition struct {
	Path string `json:"path"`
	// A zoom of 0 means that only the facts are known.
	Position
	Facts Facts `json:"facts,omitzero"`
}

// Facts is what the start page shows of a file. It is true for the file with this size and time only.
type Facts struct {
	Size     int64 `json:"size"`
	Modified int64 `json:"modified"`
	Pages    int   `json:"pages,omitempty"`
	// Shape is the width of the first page divided by its height.
	Shape float64 `json:"shape,omitempty"`
	// Locked says that the file asks for a password.
	Locked bool `json:"locked,omitempty"`
}

func (f Facts) of(info os.FileInfo) bool {
	return f.Size == info.Size() && f.Modified == info.ModTime().UnixNano()
}

// positions holds what isn't on disk yet, oldest first. All windows share the file, so it is read anew each time.
type positions struct {
	// writeMu is held from taking what waits until it is on disk, so an older
	// position cannot land last. Lock it before mu.
	writeMu  sync.Mutex
	mu       sync.Mutex
	interval time.Duration
	waiting  []savedPosition
	timer    *time.Timer
	closed   bool
	write    func(file string, data []byte) error
}

func positionsPath() string {
	return filepath.Join(paths.XDGStateHome(), appname.Name, "positions.json")
}

func readPositions() []savedPosition {
	var file struct {
		Entries []savedPosition `json:"entries"`
	}
	data, err := readCapped(positionsPath(), maxPositionBytes)
	if err == nil && data != nil {
		err = json.Unmarshal(data, &file)
	}
	if err != nil {
		log.Warnf("reading positions, starting empty: %v", err)
		return nil
	}
	var entries []savedPosition
	for _, e := range file.Entries {
		if path, err := pathname.FromAddress(e.Path); err == nil {
			e.Path = path
			entries = append(entries, e)
		}
	}
	return entries
}

func indexOf(entries []savedPosition, path string) int {
	return slices.IndexFunc(entries, func(e savedPosition) bool { return e.Path == path })
}

func put(entries []savedPosition, entry savedPosition) []savedPosition {
	if i := indexOf(entries, entry.Path); i >= 0 {
		if entry.Zoom == 0 {
			entry.Position = entries[i].Position
		}
		if entry.Facts == (Facts{}) {
			entry.Facts = entries[i].Facts
		}
		entries = slices.Delete(entries, i, i+1)
	}
	entries = append(entries, entry)
	return entries[max(0, len(entries)-maxPositions):]
}

func (p *positions) flush() {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	p.mu.Lock()
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	batch := slices.Clone(p.waiting)
	p.mu.Unlock()
	if len(batch) == 0 {
		return
	}
	err := filelock.Do("positions", filelock.Patience, func() error {
		entries := readPositions()
		for _, entry := range batch {
			entries = put(entries, entry)
		}
		for i := range entries {
			entries[i].Path = pathname.Address(entries[i].Path)
		}
		data, err := json.Marshal(map[string]any{"entries": entries})
		if err != nil {
			return err
		}
		return p.write(positionsPath(), data)
	})
	if err != nil {
		// They stay in waiting, and the next write takes them along.
		log.Warnf("writing positions: %v", err)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.waiting = slices.DeleteFunc(p.waiting, func(e savedPosition) bool { return slices.Contains(batch, e) })
}

// all is what is on disk with what waits put over it.
func (p *positions) all() []savedPosition {
	p.mu.Lock()
	waiting := slices.Clone(p.waiting)
	p.mu.Unlock()
	entries := readPositions()
	for _, entry := range waiting {
		entries = put(entries, entry)
	}
	return entries
}

func (m *Module) Position(path string) (Position, bool) {
	entries := m.positions.all()
	i := indexOf(entries, filepath.Clean(path))
	if i < 0 || entries[i].Zoom == 0 {
		return Position{}, false
	}
	return entries[i].Position, true
}

func (m *Module) SetPosition(path string, at Position) {
	if !filepath.IsAbs(path) {
		log.Warnf("positions: not an absolute path: %q", path)
		return
	}
	if at.Page < 0 || !(at.Zoom > 0) || math.IsInf(at.Zoom, 0) || math.IsNaN(at.Y) || math.IsInf(at.Y, 0) {
		return
	}
	if at.Fit != "width" && at.Fit != "page" && at.Fit != "none" {
		at.Fit = ""
	}
	m.positions.queue(savedPosition{Path: filepath.Clean(path), Position: at})
}

// SetFacts remembers facts of the file that info describes.
func (m *Module) SetFacts(path string, info os.FileInfo, facts Facts) {
	if !filepath.IsAbs(path) {
		return
	}
	path = filepath.Clean(path)
	facts.Size, facts.Modified = info.Size(), info.ModTime().UnixNano()
	if math.IsNaN(facts.Shape) || math.IsInf(facts.Shape, 0) || facts.Shape < 0 {
		facts.Shape = 0
	}
	entries := m.positions.all()
	if i := indexOf(entries, path); i >= 0 && entries[i].Facts == facts {
		return
	}
	m.positions.queue(savedPosition{Path: path, Facts: facts})
}

func (p *positions) queue(entry savedPosition) {
	p.mu.Lock()
	p.waiting = put(p.waiting, entry)
	closed := p.closed
	if !closed && p.timer == nil {
		p.timer = time.AfterFunc(p.interval, p.flush)
	}
	p.mu.Unlock()
	// Nothing may be written later than the end of the app, so it is written now.
	if closed {
		p.flush()
	}
}

func (p *positions) close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.flush()
}
