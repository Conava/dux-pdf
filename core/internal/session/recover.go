package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/recovery"
)

// kept is what a document has on disk for the case of a crash.
type kept struct {
	opened  *doc.State // where the log starts
	journal *recovery.Journal
	drafted bool // there is a draft for the current revision
	// recovering says that the journal follows later, and early is for it.
	recovering bool
	early      []earlyEntry
}

type earlyEntry struct {
	entry  recovery.Entry
	source *recovery.Source
}

// keep hands a change to the journal, which begins with the first one. It never waits for the disk. The caller holds
// changing, so the entries are in the order of the changes.
func (s *Session) keep(record doc.Record, saved *recovery.Saved) {
	if s.store.Recovery == nil {
		return
	}
	entry := recovery.Entry{Record: record, Saved: saved}
	s.mu.Lock()
	entry.Agreed = s.agreed
	s.mu.Unlock()
	var source *recovery.Source
	if insert, ok := record.Op.(*doc.PagesInsert); ok {
		if file := s.Source(insert.Source); file != nil {
			source = &recovery.Source{Reader: file.ReaderAt(), Size: file.Size()}
		}
	}
	if s.kept.recovering {
		s.kept.early = append(s.kept.early, earlyEntry{entry, source})
		return
	}
	if s.kept.journal == nil {
		if saved != nil {
			return // the journal begins with the path the document has by then
		}
		s.beginJournal()
	}
	s.kept.journal.Append(entry, source)
	if saved == nil && s.kept.drafted {
		s.kept.drafted = false
		s.kept.journal.Draft(0, nil)
	}
	s.markClean()
}

// The caller holds changing.
func (s *Session) beginJournal() {
	base := s.Source(s.base)
	s.mu.Lock()
	start := recovery.Start{Path: pathname.Path(s.path), Identity: s.identity, Meta: s.kept.opened.Meta}
	// The password may be the owner's, and then the file opens without it but forbids changes.
	password := ""
	if s.info.Encrypted {
		password = base.Password()
	}
	s.mu.Unlock()
	start.Pages = make([]string, len(s.kept.opened.Pages))
	for i, page := range s.kept.opened.Pages {
		start.Pages[i] = page.ID
	}
	s.kept.journal = s.store.Recovery.Begin(start, recovery.Source{Reader: base.ReaderAt(), Size: base.Size()}, password, s.store.unkept)
}

func (st *Store) unkept(err error) {
	if st.Unkept != nil {
		st.Unkept(err)
	}
}

// The caller holds changing.
func (s *Session) markClean() {
	s.mu.Lock()
	dirty := s.history.Dirty()
	s.mu.Unlock()
	s.kept.journal.Clean(!dirty && !s.kept.drafted)
}

// Draft keeps the operations for what the user hasn't finished yet, in place of those before.
func (s *Session) Draft(baseRev int, ops []jsontext.Value) error {
	s.changing.Lock()
	defer s.changing.Unlock()
	s.mu.Lock()
	err := s.checkAllowed(!slices.ContainsFunc(ops, func(op jsontext.Value) bool { return !doc.IsFill(op) }))
	if err == nil {
		err = s.checkRev(baseRev)
	}
	s.mu.Unlock()
	if err != nil || s.store.Recovery == nil || len(ops) == 0 && !s.kept.drafted {
		return err
	}
	if s.kept.journal == nil {
		s.beginJournal()
	}
	s.kept.drafted = len(ops) > 0
	s.kept.journal.Draft(baseRev, ops)
	s.markClean()
	return nil
}

// leaveKept writes out what the journals still have, for the next start.
func (st *Store) leaveKept() {
	st.eachJournal(func(_ *Session, journal *recovery.Journal) { journal.Close() })
}

// DropKept is for the end of the app: nothing comes back at the next start, except changes that are neither saved nor
// of a document in discard.
func (st *Store) DropKept(discard []string) {
	st.eachJournal(func(s *Session, journal *recovery.Journal) {
		s.mu.Lock()
		unsaved := s.history.Dirty()
		s.mu.Unlock()
		if !unsaved || slices.Contains(discard, s.ID) {
			journal.Remove()
		}
	})
}

