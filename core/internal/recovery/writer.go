package recovery

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/atomicfile"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/filelock"
	"github.com/Conava/dux-pdf/core/internal/pathname"
)

// chunk is the payload of a sealed file's frames, and how much is copied before looking whether to stop.
const chunk = 1 << 20

var errNotStorable = errors.New("a change can't be stored")

// writer belongs to the goroutine of its journal.
type writer struct {
	folder
	open func(ctx context.Context, w *writer) error // until log is set

	about about
	key   *key
	log   *os.File
	extent

	clean    bool // as on disk
	unsynced bool
	synced   time.Time
	recent   []byte // the end of the log, since the last sync that worked
	lost     bool   // the last sync failed, so recent may not be in the file

	noSpace bool // the last write failed on a full disk
}

// create gives the folder its name last, so there is never one without its base.
func (w *writer) create(ctx context.Context, root string, start Start, base Source, password string) (err error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	name := rand.Text()
	made := &writer{folder: folder{path: filepath.Join(root, newPrefix+name)}, noSpace: w.noSpace}
	if err := os.Mkdir(made.path, 0o700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			made.discard()
		}
	}()
	if made.lock, err = filelock.Hold(made.file(lockFile)); err != nil {
		return err
	}
	made.about = about{Format: formatVersion, Salt: make([]byte, saltSize), Locked: password != ""}
	_, _ = rand.Read(made.about.Salt) // never fails
	if made.key, err = newKey(password, made.about.Salt); err != nil {
		return err
	}
	if start.Source, err = made.addSource(ctx, baseSource, base); err != nil {
		return err
	}
	if err := made.putAbout(start.Path); err != nil {
		return err
	}
	if made.log, err = made.createFile(logFile); err != nil {
		return err
	}
	if err := made.append(start); err != nil {
		return err
	}
	if err := made.sync(); err != nil {
		return err
	}
	path := filepath.Join(root, name)
	if err := os.Rename(made.path, path); err != nil {
		return err
	}
	made.path = path
	if err := syncFolder(root); err != nil {
		return err
	}
	*w = *made
	return nil
}

