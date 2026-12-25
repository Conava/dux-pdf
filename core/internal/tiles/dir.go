package tiles

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/Conava/dux-pdf/core/internal/appname"
	"github.com/duxlabs-dev/dux-go/log"
)

const dirPrefix = appname.Name + "-tiles-"

// The lock on it lasts as long as the process, so a folder without one was left behind by a crash.
type Dir struct {
	path string
	lock *os.File
}

func OpenDir(base string) (*Dir, error) {
	removeAbandoned(base)
	// Another process starting now may lock and remove the folder before it is locked here.
	for range 5 {
		path, err := os.MkdirTemp(base, dirPrefix+"*")
		if err != nil {
			return nil, fmt.Errorf("create tile folder: %w", err)
		}
		lock, err := lockDir(path)
		if err != nil {
			continue
		}
		if sameDir(lock, path) && private(lock) {
			return &Dir{path: path, lock: lock}, nil
		}
		lock.Close()
	}
	return nil, fmt.Errorf("can't get a tile folder of its own in %s", base)
}

func (d *Dir) Path() string { return d.path }

func (d *Dir) Close() error {
	err := os.RemoveAll(d.path)
	d.lock.Close()
	return err
}

func removeAbandoned(base string) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, entry := range entries {
		number, found := strings.CutPrefix(entry.Name(), dirPrefix)
		if _, err := strconv.Atoi(number); !found || err != nil || !entry.IsDir() {
			continue
		}
		path := filepath.Join(base, entry.Name())
		lock, err := lockDir(path)
		if err != nil {
			continue
		}
		if private(lock) {
			if err := os.RemoveAll(path); err != nil {
				log.Warnf("remove %s: %v", path, err)
			}
		}
		lock.Close()
	}
}

func lockDir(path string) (*os.File, error) {
	dir, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		dir.Close()
		return nil, err
	}
	return dir, nil
}

// Without a runtime folder of the session, others can create folders in base too.
func private(dir *os.File) bool {
	info, err := dir.Stat()
	if err != nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Getuid() && info.Mode().Perm() == 0o700
}

func sameDir(open *os.File, path string) bool {
	a, err := open.Stat()
	if err != nil {
		return false
	}
	b, err := os.Lstat(path)
	return err == nil && os.SameFile(a, b)
}
