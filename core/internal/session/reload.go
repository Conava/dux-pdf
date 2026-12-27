package session

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/watch"
)

// The codes are part of the socket API.
const (
	CodeUnsaved = "UNSAVED"
	CodeUnready = "UNREADY"
	CodeRepair  = "REPAIR"
	CodeSame    = "SAME"
)

var addWatch = (*watch.Watcher).Add // tests replace it

// lookAgain looks at the file once more when it had time to settle. Tests replace it.
var lookAgain = func(s *Session) { time.AfterFunc(watch.Quiet, s.look) }

// lookout is how a document learns that its file changed. The session's mu guards it.
type lookout struct {
	watched *watched
	looking *looking
	// told is the content the last "disk" event was about, while the file still has it.
	told content
}

type watched struct {
	path string
	stop func() // nil until the drive has answered
}

type looking struct {
	path  string
	again bool
}

type content struct {
	identity string
	sum      engine.Checksum
}

// LookAtFiles finds the changes that no watch reports, as on a network drive. It waits for no drive.
func (st *Store) LookAtFiles() {
	for _, s := range st.all() {
		s.watch()
	}
}

// watch begins anew each time, since the folder may be another one by now. Without a watch it looks at the file once.
func (s *Session) watch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.lookout.watched
	if s.closed || s.path == "" || before != nil && before.path == s.path && before.stop == nil {
		return
	}
	stopBefore := func() {}
	if before != nil && before.stop != nil {
		stopBefore = before.stop
	}
	now := &watched{path: s.path}
	s.lookout.watched = now
	add := addWatch
	go func() {
		paths := []string{now.path}
		if target := followed(now.path); target != "" {
			paths = append(paths, target)
		}
		stop, err := add(&s.store.watcher, s.look, paths...)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				s.store.unwatched.Do(func() { log.Warnf("changes of a file are only noticed when the window is used: %v", err) })
			}
			stop = func() {}
		}
		stopBefore()
		detach := context.AfterFunc(s.ctx, stop)
		s.mu.Lock()
		outdated := s.lookout.watched != now
		now.stop = func() { detach(); stop() }
		s.mu.Unlock()
		if outdated {
			now.stop()
			return
		}
		if err != nil {
			s.look()
		}
	}()
}

// look sends a "disk" event when the file has other content than the document knows of. It waits for no drive.
func (s *Session) look() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.path == "" {
		return
	}
	if running := s.lookout.looking; running != nil && running.path == s.path {
		running.again = true
		return
	}
	now := &looking{path: s.path}
	s.lookout.looking = now
	go func() {
		for {
			for s.lookOnce(now.path) {
			}
			s.mu.Lock()
			again := now.again && !s.closed
			now.again = false
			if !again && s.lookout.looking == now {
				s.lookout.looking = nil
			}
			s.mu.Unlock()
			if !again {
				return
			}
		}
	}()
}

// lookOnce reads the file without a lock, so a drive that hangs never keeps the document from being saved elsewhere.
// When a save came in between it has to be repeated.
func (s *Session) lookOnce(path string) (repeat bool) {
	snap := s.Snapshot()
	identity, err := identityOf(path)
	if err != nil || s.ctx.Err() != nil {
		return false
	}
	s.mu.Lock()
	if identity == snap.Identity && s.identity == identity {
		s.lookout.told = content{}
	}
	told := s.lookout.told
	s.mu.Unlock()
	if identity == snap.Identity || identity == told.identity {
		return false
	}
	now, ok := contentOf(s.ctx, path)
	if !ok {
		return false // a program that is still writing it says when it is done
	}
	known, isKnown := s.knownContent(s.ctx)
	if s.ctx.Err() != nil {
		return false
	}

	s.saving.Lock() // what was read may be from a save that is still running
	defer s.saving.Unlock()
	s.changing.Lock()
	defer s.changing.Unlock()
	s.mu.Lock()
	send := false
	switch {
	case s.closed || s.path != path:
	case s.identity != snap.Identity:
		repeat = true
	case isKnown && now.sum == known:
		s.identity = now.identity
		s.lookout.told = content{}
	case s.damagedAs(now.identity):
	default:
		send = now.sum != s.lookout.told.sum
		s.lookout.told = now
	}
	s.mu.Unlock()
	if send {
		s.store.Publish("disk", map[string]any{"docId": s.ID})
	}
	return repeat
}

// damagedAs says that a failed save of this document left the file so. The caller holds mu.
func (s *Session) damagedAs(identity string) bool {
	return slices.ContainsFunc(s.damaged, func(d damage) bool { return d.file.identity == identity })
}