// reopen also cuts off what a write that never finished left behind.
func (w *writer) reopen() error {
	file, err := os.OpenFile(w.file(logFile), os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	if err := file.Truncate(w.end); err != nil {
		file.Close()
		return err
	}
	w.log, w.unsynced = file, true
	return nil
}

// putAbout gives the next start the path the document has now.
func (w *writer) putAbout(path pathname.Path) error {
	next := w.about
	next.Path = path
	plain, err := json.Marshal(next)
	if err != nil {
		return errNotStorable
	}
	if err := atomicfile.WriteFile(w.file(aboutFile), plain, 0o600); err != nil {
		return err
	}
	w.about = next
	return nil
}

// createFile never opens what is there already, which could be a pipe or another name of somebody's file.
func (w *writer) createFile(name string) (*os.File, error) {
	if err := os.Remove(w.file(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return os.OpenFile(w.file(name), os.O_CREATE|os.O_EXCL|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
}

func (w *writer) add(ctx context.Context, next queued) error {
	insert, ok := next.entry.Record.Op.(*doc.PagesInsert)
	if ok && next.source != nil {
		sum, err := w.addSource(ctx, insert.Source, *next.source)
		switch {
		case err == nil:
			next.entry.Source = &sum
		case ctx.Err() != nil || !errors.Is(err, os.ErrClosed):
			return err
		}
		// The document closes a file once no undo or redo reaches its pages. It closes all of them when the journal
		// ends, which says nothing about this one.
	}
	if saved := next.entry.Saved; saved != nil && saved.Path != w.about.Path {
		if err := w.putAbout(saved.Path); err != nil {
			return err
		}
	}
	err := w.append(next.entry)
	if err != nil && next.entry.Source != nil {
		_ = os.Remove(w.file(insert.Source + ".pdf")) // the next try copies it again
	}
	return err
}

func (w *writer) append(content any) error {
	payload, err := json.Marshal(content)
	if err != nil {
		return errNotStorable
	}
	size, next := int64(frameOverhead+len(payload)), w.extent
	if size > maxFrame || w.end+size > maxLog || w.frames >= maxFrames || !next.count(payload) {
		return ErrTooLarge
	}
	frame := w.key.seal(payload, place(logFile, w.frames))
	if _, err := w.log.WriteAt(frame, w.end); err != nil {
		_ = w.log.Truncate(w.end) // the next write goes to the same place anyway
		return err
	}
	next.end += size
	next.frames++
	w.extent, w.recent, w.unsynced = next, append(w.recent, frame...), true
	return nil
}

// addSource leaves the file on disk before any entry names it, and nothing after an error.
func (w *writer) addSource(ctx context.Context, id string, src Source) (sum Sum, err error) {
	sealed := w.about.Locked && id != baseSource
	if src.Size > maxSource || sealed && src.Size > maxInMemory {
		return Sum{}, ErrTooLarge
	}
	// The first try doesn't ask, since a copy that shares its bytes with the original needs no space.
	if w.noSpace {
		if err := w.hasSpace(src.Size); err != nil {
			return Sum{}, err
		}
	}
	file, err := w.createFile(id + ".pdf")
	if err != nil {
		return Sum{}, err
	}
	defer func() {
		file.Close()
		if err != nil {
			_ = os.Remove(file.Name())
		}
	}()
	if sealed {
		sum, err = w.sealSource(ctx, file, id, src)
	} else {
		sum, err = copySource(ctx, file, src)
	}
	if err != nil {
		return Sum{}, withoutPath(err)
	}
	if err := errors.Join(file.Sync(), syncFolder(w.path)); err != nil {
		return Sum{}, err
	}
	return sum, nil
}

// hasSpace keeps repeated tries from filling the disk again and again, which other programs would notice.
func (w *writer) hasSpace(size int64) error {
	var disk syscall.Statfs_t
	if err := syscall.Statfs(w.path, &disk); err != nil {
		return err
	}
	// The log needs some space as well.
	if int64(disk.Bavail)*disk.Frsize < size+chunk {
		return syscall.ENOSPC
	}
	return nil
}

// copySource copies between two files where it can, so the file system may let them share the bytes.
func copySource(ctx context.Context, file *os.File, src Source) (Sum, error) {
	from := io.Reader(io.NewSectionReader(src.Reader, 0, src.Size))
	if original, ok := src.Reader.(*os.File); ok {
		if _, err := original.Seek(0, io.SeekStart); err != nil {
			return Sum{}, err
		}
		from = original
	}
	hash := sha256.New()
	for at := int64(0); at < src.Size; at += chunk {
		if err := ctx.Err(); err != nil {
			return Sum{}, err
		}
		size := min(chunk, src.Size-at)
		if _, err := io.CopyN(file, from, size); err != nil {
			return Sum{}, err
		}
		if _, err := io.Copy(hash, io.NewSectionReader(file, at, size)); err != nil {
			return Sum{}, err
		}
	}
	return Sum{src.Size, hex.EncodeToString(hash.Sum(nil))}, nil
}

func (w *writer) sealSource(ctx context.Context, file *os.File, id string, src Source) (Sum, error) {
	hash, payload := sha256.New(), make([]byte, chunk)
	for at := int64(0); at < src.Size; at += chunk {
		if err := ctx.Err(); err != nil {
			return Sum{}, err
		}
		part := payload[:min(chunk, src.Size-at)]
		if _, err := io.ReadFull(io.NewSectionReader(src.Reader, at, int64(len(part))), part); err != nil {
			return Sum{}, err
		}
		hash.Write(part)
		if _, err := file.Write(w.key.seal(part, place(id, int(at/chunk)))); err != nil {
			return Sum{}, err
		}
	}
	return Sum{src.Size, hex.EncodeToString(hash.Sum(nil))}, nil
}

// withoutPath leaves out the name of an inserted file, which is nobody's business in a log.
func withoutPath(err error) error {
	var failed *fs.PathError
	if errors.As(err, &failed) {
		return failed.Err
	}
	return err
}

// putDraft keeps the old draft until the new one is on disk.
func (w *writer) putDraft(draft *Draft) error {
	var err error
	if draft != nil {
		var payload []byte
		if payload, err = json.Marshal(draft); err != nil {
			err = errNotStorable
		} else if len(draft.Ops) > maxDraftOps || len(payload) > maxDraft-frameOverhead || !new(extent).count(payload) {
			err = ErrTooLarge
		} else {
			return atomicfile.WriteFile(w.file(draftFile), w.key.seal(payload, draftFile), 0o600)
		}
	}
	if removed := os.Remove(w.file(draftFile)); !errors.Is(removed, fs.ErrNotExist) {
		err = errors.Join(err, removed)
	}
	return err
}

func (w *writer) setClean(clean bool) error {
	if clean == w.clean {
		return nil
	}
	var err error
	if clean {
		var file *os.File
		if file, err = w.createFile(cleanFile); err == nil {
			err = file.Close()
		}
	} else if err = os.Remove(w.file(cleanFile)); errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err == nil {
		w.clean, w.unsynced = clean, true
	}
	return err
}

// sync writes again what a failed one may have lost: the system can drop it from memory and still report that the next
// sync worked.
func (w *writer) sync() error {
	w.synced = time.Now()
	var err error
	if w.lost {
		_, err = w.log.WriteAt(w.recent, w.end-int64(len(w.recent)))
	}
	if err == nil {
		err = errors.Join(w.log.Sync(), syncFolder(w.path))
	}
	w.unsynced, w.lost = err != nil, err != nil
	if err == nil {
		w.recent = nil
	}
	return err
}

func (w *writer) close(remove bool) error {
	if w.log != nil {
		w.log.Close()
	}
	switch {
	case w.lock == nil: // nothing was written yet
		return nil
	case remove:
		return w.remove()
	}
	return w.lock.Close()
}

// discard is for a folder that couldn't be completed.
func (w *writer) discard() {
	if w.log != nil {
		w.log.Close()
	}
	logRemoval(os.RemoveAll(w.path))
	if w.lock != nil {
		w.lock.Close()
	}
}
