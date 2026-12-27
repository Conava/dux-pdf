package preview

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"

	"github.com/Conava/dux-pdf/core/internal/tiles"
)

// Key names one page of the file that had this size and time, drawn this high.
type Key struct {
	Path     string
	Size     int64
	Modified int64
	Page     int
	Height   int
}

// Picture is a PPM file.
type Picture struct {
	File string
	W, H int
}

// Cache keeps previews. Where they are kept is up to it.
type Cache interface {
	Get(Key) (Picture, bool)
	Put(key Key, ppm []byte, width, height int) (Picture, error)
	// Remove drops everything of the file at path.
	Remove(path string)
}

// folderCache keeps them in a folder that is removed at the end, and only for as long as the app runs.
type folderCache struct {
	folder string
	limit  int

	mu    sync.Mutex
	kept  map[Key]*kept
	size  int
	clock int
	names int
}

type kept struct {
	Picture
	size, used int
}

// NewFolderCache keeps up to limit bytes in folder, and drops the pictures used longest ago first.
func NewFolderCache(folder string, limit int) Cache {
	return &folderCache{folder: folder, limit: limit, kept: map[Key]*kept{}}
}

func (c *folderCache) Get(key Key) (Picture, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.kept[key]
	if entry == nil {
		return Picture{}, false
	}
	c.clock++
	entry.used = c.clock
	return entry.Picture, true
}

func (c *folderCache) Put(key Key, ppm []byte, width, height int) (Picture, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.names++
	// The folder is shared with the tiles, whose names are numbers only.
	file := filepath.Join(c.folder, "preview-"+strconv.Itoa(c.names)+".ppm")
	if err := tiles.WriteNew(file, ppm); err != nil {
		return Picture{}, err
	}
	for other, old := range c.kept {
		// Nobody asks for what the file was before.
		if other == key || other.Path == key.Path && (other.Size != key.Size || other.Modified != key.Modified) {
			c.drop(other, old)
		}
	}
	c.clock++
	entry := &kept{Picture{File: file, W: width, H: height}, len(ppm), c.clock}
	c.kept[key] = entry
	c.size += entry.size
	c.evict(key)
	return entry.Picture, nil
}

func (c *folderCache) Remove(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, entry := range c.kept {
		if key.Path == path {
			c.drop(key, entry)
		}
	}
}

func (c *folderCache) evict(newest Key) {
	if c.size <= c.limit {
		return
	}
	var keys []Key
	for key := range c.kept {
		if key != newest {
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, func(a, b Key) int { return c.kept[a].used - c.kept[b].used })
	for _, key := range keys {
		if c.size <= c.limit {
			return
		}
		c.drop(key, c.kept[key])
	}
}

func (c *folderCache) drop(key Key, entry *kept) {
	delete(c.kept, key)
	c.size -= entry.size
	_ = os.Remove(entry.File)
}