// contentOf fails when the file can't be read or changes meanwhile.
func contentOf(ctx context.Context, path string) (content, bool) {
	// Some drives report the old time until the file is read.
	for range 2 {
		before, err := identityOf(path)
		if err != nil {
			return content{}, false
		}
		file, info, err := openRegular(path)
		if err != nil {
			return content{}, false
		}
		// The file may grow while it is read.
		sum, err := engine.ChecksumOf(ctx, io.LimitReader(file, info.Size()+1))
		file.Close()
		if err != nil {
			return content{}, false
		}
		if after, err := identityOf(path); err == nil && after == before {
			return content{before, sum}, true
		}
	}
	return content{}, false
}

func openRegular(path string) (*os.File, os.FileInfo, error) {
	// Without O_NONBLOCK opening a named pipe would wait for a writer.
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = newError(CodeInvalid, "%s is not a regular file", path)
	}
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, info, nil
}

type ReloadOptions struct {
	Discard bool // unsaved changes don't matter
	Repair  bool // also take a file that is damaged but can be repaired, which one that is half written may be as well
}

// Reload opens the document's file again as a document of its own. The caller closes the one it doesn't show, since
// only the interface knows what was begun meanwhile. Unsaved changes need Discard, and those made after baseRev are
// always an error.
func (st *Store) Reload(ctx context.Context, docID string, baseRev int, opts ReloadOptions) (reloaded *Session, err error) {
	s, err := st.Get(docID)
	if err != nil {
		return nil, err
	}
	s.changing.Lock()
	s.mu.Lock()
	err = s.checkReload(baseRev, opts.Discard)
	wasRebuilt := s.info.Rebuilt
	s.mu.Unlock()
	s.changing.Unlock()
	if err != nil {
		return nil, err
	}
	snap := s.Snapshot()
	current, err := s.changedOnDisk(ctx, snap)
	switch {
	case err != nil:
		return nil, err
	case current == same:
		return nil, newError(CodeSame, "the file has no other content")
	case current == missing:
		s.tellAgain()
		return nil, errGone
	}

	next, at, err := st.load(ctx, snap.Path, s.password)
	defer func() {
		if err != nil && next != nil {
			st.release(next)
		}
	}()
	now, gone := identityOf(snap.Path)
	switch code := engine.CodeOf(err); {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(gone, fs.ErrNotExist):
		s.tellAgain()
		return nil, errGone
	case now != at.identity:
		s.tellAgain()
		return nil, errUnready
	case code == engine.CodeDamaged || code == engine.CodeNotPDF || err == nil && next.info.Rebuilt && !wasRebuilt && !opts.Repair:
		complete := s.toldOf(now)
		if !complete {
			s.tellAgain()
		}
		if complete && err == nil {
			return nil, newError(CodeRepair, "the file is damaged, but can be repaired")
		}
		return nil, errUnready
	case err != nil:
		return nil, err
	}
	next.mu.Lock()
	restricted := next.info.Restricted()
	next.mu.Unlock()
	if next.position == nil {
		next.position = s.position
	}

	s.saving.Lock()
	defer s.saving.Unlock()
	st.adding.Lock()
	defer st.adding.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	switch err := s.checkReload(baseRev, opts.Discard); {
	case err != nil:
		return nil, err
	case s.path != snap.Path || s.identity != snap.Identity:
		return nil, newError(CodeStale, "the document was saved meanwhile")
	case s.damagedAs(next.identity):
		return nil, errUnready
	}
	if s.mode == Browse || !restricted {
		next.mode = s.mode
	}
	next.replaces = s.ID
	st.list(next)
	return next, nil
}

// tellAgain is for a file that was on its way to other content: what it has in the end may be what the last event was
// about.
func (s *Session) tellAgain() {
	s.mu.Lock()
	s.lookout.told = content{}
	s.mu.Unlock()
	lookAgain(s)
}

func (s *Session) toldOf(identity string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lookout.told.identity == identity
}

var (
	errUnready = newError(CodeUnready, "the file is not complete")
	errGone    = newError(CodeNotFound, "the file is gone")
)

// The caller holds changing and mu.
func (s *Session) checkReload(baseRev int, discard bool) error {
	switch {
	case s.closed:
		return noDocument(s.ID)
	case s.path == "":
		return newError(CodeInvalid, "the document has no file yet")
	}
	if err := s.checkRev(baseRev); err != nil {
		return err
	}
	if !discard && (s.history.Dirty() || s.kept.drafted) {
		return newError(CodeUnsaved, "the document has unsaved changes")
	}
	return nil
}
