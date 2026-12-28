package recovery

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/atomicfile"
	"github.com/duxlabs-dev/dux-go/log"
)

const (
	unfinishedAge = time.Minute
	failedBytes   = 1 << 30

	// KeptAge is how long something stays that the user knows of and may still want.
	KeptAge = 30 * 24 * time.Hour

	// What seems older than this was more likely dated before the clock was put far ahead.
	clockDoubt = 365 * 24 * time.Hour
)

// StartsOver reports whether at can't be believed, because it is too long ago or more than a day ahead. The file at
// path then counts from from, so it isn't deleted for its age before KeptAge has passed, and doesn't stay for good.
func StartsOver(path string, at, from time.Time) bool {
	if age := time.Since(at); age <= clockDoubt && age >= -24*time.Hour {
		return false
	}
	if err := os.Chtimes(path, from, from); err != nil {
		log.Warnf("the age of something kept can't be reset: %v", err)
	}
	return true
}

// Dir is safe for concurrent use.
type Dir struct {
	root   string
	lastID atomic.Int64
}

// Open doesn't touch the disk.
func Open(root string) *Dir { return &Dir{root: root} }

// Folder was left behind and belongs to this process now. It is not safe for concurrent use, except for Settle.
type Folder struct {
	folder
	ID     string // counts within the Dir
	Path   string // of the document, empty for a new one. Only Start.Path is protected against changes.
	Locked bool
	Tries  int

	created time.Time
	about   about
	broken  error // why about.json can't be used
	key     *key  // since Read
	log     extent
}

// Claim takes over the folders that were left behind, those with the fewest tries first and then the oldest. What this
// process has already isn't in the list. It also deletes what nobody needs any more.
func (d *Dir) Claim(most int) []*Folder {
	entries, err := os.ReadDir(d.root)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warnf("changes kept for recovery can't be listed: %v", err)
	}
	var waiting []*Folder
	var failed []failedFolder
	for _, entry := range entries {
		path := filepath.Join(d.root, entry.Name())
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") && !old(entry) {
			continue
		}
		lock, err := hold(path)
		if err != nil {
			continue
		}
		// Others may have been let in since, and what is written from now on goes to files that are here already.
		if err := os.Chmod(path, 0o700); err != nil {
			log.Warnf("changes kept for recovery can't be made private: %v", err)
		}
		f := folder{path: path, lock: lock}
		switch {
		case strings.HasPrefix(entry.Name(), "."):
			logRemoval(os.RemoveAll(path))
			lock.Close()
		case f.has(failedFile):
			failed = append(failed, f.failed())
		case f.has(cleanFile):
			logRemoval(f.remove())
		default:
			waiting = append(waiting, f.waiting())
		}
	}
	cleanFailed(failed, time.Now())

	slices.SortFunc(waiting, func(a, b *Folder) int {
		return cmp.Or(cmp.Compare(a.Tries, b.Tries), a.created.Compare(b.created))
	})
	for _, f := range waiting[min(most, len(waiting)):] {
		f.Release()
	}
	waiting = waiting[:min(most, len(waiting))]
	for _, f := range waiting {
		f.ID = "r" + strconv.FormatInt(d.lastID.Add(1), 10)
	}
	return waiting
}

func old(entry fs.DirEntry) bool {
	info, err := entry.Info()
	return err == nil && time.Since(info.ModTime()) > unfinishedAge
}

func logRemoval(err error) {
	if err != nil {
		log.Warnf("changes kept for recovery can't be deleted: %v", err)
	}
}

func (f folder) waiting() *Folder {
	w := &Folder{folder: f}
	data, err := f.read(aboutFile, maxAbout)
	if err == nil && json.Unmarshal(data, &w.about) != nil {
		err = ErrDamaged
	}
	path := string(w.about.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		w.broken = ErrDamaged
	case err != nil:
		w.broken = err
	case path != "" && !filepath.IsAbs(path):
		w.broken = ErrDamaged
	case w.about.Format != formatVersion:
		w.Path, w.broken = path, ErrFormat
	case len(w.about.Salt) != saltSize:
		w.Path, w.broken = path, ErrDamaged
	default:
		w.Path, w.Locked = path, w.about.Locked
	}
	if info, err := f.lock.Stat(); err == nil {
		w.created = info.ModTime()
	}
	if data, err := f.read(triesFile, 32); err == nil {
		if tries, err := strconv.ParseUint(string(data), 10, 31); err == nil {
			w.Tries = int(tries)
		}
	}
	return w
}

type failedFolder struct {
	folder
	size int64
	at   time.Time
}

func (f folder) failed() failedFolder {
	set := failedFolder{folder: f}
	entries, _ := os.ReadDir(f.path)
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		set.size += info.Size()
		if entry.Name() == failedFile {
			set.at = info.ModTime()
		}
	}
	return set
}

func cleanFailed(failed []failedFolder, now time.Time) {
	slices.SortFunc(failed, func(a, b failedFolder) int { return b.at.Compare(a.at) })
	var total int64
	for i, f := range failed {
		total += f.size
		// Each one a bit earlier than the one before, so they keep their order.
		from := now.Add(-time.Duration(i) * time.Second)
		expired := !StartsOver(f.file(failedFile), f.at, from) && now.Sub(f.at) > KeptAge
		if expired || i > 0 && total > failedBytes {
			logRemoval(f.remove())
			continue
		}
		f.lock.Close()
	}
}

// Try counts an attempt before it is made, so one that ends the process counts as well.
func (f *Folder) Try() error {
	if f.Tries >= MaxTries {
		return ErrTries
	}
	return f.setTries(f.Tries + 1)
}

// Untry is for an attempt that couldn't show anything, such as one with a wrong password.
func (f *Folder) Untry() error { return f.setTries(max(0, f.Tries-1)) }

func (f *Folder) setTries(tries int) error {
	if err := atomicfile.WriteFile(f.file(triesFile), []byte(strconv.Itoa(tries)), 0o600); err != nil {
		return err
	}
	f.Tries = tries
	return nil
}

// Settle forgets the attempts. It may be called at any time after Continue.
func (f *Folder) Settle() error {
	if err := os.Remove(f.file(triesFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Fail sets the folder aside: nobody claims it again, and it is deleted some time later.
func (f *Folder) Fail(code string) error {
	defer f.lock.Close()
	return atomicfile.WriteFile(f.file(failedFile), []byte(code), 0o600)
}

func (f *Folder) Remove() error { return f.remove() }

// Release leaves the folder for the next start.
func (f *Folder) Release() { f.lock.Close() }
