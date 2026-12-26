// Package recovery keeps the changes of open documents on disk, so they outlast a crash. Each document has a folder
// with a copy of every file it is made of and a log of every change since it was opened. Whoever reads it applies the
// log to the copy again.
//
// A folder belongs to the process that has the lock in it. One without a lock was left behind.
package recovery

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/filelock"
	"github.com/Conava/dux-pdf/core/internal/pathname"
)

var (
	// ErrPassword means that the document has a password and this isn't it.
	ErrPassword = errors.New("wrong password for the kept changes")
	ErrDamaged  = errors.New("the kept changes are damaged")
	ErrFormat   = errors.New("the kept changes have an unknown format")
	// ErrTries means that recovering was started MaxTries times and never came to an end.
	ErrTries = errors.New("recovering failed too often")
	// ErrTooLarge ends the log of a document for good.
	ErrTooLarge = errors.New("too much to keep for recovery")
)

const MaxTries = 3

const formatVersion = 1

const (
	maxAbout    = 64 << 10
	maxFrame    = 64 << 20
	maxLog      = 256 << 20
	maxFrames   = 100_000
	maxDraft    = 8 << 20
	maxDraftOps = 16
	maxSource   = 2 << 30
	maxInMemory = 256 << 20 // larger sources are read from their file
)

// How much an entry and the whole log may hold, since a few bytes of JSON can take hundreds in memory. An operation
// lists at most 20,000 pages or annotations, an inserted page is two objects, and most tokens are the numbers of
// drawings.
const (
	maxEntryObjects = 50_000
	maxLogObjects   = 1_000_000
	maxEntryTokens  = 4_000_000
	maxLogTokens    = 16_000_000
)

const (
	lockFile   = "lock"
	aboutFile  = "about.json"
	logFile    = "log"
	draftFile  = "draft"
	cleanFile  = "clean"
	triesFile  = "tries"
	failedFile = "failed"
	baseSource = "s1"

	newPrefix  = ".new-"
	gonePrefix = ".gone-"
)

// about is readable without the password.
type about struct {
	Format int           `json:"format"`
	Path   pathname.Path `json:"path"`
	Salt   []byte        `json:"salt"`
	Locked bool          `json:"locked"`
}

// Source is a file the document is made of.
type Source struct {
	Reader io.ReaderAt
	Size   int64
}

type Sum struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Start is the document as it was opened.
type Start struct {
	Path     pathname.Path `json:"path"` // empty for a new document
	Identity string        `json:"identity"`
	Pages    []string      `json:"pages"`
	Meta     doc.Meta      `json:"meta"`
	Source   Sum           `json:"source"` // set by the journal
}

type Entry struct {
	Record doc.Record `json:"record"`
	Agreed bool       `json:"agreed,omitzero"` // the user agreed to break the signature
	// Source is set by the journal for an insert. It is missing when the file was closed before it could be copied, and
	// then no undo or redo reaches its pages.
	Source *Sum   `json:"source,omitzero"`
	Saved  *Saved `json:"saved,omitzero"`
}

type Saved struct {
	Path     pathname.Path `json:"path"`
	Identity string        `json:"identity"`
	Unsigned bool          `json:"unsigned,omitzero"`
}

// Draft has the operations for what the user hasn't finished yet. It counts only if the log ends at Rev.
type Draft struct {
	Rev int              `json:"rev"`
	Ops []jsontext.Value `json:"ops"`
}

type Content struct {
	Start   Start
	Entries []Entry
	Draft   *Draft
	// DraftLost says that there is a draft and it can't be read.
	DraftLost bool
}

// extent is how far the log goes.
type extent struct {
	end             int64 // of the last whole frame
	frames          int
	objects, tokens int
}

// count adds what is in an entry, and says whether that stays within the limits.
func (e *extent) count(payload []byte) bool {
	objects, tokens := 0, 0
	// The names are checked when the entry is decoded.
	for d := jsontext.NewDecoder(bytes.NewBuffer(payload), jsontext.AllowDuplicateNames(true)); ; tokens++ {
		token, err := d.ReadToken()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return false
		}
		// A null in a list becomes a whole value too.
		if token.Kind() == '{' || token.Kind() == 'n' {
			objects++
		}
		if objects > maxEntryObjects || tokens > maxEntryTokens {
			return false
		}
	}
	e.objects += objects
	e.tokens += tokens
	return e.objects <= maxLogObjects && e.tokens <= maxLogTokens
}

type folder struct {
	path string
	lock *os.File
}

func (f *folder) file(name string) string { return filepath.Join(f.path, name) }

// hold fails when the owner deleted the folder just before.
func hold(path string) (*os.File, error) {
	lock, err := filelock.Hold(filepath.Join(path, lockFile))
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(lock.Name()); err != nil {
		lock.Close()
		return nil, err
	}
	return lock, nil
}

// remove renames first, so a folder that is only half deleted is never taken for a whole one.
func (f *folder) remove() error {
	defer f.lock.Close()
	gone := filepath.Join(filepath.Dir(f.path), gonePrefix+filepath.Base(f.path))
	if err := os.Rename(f.path, gone); err != nil {
		return err
	}
	return os.RemoveAll(gone)
}

// open is for files that anybody may have put there: a link isn't followed, and a pipe doesn't block.
func (f *folder) open(name string, limit int64) (*os.File, int64, error) {
	file, err := os.OpenFile(f.file(name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, 0, ErrDamaged
	}
	if err != nil {
		return nil, 0, err
	}
	info, err := file.Stat()
	if err == nil && (!info.Mode().IsRegular() || info.Size() > limit) {
		err = ErrDamaged
	}
	if err != nil {
		file.Close()
		return nil, 0, err
	}
	return file, info.Size(), nil
}

func (f *folder) read(name string, limit int64) ([]byte, error) {
	file, size, err := f.open(name, limit)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data := make([]byte, size)
	if _, err := io.ReadFull(file, data); err != nil {
		return nil, err
	}
	return data, nil
}

func (f *folder) has(name string) bool {
	_, err := os.Lstat(f.file(name))
	return err == nil
}

// Some file systems can't sync a folder.
func syncFolder(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.ENOTSUP) {
		return err
	}
	return nil
}

var (
	sourceID = regexp.MustCompile(`^s[1-9][0-9]{0,8}$`)
	pageID   = regexp.MustCompile(`^p[1-9][0-9]{0,18}$`)
)

func isPageID(id string) bool {
	if !pageID.MatchString(id) {
		return false
	}
	_, err := strconv.ParseInt(id[1:], 10, 64)
	return err == nil
}
