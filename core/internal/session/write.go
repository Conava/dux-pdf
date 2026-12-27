package session

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/atomicfile"
	"github.com/duxlabs-dev/dux-go/log"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/appname"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/filelock"
)

// Tests replace these.
var (
	identityOf = atomicfile.Stat // tells files and their contents apart
	statFile   = os.Stat
	syncFile   = (*os.File).Sync
	patience   = func() time.Duration { return filelock.Patience } // with another window that saves the same file
	renameNew  = unix.Renameat2
	linkNew    = os.Link
	lockFile   = unix.Flock
	closeFile  = (*os.File).Close
	fallocate  = unix.Fallocate

	saveInPlace = atomicfile.Save
)

type onDisk int

const (
	same onDisk = iota
	differs
	missing
)

// A slow drive sets the time of a file late, so one that only looks changed is compared by what it holds. Then the
// document takes its new identity. A file that can't be read counts as changed. An error means that the file can't be
// looked at, or that ctx has ended.
func (s *Session) changedOnDisk(ctx context.Context, snap Snapshot) (onDisk, error) {
	identity, err := identityOf(snap.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return missing, nil
	case err != nil:
		return same, diskError(err)
	case identity == snap.Identity:
		return same, nil
	}
	now, ok := s.stillHolds(ctx, snap.Path)
	if err := ctx.Err(); err != nil {
		return same, err
	}
	if !ok {
		return differs, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == snap.Path && s.identity == snap.Identity {
		s.identity = now
	}
	return same, nil
}

// stillHolds compares the file with what the document knows of it, and gives the identity it had all the while.
func (s *Session) stillHolds(ctx context.Context, path string) (identity string, ok bool) {
	known, ok := s.knownContent(ctx)
	if !ok {
		return "", false
	}
	// Some drives report the old time until the file is read.
	for range 2 {
		before, err := identityOf(path)
		if err != nil || !hasChecksum(ctx, path, known) {
			return "", false
		}
		if after, err := identityOf(path); err == nil && after == before {
			return before, true
		}
	}
	return "", false
}

// knownContent is what the file held when the document read or wrote it.
func (s *Session) knownContent(ctx context.Context) (engine.Checksum, bool) {
	s.mu.Lock()
	known, opened := s.onFile, s.sources[s.base]
	s.mu.Unlock()
	if known != nil {
		return *known, true
	}
	if opened == nil {
		return engine.Checksum{}, false
	}
	sum, err := opened.file.Checksum(ctx)
	if err != nil {
		return engine.Checksum{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.onFile == nil {
		s.onFile = &sum
	}
	return *s.onFile, true
}

func hasChecksum(ctx context.Context, path string, want engine.Checksum) bool {
	file, info, err := openRegular(path)
	if err != nil {
		return false
	}
	defer file.Close()
	if info.Size() != want.Size {
		return false
	}
	// The file may grow while it is read.
	sum, err := engine.ChecksumOf(ctx, io.LimitReader(file, want.Size+1))
	return err == nil && sum == want
}

func (s *Session) unchanged(ctx context.Context, snap Snapshot) error {
	current, err := s.changedOnDisk(ctx, snap)
	if err == nil && current == differs {
		return errChanged
	}
	return err
}

func always() error { return nil }

// allowed is asked at the last moment before an existing file changes. A new file gets the mode of original. The app
// doesn't end meanwhile.
func (s *Session) write(path string, data []byte, original string, allowed func() error) (identity string, err error) {
	s.store.running.Add(1)
	defer s.store.running.Done()
	base := s.Snapshot().Identity
	err = whileLocked(path, func(alone bool) (err error) {
		if identity, err = s.writeLocked(path, data, original, allowed); err == nil {
			if !alone {
				base = "" // the note about it may be that of another window that is saving it
			}
			s.mended(path, base)
		}
		return err
	})
	return identity, err
}

// Two windows must not both pass the last look at a file before either of them writes.
func whileLocked(path string, write func(alone bool) error) error {
	err := filelock.Do(lockName(path), patience(), func() error { return write(true) })
	switch {
	case errors.Is(err, filelock.ErrBusy):
		return newError(CodeChanged, "another window is saving the file")
	case errors.Is(err, filelock.ErrUnavailable):
		log.Warnf("%s is written without a lock: %v", path, err)
		return write(false)
	}
	return err
}

// damage is what a failed save left.
type damage struct {
	file     place  // since then
	backup   string // of what that save was replacing
	original string // of what was there before the first of several failed saves
}

// mended is for a file that has all of the document again. The session that damaged it knows that. Another one may have
// read the damaged file. It hasn't if its document comes from the same version as the one whose saving was cut off.
func (s *Session) mended(path, base string) {
	file, _ := placeOf(path)
	s.mu.Lock()
	var own []damage
	s.damaged = slices.DeleteFunc(s.damaged, func(d damage) bool {
		ended := file.same(d.file)
		if ended {
			own = append(own, d)
		}
		return ended
	})
	s.mu.Unlock()
	for _, d := range slices.Backward(own) {
		markTold(d.backup)
	}

	others := notesAbout(file)
	// If one of them stays, all do: a later copy alone would pass for the original.
	if base == "" || !s.readOnce() || slices.ContainsFunc(others, func(n *note) bool { return n.base != base }) {
		return
	}
	for _, n := range slices.Backward(others) {
		markTold(n.kept())
	}
}

// readOnce says that the document has only what was in its file when it was opened. A large file is read while it is
// open, and an inserted one may be the damaged file.
func (s *Session) readOnce() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := s.sources[s.base]
	if src == nil || len(s.sources) > 1 {
		return false
	}
	_, onDisk := src.file.ReaderAt().(*os.File)
	return !onDisk
}

// lockName is the same for every name of a file. One with hard links keeps its inode when it is saved, any other gets a
// new one each time.
func lockName(path string) string {
	if target, err := atomicfile.Resolve(path); err == nil {
		path = target
	}
	if info, err := os.Stat(path); err == nil {
		if file, ok := info.Sys().(*syscall.Stat_t); ok && file.Nlink > 1 {
			return fmt.Sprintf("save-%d-%d", file.Dev, file.Ino)
		}
	}
	return fmt.Sprintf("save-%x", sha256.Sum256([]byte(path)))
}

func (s *Session) writeLocked(path string, data []byte, original string, allowed func() error) (string, error) {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return s.replace(path, data, modeOf(original), nil, allowed)
	case err != nil:
		return "", diskError(err)
	case !info.Mode().IsRegular():
		// Opening a pipe would wait for somebody to read from it.
		return "", newError(CodeInvalid, "%s is not a regular file", path)
	case !atomicfile.Writable(path):
		// Its folder may still allow a new file in its place, but the user protected it.
		return "", newError(CodeAccess, "%s is write-protected", path)
	case replaceable(path, info):
		return s.replace(path, data, 0o600, info, allowed)
	}
	if err := s.store.protectSources(info); err != nil {
		return "", err
	}
	return s.overwrite(path, data, allowed)
}

// atomicfile.Save can keep a copy too, but without a note that says which file it belongs to after a crash.
func (s *Session) overwrite(path string, data []byte, allowed func() error) (string, error) {
	backup, inUse, err := copyAside(path)
	if err != nil {
		return "", diskError(err)
	}
	defer inUse.Close()
	note, err := writeNote(backup, path, s.Snapshot().Identity)
	if err != nil {
		log.Warnf("%s is saved without a note about its copy: %v", s.ID, err)
	} else {
		defer note.Close()
	}
	before, err := identityOf(path)
	if err = diskError(err); err == nil {
		err = allowed()
	}
	if err != nil {
		discard(backup)
		return "", err
	}
	identity, err := saveInPlace(path, data, atomicfile.Options{})
	if err != nil {
		if restoreErr := restore(path, backup); restoreErr != nil {
			var damaged *Error
			// The note stays until the file is mended: the app may end before the user has read this.
			original := s.damagedBy(path, backup, before)
			errors.As(diskError(fmt.Errorf("%w (the original is kept in %s)", err, original)), &damaged)
			damaged.Kept = original
			return "", damaged
		}
		s.putBack(path, backup, before)
	}
	discard(backup)
	s.store.running.Go(func() { removeLeftovers(directory(path)) })
	return identity, diskError(err)
}

// damagedBy gives the original. After a failed save before this one, backup only has what that one left.
func (s *Session) damagedBy(path, backup, before string) (original string) {
	file, _ := placeOf(path)
	s.mu.Lock()
	defer s.mu.Unlock()
	original = backup
	for _, d := range s.damaged {
		if d.file.identity == before {
			original = d.original
		}
	}
	s.damaged = append(s.damaged, damage{file, backup, original})
	return original
}

// Even an attempt that a full disk stops at once changes the file's time, and the next save must not take that for a
// change by another program. A real one shows in the content.
func (s *Session) putBack(path, backup, before string) {
	if s.Snapshot().Identity != before {
		return
	}
	// Some drives report the old time until the file is read.
	for range 2 {
		now, err := identityOf(path)
		if err != nil || !unharmed(path, backup) {
			return
		}
		if after, err := identityOf(path); err != nil || after != now {
			continue
		}
		s.mu.Lock()
		if s.identity == before {
			s.identity = now
		}
		s.mu.Unlock()
		return
	}
}

func copyAside(path string) (backup string, inUse *os.File, err error) {
	file, err := os.Open(path)
	if err != nil {
		return "", nil, err
	}
	defer file.Close()
	return keepCopy(path, file)
}

// No other window deletes the copy until inUse is closed.
func keepCopy(path string, content io.Reader) (backup string, inUse *os.File, err error) {
	if err := os.MkdirAll(backupFolder(), 0o700); err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp(backupFolder(), "")
	if err != nil {
		return "", nil, err
	}
	// Until it is locked, its age protects it.
	if inUse, err = os.Open(dir); err != nil {
		_ = os.Remove(dir)
		return "", nil, err
	}
	_ = lockFile(int(inUse.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	backup = filepath.Join(dir, copyName(path))
	file, err := markedCopy(backup)
	if err == nil {
		err = copyInto(file, content)
	}
	if err != nil {
		discard(backup)
		_ = inUse.Close()
		return "", nil, err
	}
	return backup, inUse, nil
}

func restore(path, backup string) error {
	if unharmed(path, backup) {
		return nil
	}
	content, err := os.Open(backup)
	if err != nil {
		return err
	}
	defer content.Close()
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	return copyInto(file, content)
}

func unharmed(path, backup string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	original, err := os.Open(backup)
	if err != nil {
		return false
	}
	defer original.Close()
	return sameBytes(file, original)
}

// copyInto closes the file.
func copyInto(file *os.File, content io.Reader) error {
	size, err := io.Copy(file, content)
	if err == nil {
		err = file.Truncate(size)
	}
	if err == nil {
		err = syncFile(file)
	}
	return errors.Join(err, closeFile(file))
}

// The user's mask still applies. A document isn't executable.
func modeOf(original string) os.FileMode {
	info, err := os.Stat(original)
	if err != nil {
		return 0o666
	}
	return info.Mode().Perm()&^0o111 | 0o600
}

// Where a new file in its place would break a hard link or change the owner, the file is written in place.
func replaceable(path string, info os.FileInfo) bool {
	owner, ok := info.Sys().(*syscall.Stat_t)
	return ok && owner.Nlink == 1 && int(owner.Uid) == os.Geteuid() && atomicfile.Writable(directory(path))
}

// A link's own folder doesn't count, only that of the file.
func directory(path string) string {
	if target, err := atomicfile.Resolve(path); err == nil {
		path = target
	}
	return filepath.Dir(path)
}

// dux-go's atomicfile.Save does the same, but it can't ask allowed between writing the file, which takes a while, and
// moving it. It also names the new file after the old one, which fails for a long name.
func (s *Session) replace(path string, data []byte, mode os.FileMode, original os.FileInfo, allowed func() error) (string, error) {
	target, err := atomicfile.Resolve(path)
	if err != nil {
		return "", diskError(err)
	}
	dir := filepath.Dir(target)
	file, err := createLocked(dir, mode)
	if err != nil {
		return "", diskError(err)
	}
	// The lock has to last until the file is in its place, but some drives only store the file when it is closed, and
	// report then that they couldn't.
	lock, lockErr := unix.FcntlInt(file.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	written, err := fill(file, data, target, original)
	if closeErr := closeFile(file); err == nil {
		err = closeErr
	}
	if err = diskError(err); err == nil {
		err = allowed()
	}
	if err == nil {
		err = move(file.Name(), target, original == nil)
	}
	if lockErr == nil {
		_ = unix.Close(lock)
	}
	if err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}

	// The file is saved. Whatever fails from here on doesn't change that.
	identity, own := atomicfile.Identity(written), ""
	if own, err = identityOf(target); err != nil {
		log.Warnf("%s is saved, but can't be looked at: %v", s.ID, err)
	} else if identityPart(own, sizePart) == identityPart(identity, sizePart) {
		// Some network drives set the time only when the file is closed. Any other difference means that the file is
		// somebody else's by now.
		identity = own
	}
	if err := syncDirectory(dir); err != nil {
		log.Warnf("%s is saved, but its folder can't be synced: %v", s.ID, err)
	}
	s.store.running.Go(func() { removeLeftovers(dir) })
	return identity, nil
}

// A new file doesn't replace what appeared there meanwhile. Only where the file system has neither this rename nor hard
// links, it can at the last moment.
func move(from, to string, isNew bool) error {
	if !isNew {
		return diskError(os.Rename(from, to))
	}
	err := renameNew(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	switch {
	case errors.Is(err, unix.EEXIST):
		return errChanged
	case errors.Is(err, unix.EINVAL), errors.Is(err, unix.ENOSYS), errors.Is(err, unix.ENOTSUP):
		switch err = linkNew(from, to); {
		case errors.Is(err, fs.ErrExist):
			return errChanged
		case err == nil:
			_ = os.Remove(from)
		default:
			if _, err := os.Lstat(to); err == nil {
				return errChanged
			}
			err = os.Rename(from, to)
		}
	}
	return diskError(err)
}

// removeLeftovers of another window leaves the file alone until it is closed.
func createLocked(dir string, mode os.FileMode) (*os.File, error) {
	for range 3 {
		name := fmt.Sprintf(".%s-%016x.tmp", appname.Name, rand.Uint64())
		file, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return nil, err
		}
		// Where files can't be locked, nobody deletes them either. Before the lock somebody may have, if the clock of
		// the drive is wrong.
		if !errors.Is(lockFile(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB), unix.EWOULDBLOCK) {
			if _, err := os.Lstat(file.Name()); err == nil {
				return file, nil
			}
		}
		_ = file.Close()
		_ = os.Remove(file.Name())
	}
	return nil, errors.New("another program deletes the new file")
}

func fill(file *os.File, data []byte, target string, original os.FileInfo) (os.FileInfo, error) {
	if _, err := file.Write(data); err != nil {
		return nil, err
	}
	if original != nil {
		if owner, ok := original.Sys().(*syscall.Stat_t); ok {
			_ = file.Chown(int(owner.Uid), int(owner.Gid))
		}
		if err := file.Chmod(original.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)); err != nil {
			return nil, err
		}
		// The access list goes after the mode, which would change its mask.
		copyAttributes(file, target)
	}
	if err := syncFile(file); err != nil {
		return nil, err
	}
	return file.Stat()
}

// A file system without extended attributes, or a label we may not set, is no reason to fail.
func copyAttributes(file *os.File, from string) {
	const most = 64 << 10 // Linux allows no longer value or list of names
	names, value := atomicfile.KeptXattrs(), make([]byte, most)
	if size, err := unix.Llistxattr(from, value); err == nil {
		for name := range strings.SplitSeq(string(value[:size]), "\x00") {
			if strings.HasPrefix(name, "user.") {
				names = append(names, name)
			}
		}
	}
	for _, name := range names {
		if size, err := unix.Lgetxattr(from, name, value); err == nil {
			_ = unix.Fsetxattr(int(file.Fd()), name, value[:size], 0)
		}
	}
}

// syncDirectory makes a rename last. Some file systems can't, and a folder may forbid reading it.
func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err == nil {
		defer directory.Close()
		err = syncFile(directory)
	}
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTSUP) {
		return nil
	}
	return err
}

