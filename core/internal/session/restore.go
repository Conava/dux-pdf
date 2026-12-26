package session

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/duxlabs-dev/dux-go/atomicfile"
	"github.com/duxlabs-dev/dux-go/log"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/engine"
)

// CodeNoFolder is part of the socket API, like the codes in save.go.
const CodeNoFolder = "NOFOLDER"

// Restore puts an original back into its file. What was in there may be newer, so a copy of it stays in the backup
// folder. After an error, or a crash at any point, the original is still there to be told. An error with Kept means
// that the file is damaged now. It holds no lock of a document, and can last as long as the drive takes.
func (st *Store) Restore(ctx context.Context, o *Original) error {
	if err := awaitDrive(ctx, o.Path); err != nil {
		return err
	}
	return whileLocked(o.Path, func(bool) error { return st.restoreLocked(o) })
}

// awaitDrive doesn't wait longer than answerLimit. Its goroutine does.
func awaitDrive(ctx context.Context, path string) error {
	answered, stat := make(chan struct{}), statFile
	go func() {
		defer close(answered)
		_, _ = stat(path)
	}()
	select {
	case <-answered:
		return nil
	case <-time.After(answerLimit):
		return newError(engine.CodeTimeout, "the drive of %s doesn't answer", path)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (st *Store) restoreLocked(o *Original) error {
	original, err := os.Lstat(o.Kept)
	if err == nil && !original.Mode().IsRegular() {
		err = errors.New("something else has its name")
	}
	if err != nil {
		return newError(CodeNotFound, "the original is gone: %v", err)
	}
	if _, err := os.Lstat(notePath(filepath.Dir(o.Kept))); errors.Is(err, fs.ErrNotExist) {
		// Another window saved all of the document meanwhile.
		return errChanged
	}
	file, err := os.Stat(o.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		err = createFrom(o.Path, o.Kept)
	case err != nil:
		err = diskError(err)
	case !file.Mode().IsRegular():
		err = newError(CodeInvalid, "%s is not a regular file", o.Path)
	case os.SameFile(file, original):
		// Deleting the copy could delete the file.
		o.Told()
		return nil
	case !atomicfile.Writable(o.Path):
		err = newError(CodeAccess, "%s is write-protected", o.Path)
	case st.protectSources(file) != nil:
		err = newError(CodeIO, "%s is open and read from disk", o.Path)
	default:
		err = st.exchange(o, file)
	}
	if err != nil {
		return err
	}
	o.toldLater()
	discard(o.Kept)
	o.Release()
	return nil
}

func createFrom(path, original string) error {
	target, err := atomicfile.Resolve(path)
	var file *os.File
	if err == nil {
		// Nobody knows any more who was allowed to read it.
		file, err = createLocked(filepath.Dir(target), 0o600)
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return newError(CodeNoFolder, "%v", err)
	case err != nil:
		return diskError(err)
	}
	defer file.Close()
	if err = diskError(writeOver(file, original)); err == nil {
		err = move(file.Name(), target, true)
	}
	if err != nil {
		_ = os.Remove(file.Name())
		return err
	}
	return diskError(syncDirectory(filepath.Dir(target)))
}

// exchange writes in place, which keeps hard links, owner and mode. It opens the file once, so what another program
// puts at the path meanwhile is never written to.
func (st *Store) exchange(o *Original, before os.FileInfo) error {
	path, original := o.Path, o.Kept
	// A device that has taken its place may let opening wait.
	file, err := os.OpenFile(path, os.O_RDWR|unix.O_NONBLOCK, 0)
	if err != nil {
		return diskError(err)
	}
	defer file.Close()
	switch opened, err := file.Stat(); {
	case err != nil:
		return diskError(err)
	case !os.SameFile(opened, before):
		return errChanged
	case hasContent(file, original):
		return nil
	}
	replaced, inUse, err := copyOpen(path, file)
	if err != nil {
		return diskError(err)
	}
	defer inUse.Close()
	syncBackup(filepath.Dir(replaced))
	log.Infof("%s gets its original back, what was in it is kept in %s", path, replaced)
	identity := atomicfile.Identity(before)
	// A full disk shows before anything is overwritten, where the file system can reserve. That changes the file's time.
	if err := reserve(file, original); err != nil {
		st.stillTheirs(path, replaced, identity)
		discard(replaced)
		return diskError(err)
	}
	asKept := func() bool { return hasContent(file, replaced) }
	if !unchangedWhile(file, asKept) || !leadsTo(path, file) {
		discard(replaced)
		return errChanged
	}

	err = writeOver(file, original)
	switch {
	case err == nil && !hasContent(file, original):
		// Another program wrote into it too, and its version may be whole.
		return errChanged
	case err == nil && !leadsTo(path, file):
		// The file may still have another name.
		if restoreErr := writeOver(file, replaced); restoreErr != nil {
			log.Warnf("another name of %s has its original now, what was in it is kept in %s: %v", path, replaced, restoreErr)
		}
		return errChanged
	case err == nil:
		o.Replaced = replaced
		return nil
	}
	if !asKept() {
		var restoreErr error
		if !unchangedWhile(file, func() bool { return isHalfWritten(file, original, replaced) }) {
			var theirs string
			var inUse *os.File
			if theirs, inUse, restoreErr = copyOpen(path, file); restoreErr == nil {
				defer inUse.Close()
				log.Infof("another program may have written to %s too, what was in it then is kept in %s", path, theirs)
				if !unchangedWhile(file, func() bool { return hasContent(file, theirs) }) {
					return errChanged
				}
			}
		}
		if restoreErr == nil {
			restoreErr = writeOver(file, replaced)
		}
		if restoreErr != nil {
			log.Warnf("%s is damaged: %v", path, restoreErr)
			var damaged *Error
			errors.As(diskError(err), &damaged)
			damaged.Kept = original
			return damaged
		}
	}
	st.stillTheirs(path, replaced, identity)
	discard(replaced)
	return diskError(err)
}

// stillTheirs tells the open documents that only the time of their file is new.
func (st *Store) stillTheirs(path, content, before string) {
	for _, s := range st.all() {
		s.putBack(path, content, before)
	}
}

func copyOpen(path string, file *os.File) (backup string, inUse *os.File, err error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", nil, err
	}
	return keepCopy(path, file)
}

// unchangedWhile looks at the time too, for what is written into a part that compare has read already.
func unchangedWhile(file *os.File, compare func() bool) bool {
	before, err := file.Stat()
	if err != nil || !compare() {
		return false
	}
	after, err := file.Stat()
	return err == nil && atomicfile.Identity(after) == atomicfile.Identity(before)
}

func leadsTo(path string, file *os.File) bool {
	there, err := os.Stat(path)
	if err != nil {
		return false
	}
	own, err := file.Stat()
	return err == nil && os.SameFile(there, own)
}

func hasContent(file *os.File, of string) bool {
	content, err := os.Open(of)
	if err != nil {
		return false
	}
	defer content.Close()
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return false
	}
	return sameBytes(file, content)
}

