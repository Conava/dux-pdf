package recovery

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
)

const (
	syncPeriod  = 5 * time.Second
	retryPeriod = 5 * time.Second
	retryMost   = time.Minute
	endPatience = 5 * time.Second
)

// Journal writes the changes of one document to its folder. It is safe for concurrent use, and what is handed to it
// must not change afterwards.
type Journal struct {
	failed func(error)
	cancel context.CancelFunc

	changed chan struct{}
	ending  chan struct{}
	done    chan struct{}

	mu      sync.Mutex
	queue   []queued
	draft   *Draft
	drafted bool // the draft isn't on disk yet
	clean   bool
	full    bool // the log ended before the document did
	ended   bool
	remove  bool
}

type queued struct {
	entry  Entry
	source *Source
	clean  bool // nothing was unsaved before it
}

// Begin is for the first change of a document. base is the file it was opened from. failed is called at most once, when
// something can't be written, and must not wait for the journal.
func (d *Dir) Begin(start Start, base Source, password string, failed func(error)) *Journal {
	return begin(failed, true, &writer{open: func(ctx context.Context, w *writer) error {
		return w.create(ctx, d.root, start, base, password)
	}})
}

// Continue goes on with the folder after Read. The folder belongs to the journal then, and only Settle may still be
// called on it. password is the one that s1 needed, as for Begin. ErrDamaged means that such a document has a folder that
// isn't locked: somebody changed that to read what is written from now on. The folder stays with the caller then.
func (f *Folder) Continue(password string, failed func(error)) (*Journal, error) {
	if password != "" && !f.Locked {
		return nil, ErrDamaged
	}
	w := &writer{folder: f.folder, about: f.about, key: f.key, extent: f.log}
	w.open = func(context.Context, *writer) error { return w.reopen() }
	return begin(failed, false, w), nil
}

func begin(failed func(error), clean bool, w *writer) *Journal {
	ctx, cancel := context.WithCancel(context.Background())
	j := &Journal{
		failed: failed, cancel: cancel, clean: clean,
		changed: make(chan struct{}, 1), ending: make(chan struct{}), done: make(chan struct{}),
	}
	go j.run(ctx, w)
	return j
}

// Append adds a change, and with source the file that an insert brought.
func (j *Journal) Append(entry Entry, source *Source) {
	j.change(func() {
		j.queue, j.clean = append(j.queue, queued{entry, source, j.clean}), false
	})
}

// Draft takes the place of the one before. Without ops there is none.
func (j *Journal) Draft(rev int, ops []jsontext.Value) {
	j.change(func() {
		j.draft, j.drafted = nil, true
		if len(ops) > 0 {
			j.draft, j.clean = &Draft{Rev: rev, Ops: ops}, false
		}
	})
}

// Clean says whether nothing is unsaved. Then the next start deletes the folder.
func (j *Journal) Clean(clean bool) {
	j.change(func() { j.clean = clean })
}

func (j *Journal) change(set func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.ended {
		return
	}
	wasClean := j.clean
	set()
	if j.full {
		// What is on disk is older than the last save, so it must not come back any more.
		j.clean = j.clean || wasClean
		j.queue, j.draft, j.drafted = nil, nil, false
	}
	select {
	case j.changed <- struct{}{}:
	default:
	}
}

// outdated says that what is on disk is older than the last save and must not come back: the save still waits in the
// queue, and so does a change before it. Without one, an edit made during the save may be on disk. The caller holds mu.
func (j *Journal) outdated() bool {
	save := slices.IndexFunc(j.queue, func(q queued) bool { return q.entry.Saved != nil })
	return save > 0 || save == 0 && j.clean
}

// The caller holds mu.
func (j *Journal) fill() { j.full, j.queue, j.draft, j.drafted = true, nil, nil, false }

// Remove deletes everything. After Close it does nothing.
func (j *Journal) Remove() { j.end(true) }

// Close writes what is left and frees the folder for the next start.
func (j *Journal) Close() { j.end(false) }