// Each call can wait for a slow disk, so they run at the same time.
func (st *Store) eachJournal(do func(s *Session, journal *recovery.Journal)) {
	var all sync.WaitGroup
	for _, s := range st.all() {
		all.Go(func() {
			s.changing.Lock()
			defer s.changing.Unlock()
			if s.kept.journal != nil {
				do(s, s.kept.journal)
			}
		})
	}
	all.Wait()
}

// LockedError asks for the password of a file that a document is made of.
type LockedError struct {
	Name string // of the file. It may be a secret of a protected document, so Error leaves it out.
	// Opened are those of the given passwords that opened something.
	Opened []string
}

func (*LockedError) Error() string { return "a file needs its password" }
func (*LockedError) Code() string  { return engine.CodePassword }

// Recover makes the document again that was left behind in f, by applying its changes to the copy of its file. After an
// error f is as it was. Without withDraft it leaves out what wasn't finished, and draftLost says that something is
// missing.
func (st *Store) Recover(ctx context.Context, f *recovery.Folder, passwords []string, withDraft bool) (s *Session, draftLost bool, err error) {
	content, password, err := readKept(f, passwords)
	if err != nil {
		return nil, false, err
	}
	if s, err = st.replayed(ctx, f, content, password); err != nil {
		return nil, false, err
	}
	defer func(made *Session) {
		if err != nil {
			st.release(made)
		}
	}(s)
	if err := s.openKept(ctx, f, content, password, passwords); err != nil {
		return nil, false, err
	}
	s.restore(ctx, content)

	s.kept.recovering = true
	draftLost = content.DraftLost
	// A draft from before the last change was finished or replaced by it.
	if draft := content.Draft; draft != nil && draft.Rev >= s.rev() {
		draftLost = !withDraft || draft.Rev > s.rev() || !s.applyDraft(ctx, draft.Ops)
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}

	s.changing.Lock()
	defer s.changing.Unlock()
	if s.kept.journal, err = f.Continue(password, st.unkept); err != nil {
		return nil, false, err
	}
	for _, early := range s.kept.early {
		s.kept.journal.Append(early.entry, early.source)
	}
	s.kept.recovering, s.kept.early = false, nil
	s.kept.journal.Draft(0, nil)
	s.markClean()
	st.list(s)
	return s, draftLost, nil
}

// password is empty when f isn't locked, whatever was given.
func readKept(f *recovery.Folder, passwords []string) (content recovery.Content, password string, err error) {
	if !f.Locked {
		content, err = f.Read("")
		return content, "", err
	}
	for _, password := range passwords {
		content, err := f.Read(password)
		if err == nil || !isPassword(err) {
			return content, password, err
		}
	}
	return content, "", &LockedError{Name: title(f.Path)}
}

// replayed has the opened file and all changes, but not yet the files that were inserted.
func (st *Store) replayed(ctx context.Context, f *recovery.Folder, content recovery.Content, password string) (*Session, error) {
	base, err := keptSource(ctx, f, "s1", &content.Start.Source)
	if err != nil {
		return nil, err
	}
	file, err := engine.NewSource(base.Reader, base.Size, password)
	if err != nil {
		closeKept(base)
		return nil, err
	}
	s, err := st.newSession(ctx, file)
	if engine.CodeOf(err) == engine.CodePassword {
		// The log should have been locked with it.
		return nil, fmt.Errorf("%w: the opened file has another password", recovery.ErrDamaged)
	}
	if err != nil {
		return nil, err
	}
	if err := s.replay(ctx, content, f.Locked); err != nil {
		st.release(s)
		return nil, err
	}
	return s, nil
}

