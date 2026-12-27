package session

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/duxlabs-dev/dux-go/paths"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/appname"
	"github.com/Conava/dux-pdf/core/internal/filelock"
)

// The names of a note, before and after the user knows of the copy next to it.
const (
	toTell = ".path"
	told   = ".told"
)

// neverTold marks a copy from when it is made until it has its note or the user knows of it. Age never deletes one with
// this mark. Copies of older versions have none.
const neverTold = ".untold"

// answerLimit is after what time a drive counts as one that doesn't answer. It is a variable for the tests.
var answerLimit = 10 * time.Second

func backupFolder() string { return filepath.Join(paths.XDGStateHome(), appname.Name, "backup") }

func notePath(folder string) string { return filepath.Join(folder, toTell) }

func toldPath(folder string) string { return filepath.Join(folder, told) }

func neverToldPath(folder string) string { return filepath.Join(folder, neverTold) }

// markedCopy marks the folder before there is anything in it to lose.
func markedCopy(backup string) (*os.File, error) {
	if err := os.WriteFile(neverToldPath(filepath.Dir(backup)), nil, 0o600); err != nil {
		return nil, err
	}
	return os.OpenFile(backup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
}

// copyName is never that of a note, and one that file managers show and an answer can have.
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

// note says which file a copy is of. It is there until the user knows of the copy.
type note struct {
	folder string
	place         // of the file when the copy was made, with only the inode for its identity
	base   string // the identity of the version that the saved document came from
	at     time.Time
	lock   *os.File // nil when somebody else has it
}

func (n *note) kept() string { return filepath.Join(n.folder, copyName(n.path)) }

func (n *note) release() {
	if n.lock != nil {
		_ = n.lock.Close()
	}
}

// Notes of older versions have only the path.
func (n *note) text() string {
	return strings.Join([]string{n.path, n.target, n.identity, n.base}, "\x00")
}

func parseNote(folder string, file *os.File) *note {
	const longest = 64 << 10
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil // reading from a pipe would never end
	}
	text, err := io.ReadAll(io.LimitReader(file, longest))
	if err != nil || len(text) == 0 {
		return nil
	}
	fields := append(strings.Split(string(text), "\x00"), "", "", "")
	n := &note{folder: folder, base: fields[3], at: info.ModTime()}
	n.place = place{path: fields[0], target: fields[1], identity: fields[2], linked: fields[2] != ""}
	return n
}

// notesAbout has the untold ones about a file, the oldest first. It doesn't touch the drives of other files.
func notesAbout(file place) (notes []*note) {
	entries, _ := os.ReadDir(backupFolder())
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		folder := filepath.Join(backupFolder(), entry.Name())
		text, err := os.OpenFile(notePath(folder), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err != nil {
			continue
		}
		if n := parseNote(folder, text); n != nil && file.same(n.place) {
			notes = append(notes, n)
		}
		_ = text.Close()
	}
	slices.SortStableFunc(notes, func(a, b *note) int { return a.at.Compare(b.at) })
	return notes
}