func (j *Journal) end(remove bool) {
	j.mu.Lock()
	if !j.ended {
		j.ended, j.remove = true, remove
		close(j.ending)
		if remove {
			j.cancel()
		}
	}
	j.mu.Unlock()
	select {
	case <-j.done:
	case <-time.After(endPatience):
		log.Warnf("changes kept for recovery are still being written")
	}
	j.cancel()
}

func (j *Journal) run(ctx context.Context, w *writer) {
	defer close(j.done)
	changed, reported := true, false
	var next time.Time // for another try after a failure
	for {
		var due <-chan time.Time
		switch {
		case changed:
			due = time.After(time.Until(next))
		case w.unsynced:
			due = time.After(time.Until(w.synced.Add(syncPeriod)))
		}
		select {
		case <-j.changed:
			changed = true
			continue
		case <-j.ending:
			j.finish(ctx, w)
			return
		case <-due:
		}
		var err error
		started := time.Now()
		if changed {
			changed, err = false, j.write(ctx, w)
			w.noSpace = errors.Is(err, syscall.ENOSPC)
		} else {
			err = w.sync()
		}
		if err == nil || ctx.Err() != nil {
			continue
		}
		if !isFinal(err) {
			// Each try may copy a large file before it fails.
			next = time.Now().Add(min(retryMost, max(retryPeriod, 20*time.Since(started))))
		}
		if !reported {
			reported = true
			j.failed(err)
		}
	}
}

func (j *Journal) finish(ctx context.Context, w *writer) {
	if j.remove {
		logRemoval(w.close(true))
		return
	}
	err := j.write(ctx, w)
	if w.unsynced {
		err = errors.Join(err, w.sync())
	}
	if err := errors.Join(err, w.close(false)); err != nil {
		log.Warnf("changes can't be kept for recovery: %v", err)
	}
}

func (j *Journal) write(ctx context.Context, w *writer) error {
	if w.log == nil {
		j.mu.Lock()
		full := j.full
		j.mu.Unlock()
		if full {
			return nil
		}
		if err := w.open(ctx, w); err != nil {
			if isFinal(err) {
				j.mu.Lock()
				j.fill()
				j.mu.Unlock()
			}
			return err
		}
	}
	err := j.writeQueue(ctx, w)
	if err == nil {
		err = j.writeDraft(w)
	}
	j.mu.Lock()
	clean := j.clean || j.outdated()
	j.mu.Unlock()
	// After a save the folder isn't needed, even if the log couldn't be written to the end.
	return errors.Join(err, w.setClean(clean))
}

func (j *Journal) writeQueue(ctx context.Context, w *writer) error {
	for {
		j.mu.Lock()
		if len(j.queue) == 0 {
			j.queue = nil
			j.mu.Unlock()
			return nil
		}
		next, outdated := j.queue[0], j.outdated()
		j.mu.Unlock()

		var err error
		if !outdated {
			err = w.setClean(false)
		}
		if err == nil {
			err = w.add(ctx, next)
		}
		j.mu.Lock()
		switch {
		case isFinal(err):
			j.clean = j.clean || next.clean || j.outdated()
			j.fill()
		case err == nil && len(j.queue) > 0:
			j.queue[0] = queued{}
			j.queue = j.queue[1:]
		}
		j.mu.Unlock()
		if err != nil {
			return err
		}
	}
}

func (j *Journal) writeDraft(w *writer) error {
	j.mu.Lock()
	draft, drafted := j.draft, j.drafted
	j.mu.Unlock()
	if !drafted {
		return nil
	}
	var err error
	if draft != nil {
		err = w.setClean(false)
	}
	if err == nil {
		err = w.putDraft(draft)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if (err == nil || isFinal(err)) && j.draft == draft {
		j.drafted = false
	}
	return err
}

// isFinal is for errors that another try doesn't change.
func isFinal(err error) bool { return errors.Is(err, ErrTooLarge) || errors.Is(err, errNotStorable) }