func (s *Session) replay(ctx context.Context, content recovery.Content, secret bool) error {
	boxes := make([]doc.Box, len(s.kept.opened.Pages))
	for i, page := range s.kept.opened.Pages {
		boxes[i] = page.Box
	}
	records := make([]doc.Record, len(content.Entries))
	for i, entry := range content.Entries {
		records[i] = entry.Record
	}
	s.mu.Lock() // the signatures of a large file may just be read
	restricted, fillable := s.info.Restricted(), s.info.Fillable()
	s.mu.Unlock()
	opened, err := doc.NewState(s.base, boxes, content.Start.Meta, content.Start.Pages)
	if err == nil {
		s.kept.opened = opened
		s.history, err = doc.Replay(ctx, opened, records)
	}
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil && secret:
		// The error can quote what the user wrote.
		return fmt.Errorf("%w: the changes don't fit the opened file", recovery.ErrDamaged)
	case err != nil:
		return fmt.Errorf("%w: %v", recovery.ErrDamaged, err)
	case restricted && (!fillable || !onlyFills(records)):
		return fmt.Errorf("%w: the opened file doesn't allow changes", recovery.ErrDamaged)
	}
	return nil
}

func onlyFills(records []doc.Record) bool {
	return !slices.ContainsFunc(records, func(r doc.Record) bool {
		_, fills := r.Op.(*doc.FormFill)
		return r.Op != nil && !fills
	})
}

// openKept opens the inserted files that a page still needs, also after undo and redo. It goes through all of them even
// when one is locked, since the password may be for another.
func (s *Session) openKept(ctx context.Context, f *recovery.Folder, content recovery.Content, password string, passwords []string) error {
	var opened []string
	if password != "" {
		opened = append(opened, password)
	}
	needed, locked := s.remembered(), (*LockedError)(nil)
	for _, entry := range content.Entries {
		insert, ok := entry.Record.Op.(*doc.PagesInsert)
		if !ok || insert.Origin.Kind == doc.KindPages {
			continue // copies take files that another entry brought
		}
		number, err := strconv.Atoi(strings.TrimPrefix(insert.Source, "s"))
		if err != nil {
			return recovery.ErrDamaged
		}
		// A new source must not take the place of one that is still in the folder.
		s.lastSource = max(s.lastSource, number)
		last, isNeeded := needed[insert.Source]
		if !isNeeded {
			continue
		}
		file, err := s.unlockKept(ctx, f, insert.Source, entry.Source, last, passwords)
		switch {
		case isPassword(err):
			if locked == nil {
				locked = &LockedError{Name: filepath.Base(string(insert.Origin.Path))}
			}
			continue
		case err != nil:
			return err
		}
		s.sources[insert.Source] = &source{file: file, pages: map[int]*filePage{}}
		if used := file.Password(); used != "" && !slices.Contains(opened, used) {
			opened = append(opened, used)
		}
		delete(needed, insert.Source)
	}
	if locked != nil {
		locked.Opened = opened
		return locked
	}
	if delete(needed, s.base); len(needed) > 0 {
		return fmt.Errorf("%w: a page has no file", recovery.ErrDamaged)
	}
	return nil
}

// unlockKept opens a file that was inserted. A document that has its bytes already shares them.
func (s *Session) unlockKept(ctx context.Context, f *recovery.Folder, id string, sum *recovery.Sum, lastIndex int, passwords []string) (*engine.Source, error) {
	from, err := keptSource(ctx, f, id, sum)
	if err != nil {
		return nil, err
	}
	file, err := engine.NewSource(from.Reader, from.Size, "")
	if err != nil {
		closeKept(from)
		return nil, err
	}
	file = s.sharingBytes(file)
	pages, _, err := s.store.describe(ctx, file)
	for _, password := range passwords {
		if !isPassword(err) {
			break
		}
		next, failed := engine.NewSource(file.ReaderAt(), file.Size(), password)
		if failed != nil {
			err = failed
			break
		}
		s.store.Engine.Forget(file)
		file = next
		pages, _, err = s.store.describe(ctx, file)
	}
	if err == nil && lastIndex >= len(pages) {
		err = fmt.Errorf("%w: an inserted file has too few pages", recovery.ErrDamaged)
	}
	if err != nil {
		s.store.dropFile(file)
		return nil, err
	}
	return file, nil
}