// writeNote puts a note next to a copy. It stays locked until it is closed, which tells a save that runs from one that
// was cut off. It gets its name last, so nobody finds it without the lock or the path.
func writeNote(backup, path, base string) (*os.File, error) {
	folder := filepath.Dir(backup)
	unfinished := notePath(folder) + ".new"
	file, err := os.OpenFile(unfinished, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	// Where files can't be locked, takeNote can't lock it either and leaves it alone.
	_ = lockFile(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	of, _ := placeOf(path)
	n := note{place: of, base: base}
	n.path, n.identity = path, identityPart(of.identity, inodePart)
	if _, err = file.WriteString(n.text()); err == nil {
		followEarlier(unfinished, of)
		err = syncFile(file)
	}
	if err == nil {
		err = os.Rename(unfinished, notePath(folder))
	}
	if err != nil {
		_ = os.Remove(unfinished)
		_ = file.Close()
		return nil, err
	}
	syncBackup(folder)
	_ = os.Remove(neverToldPath(folder))
	return file, nil
}

// followEarlier keeps the notes about a file in order when the clock was put back in between.
func followEarlier(name string, of place) {
	earlier := notesAbout(of)
	if len(earlier) == 0 {
		return
	}
	last := earlier[len(earlier)-1].at
	if info, err := os.Stat(name); err == nil && !info.ModTime().After(last) {
		_ = os.Chtimes(name, time.Time{}, last.Add(time.Second))
	}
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
	Path string // of the file, which may be damaged
	Kept string // where the copy is

	// Later has the copies from saves that were cut off after that one. What they were made of may have been damaged
	// already, or be a version that another program wrote.
	Later []string

	// where Restore put what was in the file, empty when it kept nothing
	Replaced string

	notes []*note // of Kept and then Later
}

// FindOriginals looks for what crashes left, one for each file and all at once, so that a drive that doesn't answer
// holds up only its own file. It also deletes the copies that the user has known of for long enough. It returns when
// all have been looked at or ctx ends.
func FindOriginals(ctx context.Context, found func(*Original)) {
	entries, _ := os.ReadDir(backupFolder())
	var looking sync.WaitGroup
	defer looking.Wait()
	var notes []*note
	var others []string
	take := func() error {
		for _, entry := range entries {
			if entry.IsDir() {
				if n := takeNote(filepath.Join(backupFolder(), entry.Name())); n != nil {
					notes = append(notes, n)
					continue
				}
			}
			others = append(others, entry.Name())
		}
		return nil
	}
	// Two windows that start together must not each get one of two notes about the same file.
	if err := filelock.Do("originals", patience(), take); err != nil {
		_ = take()
	}
	for _, name := range others {
		looking.Go(func() { removeOld(ctx, name) })
	}
	for _, group := range byFile(notes) {
		looking.Go(func() {
			if original := untold(ctx, group); original != nil {
				found(original)
			}
		})
	}
}

// takeNote has no lock for the note of a save that runs, or that another window has.
func takeNote(folder string) *note {
	name := notePath(folder)
	file, err := os.OpenFile(name, os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	n := parseNote(folder, file)
	err = lockFile(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if n != nil && err == nil {
		// Whoever had the lock may have finished just before.
		if _, err := os.Lstat(name); err == nil {
			n.lock = file
			return n
		}
	}
	_ = file.Close()
	if n != nil && errors.Is(err, unix.EWOULDBLOCK) {
		return n
	}
	return nil
}

// byFile puts the notes about the same file together, the oldest first.
func byFile(notes []*note) (groups [][]*note) {
	slices.SortStableFunc(notes, func(a, b *note) int { return a.at.Compare(b.at) })
	for _, n := range notes {
		i := slices.IndexFunc(groups, func(group []*note) bool {
			return slices.ContainsFunc(group, func(other *note) bool { return n.same(other.place) })
		})
		if i < 0 {
			groups = append(groups, []*note{n})
		} else {
			groups[i] = append(groups[i], n)
		}
	}
	return groups
}

// untold gives nothing when there is nothing to tell. The oldest copy is the original: only that one is surely from
// before any save that was cut off.
func untold(ctx context.Context, notes []*note) *Original {
	var first *note
	var kept []*note
	drop := func(n *note, useless bool) {
		if useless {
			discard(n.kept())
		}
		n.release()
	}
	// While a save of the file runs, or another window has a message about it, the rest waits for the next start.
	if slices.ContainsFunc(notes, func(n *note) bool { return n.lock == nil }) {
		for _, n := range notes {
			n.release()
		}
		return nil
	}
	firstIsBack := false
	for _, n := range notes {
		info, err := os.Lstat(n.kept())
		if err != nil {
			drop(n, errors.Is(err, fs.ErrNotExist))
			continue
		}
		likeness := compare(ctx, n.path, n.kept())
		switch {
		case likeness == oneFile:
			drop(n, false)
		case first == nil:
			first, firstIsBack, kept = n, likeness == sameContent, append(kept, n)
		case likeness == sameContent, info.Size() == 0,
			slices.ContainsFunc(kept, func(other *note) bool { return unharmed(other.kept(), n.kept()) }):
			drop(n, true)
		default:
			kept = append(kept, n)
		}
	}
	if len(kept) == 1 && firstIsBack {
		drop(first, true)
		return nil
	}
	if first == nil {
		return nil
	}
	original := &Original{ID: filepath.Base(first.folder), Path: first.path, Kept: first.kept(), notes: kept}
	for _, n := range kept[1:] {
		original.Later = append(original.Later, n.kept())
	}
	if ctx.Err() != nil {
		original.Release()
		return nil
	}
	return original
}

type likeness int

const (
	otherContent likeness = iota // also when nobody can tell
	sameContent
	oneFile // under two names
)

// compare waits until the drive has answered or ctx ends: before that nobody knows whether the file is damaged.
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
	for late := time.After(answerLimit); ; {
		select {
		case result := <-answer:
			return result
		case <-late:
			log.Warnf("looking at a file whose saving was cut off takes long")
		case <-ctx.Done():
			return otherContent
		}
	}
}

// Told is for when the user knows where the copies are. They aren't found again.
func (o *Original) Told() {
	o.toldLater()
	markTold(o.Kept)
	o.Release()
}

// toldLater goes before anything happens to the original. After a crash in between, a later copy would pass for it.
func (o *Original) toldLater() {
	for _, kept := range slices.Backward(o.Later) {
		markTold(kept)
	}
}

// ToldReplaced is for when the user has heard of the copy in Replaced. Only then may its age delete it.
func (o *Original) ToldReplaced() {
	folder := filepath.Dir(o.Replaced)
	if err := os.WriteFile(toldPath(folder), []byte(o.Path), 0o600); err != nil {
		log.Warnf("a replaced version is never deleted: %v", err)
		return
	}
	_ = os.Remove(neverToldPath(folder))
}

// Release leaves it for the next start.
func (o *Original) Release() {
	for _, n := range o.notes {
		n.release()
	}
}

// markTold keeps the copy. Without one, because it was moved back, the folder goes too.
func markTold(backup string) {
	folder, now := filepath.Dir(backup), time.Now()
	// The time counts from now.
	err := os.Chtimes(notePath(folder), now, now)
	if err == nil {
		err = os.Rename(notePath(folder), toldPath(folder))
	}
	if err == nil {
		_ = os.Remove(neverToldPath(folder))
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warnf("a kept original will be told again: %v", err)
	}
	if _, err := os.Lstat(backup); errors.Is(err, fs.ErrNotExist) {
		discard(backup)
	}
}

// discard deletes the copy first: a note without one tells nothing.
func discard(backup string) {
	folder := filepath.Dir(backup)
	for _, path := range []string{backup, notePath(folder), toldPath(folder), neverToldPath(folder), folder} {
		_ = os.Remove(path)
	}
}
