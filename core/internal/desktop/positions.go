package desktop

import (
	"encoding/json"
	"math"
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
}

// On disk Path is a file URI, because JSON would replace bytes that are not UTF-8.
type savedPosition struct {
	Path string `json:"path"`
	Position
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

func (m *Module) Position(path string) (Position, bool) {
	path = filepath.Clean(path)
	p := &m.positions
	p.mu.Lock()
	entries := slices.Clone(p.waiting)
	p.mu.Unlock()
	i := indexOf(entries, path)
	if i < 0 {
		entries = readPositions()
		i = indexOf(entries, path)
	}
	if i < 0 {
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
	p := &m.positions
	p.mu.Lock()
	defer p.mu.Unlock()
	p.waiting = put(p.waiting, savedPosition{Path: filepath.Clean(path), Position: at})
	if p.timer == nil {
		p.timer = time.AfterFunc(p.interval, p.flush)
	}
}