func isPassword(err error) bool {
	return errors.Is(err, recovery.ErrPassword) || engine.CodeOf(err) == engine.CodePassword
}

// The hash also finds a sealed file that was cut off between two of its parts.
func keptSource(ctx context.Context, f *recovery.Folder, id string, sum *recovery.Sum) (recovery.Source, error) {
	if sum == nil {
		return recovery.Source{}, fmt.Errorf("%w: a file was never copied", recovery.ErrDamaged)
	}
	from, err := f.Source(id)
	if err != nil {
		return from, err
	}
	hash := sha256.New()
	if from.Size == sum.Size {
		_, err = io.Copy(hash, &untilDone{ctx, io.NewSectionReader(from.Reader, 0, from.Size)})
	}
	if err == nil && (from.Size != sum.Size || hex.EncodeToString(hash.Sum(nil)) != sum.SHA256) {
		err = fmt.Errorf("%w: the copy of a file isn't the one that was made", recovery.ErrDamaged)
	}
	if err != nil {
		closeKept(from)
	}
	return from, err
}

type untilDone struct {
	ctx context.Context
	io.Reader
}

func (r *untilDone) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func closeKept(from recovery.Source) {
	if file, ok := from.Reader.(io.Closer); ok {
		file.Close()
	}
}

// restore sets everything that isn't part of the history. Nobody else has the session yet.
func (s *Session) restore(ctx context.Context, content recovery.Content) {
	s.path, s.identity = string(content.Start.Path), content.Start.Identity
	for _, entry := range content.Entries {
		s.agreed = s.agreed || entry.Agreed
		if saved := entry.Saved; saved != nil {
			s.path, s.identity, s.unsigned = string(saved.Path), saved.Identity, saved.Unsigned
			// What was saved isn't kept, so no content is taken for it.
			s.onFile = &engine.Checksum{Size: -1}
			s.savedRev = entry.Record.Rev + 1
			s.info.Modified = timeOf(saved.Identity, s.info.Modified)
		}
	}
	s.password, s.mode = s.Source(s.base).Password(), Edit
	if s.info.Restricted() {
		s.mode, s.marked = Browse, true
	}
	if s.path == "" {
		return
	}
	at := placeSoon(ctx, s.path)
	s.targetPath = at.target
	if sameFile(s.identity, at.identity) {
		s.identity = at.identity
	}
	if s.store.Desktop != nil {
		if position, ok := s.store.Desktop.Position(s.path); ok {
			s.position = &position
		}
	}
}

// The last part of an identity is when the file was written.
func timeOf(identity string, otherwise time.Time) time.Time {
	written, err := strconv.ParseInt(identity[strings.LastIndexByte(identity, ':')+1:], 10, 64)
	if err != nil {
		return otherwise
	}
	return time.Unix(0, written)
}

const placePatience = 5 * time.Second

// The file may be on a drive that doesn't answer any more. The document comes back without it.
func placeSoon(ctx context.Context, path string) place {
	found := make(chan place, 1)
	go func() {
		p, _ := placeOf(path) // a file that is gone has no identity
		found <- p
	}()
	select {
	case p := <-found:
		return p
	case <-time.After(placePatience):
	case <-ctx.Done():
	}
	return place{path: path}
}

// sameFile leaves out the device: some file systems get another number each time they are mounted.
func sameFile(recorded, now string) bool {
	_, recorded, ok := strings.Cut(recorded, ":")
	_, now, exists := strings.Cut(now, ":")
	return ok && exists && recorded == now
}

// applyDraft says whether all of it could be applied. What would break a signature can't, since nobody was asked.
func (s *Session) applyDraft(ctx context.Context, ops []jsontext.Value) bool {
	all := true
	for _, op := range ops {
		if _, err := s.Edit(ctx, Mutation{BaseRev: s.Snapshot().Rev}, op); err != nil {
			log.Warnf("an unfinished change of %s can't be brought back: %s", s.ID, codeOf(err))
			all = false
		}
	}
	return all
}

// codeOf is for errors that can quote what the user wrote.
func codeOf(err error) string {
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return fmt.Sprintf("%T", err)
}