var temporary = regexp.MustCompile(`^\.` + appname.Name + `-[0-9a-f]{16}\.tmp$`)

// A file that is young or locked may belong to a save that still runs. A second name means that the file is saved and only
// this name is left over. It would have all later saves write in place.
func removeLeftovers(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !temporary.MatchString(entry.Name()) || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		file, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(file.Uid) != os.Geteuid() {
			continue
		}
		if file.Nlink > 1 || time.Since(info.ModTime()) >= 24*time.Hour {
			removeUnused(filepath.Join(dir, entry.Name()))
		}
	}
}

func removeUnused(path string) {
	file, err := os.OpenFile(path, os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return
	}
	defer file.Close()
	if lockFile(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil {
		_ = os.Remove(path)
	}
}

// An open document may still read its pages from the file.
func (st *Store) protectSources(info os.FileInfo) error {
	for _, s := range st.all() {
		if s.reads(info) {
			return newError(CodeAccess, "a file this large can only be written to another place here")
		}
	}
	return nil
}

func (s *Session) reads(info os.FileInfo) bool {
	s.mu.Lock()
	sources := make([]*engine.Source, 0, len(s.sources))
	for _, src := range s.sources {
		sources = append(sources, src.file)
	}
	s.mu.Unlock()
	for _, file := range sources {
		if file.ReadsFrom(info) {
			return true
		}
	}
	return false
}

func diskError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT), errors.Is(err, syscall.EFBIG):
		return newError(CodeSpace, "%v", err)
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
		return newError(CodeAccess, "%v", err)
	}
	return newError(CodeIO, "%v", err)
}