// isHalfWritten says that nothing in the file is from another program: it begins like the original and goes on like what
// that was replacing.
func isHalfWritten(file *os.File, original, replaced string) bool {
	head, err := os.Open(original)
	if err != nil {
		return false
	}
	defer head.Close()
	tail, err := os.Open(replaced)
	if err != nil {
		return false
	}
	defer tail.Close()
	info, err := file.Stat()
	if err != nil {
		return false
	}
	at := commonLength(io.NewSectionReader(file, 0, info.Size()), head)
	if at == info.Size() {
		return true
	}
	if _, err := tail.Seek(at, io.SeekStart); err != nil {
		return false
	}
	return sameBytes(io.NewSectionReader(file, at, info.Size()-at), tail)
}

func commonLength(a, b io.Reader) (length int64) {
	left, right := bufio.NewReaderSize(a, 256<<10), bufio.NewReaderSize(b, 256<<10)
	for {
		x, errA := left.ReadByte()
		y, errB := right.ReadByte()
		if errA != nil || errB != nil || x != y {
			return length
		}
		length++
	}
}

// writeOver leaves the file open. It closes a second descriptor, because some drives only store a file then.
func writeOver(file *os.File, from string) error {
	content, err := os.Open(from)
	if err != nil {
		return err
	}
	defer content.Close()
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	second, err := unix.FcntlInt(file.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return err
	}
	return copyInto(os.NewFile(uintptr(second), file.Name()), content)
}

func reserve(file *os.File, content string) error {
	info, err := os.Stat(content)
	if err != nil || info.Size() == 0 {
		return err
	}
	for {
		err := fallocate(int(file.Fd()), unix.FALLOC_FL_KEEP_SIZE, 0, info.Size())
		switch {
		case errors.Is(err, unix.EINTR):
			continue
		case errors.Is(err, unix.EOPNOTSUPP), errors.Is(err, unix.ENOSYS):
			return nil
		}
		return err
	}
}

// CheckKept refuses every path but that of a kept original.
func CheckKept(path string) error {
	folder := filepath.Join(backupFolder(), filepath.Base(filepath.Dir(path)))
	if path == filepath.Join(folder, filepath.Base(path)) {
		if info, err := os.Lstat(folder); err == nil && info.IsDir() {
			if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
				return nil
			}
		}
	}
	return newError(CodeNotFound, "%q is no kept original", path)
}
