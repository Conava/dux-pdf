package session

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/recovery"
)

var (
	ownFolder = regexp.MustCompile(`^[0-9]{1,10}$`)
	// what versions left that had no folder for each copy
	ownFile = regexp.MustCompile(`^\.inplace-[0-9]{1,10}\.orig$`)
)

// removeOld deletes what is left in the backup folder of a copy that the user has known of for long enough. In doubt it
// stays: whatever has a note, is in use, was changed or isn't ours.
func removeOld(ctx context.Context, name string) {
	// Without following links, also when one takes the place of a folder meanwhile.
	if info, err := os.Lstat(backupFolder()); err != nil || !info.IsDir() {
		return
	}
	all, err := os.OpenRoot(backupFolder())
	if err != nil {
		return
	}
	defer all.Close()
	info, err := all.Lstat(name)
	if err != nil {
		return
	}
	switch {
	case ownFile.MatchString(name) && isOurs(info, 0o600):
		if !startsOver(filepath.Join(backupFolder(), name), info) && isOld(info.ModTime()) {
			remove(all, name)
		}
	case ownFolder.MatchString(name) && isOurs(info, fs.ModeDir|0o700):
		// Whatever happens in a folder gives it a new time.
		// A time ahead is from a clock that was wrong.
		if age := time.Since(info.ModTime()); age > 24*time.Hour || age < -24*time.Hour {
			removeOldFolder(ctx, all, name)
		}
	}
}

func isOld(since time.Time) bool { return time.Since(since) > recovery.KeptAge }

func startsOver(path string, info os.FileInfo) bool {
	return recovery.StartsOver(path, info.ModTime(), time.Now())
}

func isOurs(info os.FileInfo, mode os.FileMode) bool {
	owner, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(owner.Uid) == os.Geteuid() && info.Mode() == mode
}

func removeOldFolder(ctx context.Context, all *os.Root, name string) {
	folder, err := all.OpenRoot(name)
	if err != nil {
		return
	}
	defer folder.Close()
	list, err := folder.Open(".")
	if err != nil {
		return
	}
	defer list.Close()
	if lockFile(int(list.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		return
	}
	info, err := list.Stat()
	if err != nil {
		return
	}
	entries, err := list.ReadDir(-1)
	if err != nil {
		return
	}
	var backup, mark os.FileInfo
	untoldOne := false
	for _, entry := range entries {
		file, err := folder.Lstat(entry.Name())
		switch {
		case err != nil || !isOurs(file, 0o600):
			return
		case entry.Name() == toTell+".new":
		case entry.Name() == neverTold:
			untoldOne = true
		case entry.Name() == told:
			mark = file
		case entry.Name()[0] != '.' && backup == nil:
			backup = file
		default:
			return
		}
	}
	if backup != nil && (untoldOne || !isDue(ctx, filepath.Join(backupFolder(), name), info, backup, mark)) || ctx.Err() != nil {
		return
	}
	// The mark goes last, so that the copy never looks like one without.
	if backup != nil && !remove(folder, backup.Name()) {
		return
	}
	for _, note := range []string{toTell + ".new", told, neverTold} {
		_ = folder.Remove(note)
	}
	remove(all, name)
}

func remove(from *os.Root, name string) bool {
	err := from.Remove(name)
	if err != nil {
		log.Warnf("an old copy of a file can't be deleted: %v", err)
	}
	return err == nil
}

// isDue takes a copy without any mark for one of an older version, which the user knows of since the note about it was
// deleted.
func isDue(ctx context.Context, path string, folder, backup, mark os.FileInfo) bool {
	kept := filepath.Join(path, backup.Name())
	if mark == nil {
		// Both, so that neither is left with a time that can't be believed.
		folderAnew, backupAnew := startsOver(path, folder), startsOver(kept, backup)
		return !folderAnew && !backupAnew && isOld(folder.ModTime()) && isOld(backup.ModTime())
	}
	// A time ahead of the clock is no sign that somebody changed the copy, so both count from now.
	if now := time.Now(); backup.ModTime().After(now) {
		for _, file := range []string{kept, toldPath(path)} {
			if err := os.Chtimes(file, now, now); err != nil {
				log.Warnf("an old copy of a file stays: %v", err)
			}
		}
		return false
	}
	if backup.ModTime().After(mark.ModTime()) || startsOver(toldPath(path), mark) || !isOld(mark.ModTime()) {
		return false
	}
	file, err := os.OpenFile(toldPath(path), os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	// A window may still show the message.
	n := parseNote(path, file)
	if n == nil || copyName(n.path) != backup.Name() || lockFile(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		return false
	}
	// The user may have put a link to the copy in the place of the file.
	if awaitDrive(ctx, n.path) != nil {
		return false
	}
	there, err := os.Stat(n.path)
	return err != nil || !os.SameFile(there, backup)
}
