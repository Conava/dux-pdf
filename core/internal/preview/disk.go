package preview

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/atomicfile"
	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/filelock"
)

const (
	// Both pictures of every file that the list shows.
	maxStoredFiles = 200
	maxStoredBytes = 64 << 20
	// The largest picture that is drawn, with room for the two headers.
	maxStoredFile = maxRatio*maxHeight*maxHeight*3 + maxHead
	maxHead       = 256
	storedMagic   = "dpdf-preview 1"
)

// Disk keeps the previews of recent files between runs, one per file for the first page and one for the page read
// last. All windows share the folder and take turns, so none deletes what another has just stored.
type Disk struct {
	folder string
	listed func() []string // the recent files, read anew
	files  int
	bytes  int64
}

func NewDisk(folder string, listed func() []string) *Disk {
	return &Disk{folder: folder, listed: listed, files: maxStoredFiles, bytes: maxStoredBytes}
}

// Stored is a picture from the disk. Page and Box are what was asked for when it was drawn.
type Stored struct {
	Page, Box int
	W, H      int
	PPM       []byte
}

// Identity changes with the content of a file. The device number is left out, as it can differ after a restart, and
// the change time is in, as a program can put the modification time back.
func Identity(info os.FileInfo) string {
	var inode uint64
	var changed int64
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		inode, changed = st.Ino, st.Ctim.Nano()
	}
	return fmt.Sprintf("%d:%d:%d:%d", inode, info.Size(), info.ModTime().UnixNano(), changed)
}

// The name doesn't tell the path.
func stem(path string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(path)))
	return hex.EncodeToString(sum[:])
}

func (d *Disk) file(path string, read bool) string {
	suffix := "-first"
	if read {
		suffix = "-read"
	}
	return filepath.Join(d.folder, stem(path)+suffix)
}

// locked takes this process's turn.
func (d *Disk) locked(do func() error) error {
	return filelock.Do("previews", filelock.Patience, func() error { return d.private(do) })
}

// private makes sure that the folder is one of our own and closed to others, before do works in it.
func (d *Disk) private(do func() error) error {
	if err := os.MkdirAll(d.folder, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(d.folder)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is no folder", d.folder)
	}
	if info.Mode().Perm() != 0o700 {
		if err := os.Chmod(d.folder, 0o700); err != nil {
			return err
		}
	}
	return do()
}

// Load gives the picture of the file with this identity. One of another identity, or a damaged one, is deleted.
func (d *Disk) Load(path string, read bool, identity string) (stored Stored, ok bool) {
	file := d.file(path, read)
	err := d.locked(func() error {
		kept, was, err := readStored(file)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || was != identity {
			return os.Remove(file)
		}
		stored, ok = kept, true
		return nil
	})
	if err != nil {
		log.Warnf("stored previews: %v", err)
	}
	return stored, ok
}

// Store keeps a picture that was drawn of the file with this identity, if it is still that file and a recent one.
// The caller never passes one of an encrypted file.
func (d *Disk) Store(path string, read bool, identity string, s Stored) {
	data := fmt.Appendf(nil, "%s %d %d %s\n", storedMagic, s.Page, s.Box, identity)
	data = append(data, s.PPM...)
	if len(data) > maxStoredFile {
		return
	}
	err := d.locked(func() error {
		// Looked at in our turn: a save that comes after this clears the folder after us.
		info, err := os.Stat(path)
		if err != nil || Identity(info) != identity || !slices.Contains(d.listed(), filepath.Clean(path)) {
			return nil
		}
		file := d.file(path, read)
		if err := atomicfile.WriteFile(file, data, 0o600); err != nil {
			return err
		}
		return d.evict(file)
	})
	if err != nil {
		log.Warnf("stored previews: %v", err)
	}
}

func (d *Disk) evict(newest string) error {
	entries, err := os.ReadDir(d.folder)
	if err != nil {
		return err
	}
	type entry struct {
		path string
		size int64
		at   time.Time
	}
	var all []entry
	var total int64
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		total += info.Size()
		all = append(all, entry{filepath.Join(d.folder, e.Name()), info.Size(), info.ModTime()})
	}
	slices.SortFunc(all, func(a, b entry) int { return a.at.Compare(b.at) })
	count := len(all)
	for _, e := range all {
		if count <= d.files && total <= d.bytes {
			break
		}
		if e.path == newest {
			continue
		}
		if err := os.Remove(e.path); err != nil {
			return err
		}
		count, total = count-1, total-e.size
	}
	return nil
}

