// Package watch tells when files were written or replaced.
package watch

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"golang.org/x/sys/unix"
)

// Quiet is how long a file is left alone before it counts as changed. Some programs write it in several steps. Only tests
// change it.
var Quiet = 300 * time.Millisecond

const written = unix.IN_CLOSE_WRITE | unix.IN_MOVED_TO

var errClosed = errors.New("the watcher is closed")

// Watcher is ready to use when it is zero, and safe for concurrent use. It watches folders, since most programs put a
// new file in the place of the old one.
type Watcher struct {
	mu     sync.Mutex
	closed bool
	events *os.File // nil until the first Add
	done   chan struct{}
	// fd is that of events. A call that hangs on a drive would keep events.Close waiting, so it can't go through it.
	fd int
	// adding counts the calls of Add that may have been given a folder nothing is noted about yet.
	adding  int
	folders map[int32]int // how many names are watched in each
	files   map[name][]*file
}

type name struct {
	folder int32
	base   string
}

type timer interface {
	Stop() bool
	Reset(time.Duration) bool
}

// Only tests change it.
var afterFunc = func(d time.Duration, f func()) timer { return time.AfterFunc(d, f) }

type file struct {
	names []name
	timer timer // nil until Add is done
}

// Add calls changed each time one of the paths, which are names of one file, was written or replaced. The first call
// comes in any case, since the file may have changed before. Add takes as long as the drive takes to answer.
func (w *Watcher) Add(changed func(), paths ...string) (stop func(), err error) {
	fd, err := w.begin()
	if err != nil {
		return nil, err
	}
	defer w.end()
	f := &file{}
	for _, path := range paths {
		folder, err := unix.InotifyAddWatch(fd, filepath.Dir(path), written|unix.IN_ONLYDIR)
		if err != nil {
			w.remove(f)
			return nil, os.NewSyscallError("inotify_add_watch", err)
		}
		w.note(f, name{int32(folder), filepath.Base(path)})
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil, errClosed
	}
	f.timer = afterFunc(Quiet, changed)
	return func() { w.remove(f) }, nil
}

func (w *Watcher) begin() (fd int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, errClosed
	}
	if w.events == nil {
		fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
		if err != nil {
			return 0, os.NewSyscallError("inotify_init1", err)
		}
		w.fd, w.events, w.done = fd, os.NewFile(uintptr(fd), "inotify"), make(chan struct{})
		w.folders, w.files = map[int32]int{}, map[name][]*file{}
		go w.read()
	}
	w.adding++
	return w.fd, nil
}

func (w *Watcher) end() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.adding--
	w.sweep()
}

func (w *Watcher) note(f *file, n name) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if slices.Contains(f.names, n) {
		return
	}
	f.names = append(f.names, n)
	w.files[n] = append(w.files[n], f)
	w.folders[n.folder]++
}

func (w *Watcher) remove(f *file) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if f.timer != nil {
		f.timer.Stop()
	}
	for _, n := range f.names {
		w.files[n] = slices.DeleteFunc(w.files[n], func(other *file) bool { return other == f })
		if len(w.files[n]) == 0 {
			delete(w.files, n)
		}
		if _, ok := w.folders[n.folder]; ok {
			w.folders[n.folder]--
		}
	}
	f.names = nil
	w.sweep()
}

// sweep lets go of folders without a file. The system gives one number to all who watch a folder, so it waits for those
// that may just have been given it. The caller holds mu.
func (w *Watcher) sweep() {
	if w.adding > 0 || w.closed {
		return
	}
	for folder, names := range w.folders {
		if names == 0 {
			_, _ = unix.InotifyRmWatch(w.fd, uint32(folder))
			delete(w.folders, folder)
		}
	}
}

func (w *Watcher) read() {
	defer close(w.done)
	buffer := make([]byte, 64<<10)
	for {
		n, err := w.events.Read(buffer)
		if err != nil {
			if !errors.Is(err, os.ErrClosed) {
				log.Warnf("changes of files aren't reported any more: %v", err)
			}
			return
		}
		w.handle(buffer[:n])
	}
}

func (w *Watcher) handle(events []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	for len(events) >= unix.SizeofInotifyEvent {
		folder := int32(binary.NativeEndian.Uint32(events))
		mask := binary.NativeEndian.Uint32(events[4:])
		end := unix.SizeofInotifyEvent + int(binary.NativeEndian.Uint32(events[12:]))
		base := strings.TrimRight(string(events[unix.SizeofInotifyEvent:end]), "\x00")
		events = events[end:]
		switch {
		case mask&unix.IN_Q_OVERFLOW != 0:
			for _, files := range w.files {
				restart(files)
			}
		case mask&unix.IN_IGNORED != 0: // the folder is gone
			delete(w.folders, folder)
		default:
			restart(w.files[name{folder, base}])
		}
	}
}

func restart(files []*file) {
	for _, f := range files {
		if f.timer != nil {
			f.timer.Reset(Quiet)
		}
	}
}

// Close doesn't wait for a call of changed.
func (w *Watcher) Close() {
	w.mu.Lock()
	first := !w.closed
	w.closed = true
	for _, files := range w.files {
		for _, f := range files {
			if f.timer != nil {
				f.timer.Stop()
			}
		}
	}
	events := w.events
	w.mu.Unlock()
	if first && events != nil {
		_ = events.Close()
		<-w.done
	}
}
