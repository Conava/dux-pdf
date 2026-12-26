package session

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/duxlabs-dev/dux-go/paths"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/appname"
)

// answerLimit is how long a drive may take to say what became of a file. It is a variable for the tests.
var answerLimit = 10 * time.Second

func backupFolder() string { return filepath.Join(paths.XDGStateHome(), appname.Name, "backup") }

func notePath(folder string) string { return filepath.Join(folder, ".path") }

// copyName is never that of the note, and one that file managers show and an answer can have.
func copyName(path string) string {
	name := strings.ToValidUTF8(filepath.Base(path), "_")
	if name[0] == '.' {
		name = "_" + name[1:]
	}
	const longest = 143 // bytes, which is what eCryptfs allows
	if len(name) > longest {
		ending := filepath.Ext(name)
		if len(ending) > 10 {
			ending = ""
		}
		name = strings.ToValidUTF8(name[:longest-len(ending)], "") + ending
	}
	return name
}

// writeNote puts the path of a file next to its copy. The note stays locked until it is closed, which tells a save that
// runs from one that was cut off. It gets its name last, so nobody finds it without the lock or the path.
func writeNote(backup, path string) (*os.File, error) {
	folder := filepath.Dir(backup)
	unfinished := notePath(folder) + ".new"
	note, err := os.OpenFile(unfinished, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	// Where files can't be locked, lockNote can't lock it either and leaves it alone.
	_ = lockFile(int(note.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if _, err = note.WriteString(path); err == nil {
		err = syncFile(note)
	}
	if err == nil {
		err = os.Rename(unfinished, notePath(folder))
	}
	if err != nil {
		_ = os.Remove(unfinished)
		_ = note.Close()
		return nil, err
	}
	syncBackup(folder)
	return note, nil
}

func syncBackup(folder string) {
	for _, folder := range []string{folder, backupFolder()} {
		if err := syncDirectory(folder); err != nil {
			log.Warnf("the folder of a backup can't be synced: %v", err)
		}
	}
}

// Original is the copy of a file from before a crash cut its saving off. No other window finds it until Told or Release.
type Original struct {
	ID   string
	Path string // of the file, which may be damaged. What isn't UTF-8 in it is replaced.
	Kept string // where the copy is

	file string // Path as it is on disk
	note *os.File
}

// FindOriginals looks for what crashes left, all at once, so that a drive that doesn't answer holds up only its own
// file. A copy without a note is left alone, because nobody knows its file. It returns when all have been looked at or
// ctx ends.
func FindOriginals(ctx context.Context, found func(*Original)) {
	entries, _ := os.ReadDir(backupFolder())
	var looking sync.WaitGroup
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		looking.Go(func() {
			if original := findOriginal(ctx, filepath.Join(backupFolder(), entry.Name())); original != nil {
				found(original)
			}
		})
	}
	looking.Wait()
}

func findOriginal(ctx context.Context, folder string) *Original {
	note := lockNote(notePath(folder))
	if note == nil {
		removeEmpty(folder)
		return nil
	}
	original := &Original{ID: filepath.Base(folder), note: note}
	if !original.look(ctx, folder) {
		original.Release()
		return nil
	}
	return original
}

// removeEmpty is for a copy that was moved away. A young folder may belong to a save that is about to begin.
func removeEmpty(folder string) {
	if info, err := os.Lstat(folder); err == nil && info.IsDir() && time.Since(info.ModTime()) > 24*time.Hour {
		_ = os.Remove(folder)
	}
}

// lockNote gives nothing for the note of a save that runs, or that another window has.
func lockNote(name string) *os.File {
	note, err := os.OpenFile(name, os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	if lockFile(int(note.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil {
		// Whoever had the lock may have finished just before. Reading from a pipe would never end.
		if info, err := os.Lstat(name); err == nil && info.Mode().IsRegular() {
			return note
		}
	}
	_ = note.Close()
	return nil
}

// look says whether there is something to tell.
func (o *Original) look(ctx context.Context, folder string) bool {
	const longest = 64 << 10
	path, err := io.ReadAll(io.LimitReader(o.note, longest))
	if err != nil || len(path) == 0 {
		return false
	}
	o.file = string(path)
	o.Path, o.Kept = strings.ToValidUTF8(string(path), "\ufffd"), filepath.Join(folder, copyName(string(path)))
	if _, err := os.Lstat(o.Kept); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			discard(o.Kept)
		}
		return false
	}
	switch compare(ctx, string(path), o.Kept) {
	case oneFile:
		return false
	case sameContent:
		discard(o.Kept)
		return false
	}
	return ctx.Err() == nil
}

type likeness int

const (
	otherContent likeness = iota // also when nobody can tell
	sameContent
	oneFile // under two names
)

// compare doesn't wait for a drive that hangs. Its goroutine does.
func compare(ctx context.Context, path, backup string) likeness {
	answer, stat := make(chan likeness, 1), statFile
	go func() {
		file, err := stat(path)
		// Opening a pipe would wait for somebody to write to it.
		if err != nil || !file.Mode().IsRegular() {
			answer <- otherContent
			return
		}
		original, err := os.Stat(backup)
		switch {
		case err != nil:
			answer <- otherContent
		case os.SameFile(file, original):
			answer <- oneFile
		case file.Size() == original.Size() && unharmed(path, backup):
			answer <- sameContent
		default:
			answer <- otherContent
		}
	}()
	select {
	case result := <-answer:
		return result
	case <-time.After(answerLimit):
		log.Warnf("a file whose saving was cut off can't be looked at in time")
	case <-ctx.Done():
	}
	return otherContent
}

// Told is for when the user knows where the copy is. It isn't found again.
func (o *Original) Told() {
	dropNote(filepath.Dir(o.note.Name()))
	o.Release()
}

// Release leaves it for the next start.
func (o *Original) Release() { _ = o.note.Close() }

// dropNote keeps the copy. Without one, because it was moved back, the folder goes too.
func dropNote(folder string) {
	if err := os.Remove(notePath(folder)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warnf("a kept original will be told again: %v", err)
	}
	_ = os.Remove(folder)
}

// discard deletes the copy first: a note without one tells nothing.
func discard(backup string) {
	folder := filepath.Dir(backup)
	for _, path := range []string{backup, notePath(folder), folder} {
		_ = os.Remove(path)
	}
}