// Remove drops the pictures of the file.
func (d *Disk) Remove(path string) {
	d.drop(func() error {
		for _, read := range []bool{false, true} {
			if err := os.Remove(d.file(path, read)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		return nil
	})
}

// Clear drops every picture.
func (d *Disk) Clear() {
	d.drop(func() error {
		entries, err := os.ReadDir(d.folder)
		for _, e := range entries {
			err = errors.Join(err, os.Remove(filepath.Join(d.folder, e.Name())))
		}
		return err
	})
}

// drop deletes also when the turn can't be had: a picture too few is only drawn again.
func (d *Disk) drop(do func() error) {
	err := d.locked(do)
	if errors.Is(err, filelock.ErrUnavailable) {
		err = d.private(do)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warnf("stored previews: %v", err)
	}
}

// Sweep is called before the recent files are looked at, and what it returns afterwards. seen has each file that
// answered, with nil for one that can't be reached. Pictures of files that aren't listed go, and those that don't fit
// their file, unless they were stored since the look began.
func (d *Disk) Sweep() func(seen map[string]os.FileInfo) {
	before := map[string]os.FileInfo{}
	entries, _ := os.ReadDir(d.folder)
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			before[e.Name()] = info
		}
	}
	return func(seen map[string]os.FileInfo) {
		if len(before) == 0 && len(seen) == 0 {
			return
		}
		d.drop(func() error {
			listed := map[string]string{}
			for _, path := range d.listed() {
				listed[stem(path)] = path
			}
			entries, err := os.ReadDir(d.folder)
			for _, e := range entries {
				name, kind, _ := strings.Cut(e.Name(), "-")
				path, ok := listed[name]
				// Anything else in here is left from a write that didn't end.
				if ok && (kind == "first" || kind == "read") {
					info, answered := seen[path]
					if !answered || fits(filepath.Join(d.folder, e.Name()), info) {
						continue
					}
					was, now := before[e.Name()], (os.FileInfo)(nil)
					if now, _ = e.Info(); was == nil || now == nil || !os.SameFile(was, now) || !was.ModTime().Equal(now.ModTime()) {
						continue
					}
				}
				err = errors.Join(err, os.Remove(filepath.Join(d.folder, e.Name())))
			}
			return err
		})
	}
}

func fits(file string, info os.FileInfo) bool {
	if info == nil {
		return false
	}
	stored, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer stored.Close()
	// Only the first line, as this runs for every picture at each look at the list.
	head := make([]byte, maxHead)
	n, _ := io.ReadFull(stored, head)
	line, _, _ := bytes.Cut(head[:n], []byte("\n"))
	_, _, identity, ok := parseHead(string(line))
	return ok && identity == Identity(info)
}

func parseHead(line string) (page, box int, identity string, ok bool) {
	rest, ok := strings.CutPrefix(line, storedMagic+" ")
	fields := strings.Fields(rest)
	if !ok || len(fields) != 3 {
		return 0, 0, "", false
	}
	if _, err := fmt.Sscan(fields[0]+" "+fields[1], &page, &box); err != nil {
		return 0, 0, "", false
	}
	return page, box, fields[2], true
}

var errDamaged = errors.New("not a stored preview")

// readStored trusts nothing about the file.
func readStored(path string) (Stored, string, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Stored{}, "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return Stored{}, "", err
	}
	if !info.Mode().IsRegular() || info.Size() > maxStoredFile {
		return Stored{}, "", errDamaged
	}
	data, err := io.ReadAll(io.LimitReader(file, maxStoredFile))
	if err != nil {
		return Stored{}, "", err
	}
	head, ppm, _ := bytes.Cut(data, []byte("\n"))
	page, box, identity, ok := parseHead(string(head))
	if !ok {
		return Stored{}, "", errDamaged
	}
	s := Stored{Page: page, Box: box, PPM: ppm}
	parts := bytes.SplitN(ppm, []byte("\n"), 4)
	if len(parts) != 4 {
		return Stored{}, "", errDamaged
	}
	if _, err := fmt.Sscan(string(parts[1]), &s.W, &s.H); err != nil ||
		s.W < 1 || s.W > maxRatio*maxHeight || s.H < 1 || s.H > maxHeight ||
		len(parts[3]) != s.W*s.H*3 || string(ppm) != fmt.Sprintf("P6\n%d %d\n255\n%s", s.W, s.H, parts[3]) {
		return Stored{}, "", errDamaged
	}
	return s, identity, nil
}
