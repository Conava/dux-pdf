package doc

import (
	"slices"
	"unsafe"
)

const (
	maxSteps = 200
	// The oldest steps go earlier when all of them together copied more bytes than maxCopied. That takes a page with
	// thousands of annotations, which every change of one of them copies.
	maxCopied = 256 << 20
	minSteps  = 3
)

// History is not safe for concurrent use.
type History struct {
	base    *State
	steps   []step
	applied int // steps[:applied] are done, the rest is undone
	dropped int
	saved   *State
	ids     IDs
	rev     int
}

type step struct {
	op     Operation
	state  *State
	change Change
	copied int
}

func NewHistory(base *State) *History {
	h := &History{base: base, saved: base}
	for _, p := range base.Pages {
		h.ids.rev = max(h.ids.rev, p.Rev)
	}
	return h
}

func (h *History) State() *State {
	if h.applied == 0 {
		return h.base
	}
	return h.steps[h.applied-1].state
}

// An op that changes nothing adds no step.
func (h *History) Apply(op Operation) (Change, error) {
	ids := h.ids
	before := h.State()
	next, change, err := op.Apply(before, &ids)
	if err != nil || next == before {
		return Change{}, err
	}
	h.ids = ids
	h.steps = append(slices.Delete(h.steps, h.applied, len(h.steps)), step{op, next, change, copied(before, next)})
	h.applied++
	h.rev++
	for len(h.steps) > maxSteps || len(h.steps) > minSteps && h.copied() > maxCopied {
		h.base = h.steps[0].state
		h.steps = slices.Delete(h.steps, 0, 1)
		h.applied--
		h.dropped++
	}
	return change, nil
}

func (h *History) copied() int {
	sum := 0
	for i := range h.steps {
		sum += h.steps[i].copied
	}
	return sum
}

// copied is how many bytes next holds in lists and pages of its own, which it doesn't share with s.
func copied(s, next *State) int {
	size := ownBytes(s.Pages, next.Pages)
	if size == 0 {
		return 0
	}
	inserted := max(0, len(next.Pages)-len(s.Pages))
	size += inserted * int(unsafe.Sizeof(Page{}))
	// Pasted and duplicated pages bring lists of their own.
	if inserted > 0 {
		had := make(map[string]bool, len(s.Pages))
		for _, page := range s.Pages {
			had[page.ID] = true
		}
		for _, page := range next.Pages {
			if !had[page.ID] {
				size += ownBytes(nil, page.Added) + ownBytes(nil, page.Changed) + ownBytes(nil, page.Deleted)
			}
		}
	}
	// Operations that move pages to other places don't copy them.
	for i, was := range s.Pages[:min(len(s.Pages), len(next.Pages))] {
		if page := next.Pages[i]; page != was && page.ID == was.ID {
			size += int(unsafe.Sizeof(*page))
			size += ownBytes(was.Added, page.Added) + ownBytes(was.Changed, page.Changed) + ownBytes(was.Deleted, page.Deleted)
		}
	}
	return size
}

func ownBytes[T any](was, list []T) int {
	if len(list) == 0 || len(was) > 0 && &was[0] == &list[0] {
		return 0
	}
	return len(list) * int(unsafe.Sizeof(list[0]))
}

func (h *History) Undo() (Change, bool) {
	if !h.CanUndo() {
		return Change{}, false
	}
	h.applied--
	return h.stepped(h.steps[h.applied]), true
}

func (h *History) Redo() (Change, bool) {
	if !h.CanRedo() {
		return Change{}, false
	}
	h.applied++
	return h.stepped(h.steps[h.applied-1]), true
}

func (h *History) stepped(s step) Change {
	h.rev++
	change := s.change
	change.Created = nil
	return change
}

// Stepped is the operation that the undo or redo made just now took back or did again.
func (h *History) Stepped(action Action) Operation {
	if action == ActionUndo {
		return h.steps[h.applied].op
	}
	return h.steps[h.applied-1].op
}

func (h *History) CanUndo() bool { return h.applied > 0 }
func (h *History) CanRedo() bool { return h.applied < len(h.steps) }

// s may be an older state than the current one.
func (h *History) MarkSaved(s *State) { h.saved = s }

// Saved is the state the file has.
func (h *History) Saved() *State { return h.saved }

func (h *History) Dirty() bool { return h.State() != h.saved }

// Rev grows with every change, undo and redo included.
func (h *History) Rev() int { return h.rev }

// Steps that were dropped count too.
func (h *History) Position() int { return h.dropped + h.applied }

func (h *History) Operations() []Operation {
	ops := make([]Operation, h.applied)
	for i := range ops {
		ops[i] = h.steps[i].op
	}
	return ops
}

// Page is the page with that id and revision in the current state, or else in the nearest one that undo or redo reaches.
func (h *History) Page(id string, rev int) *Page {
	states := make([]*State, 0, len(h.steps)+1)
	states = append(states, h.State())
	for i := h.applied - 2; i >= 0; i-- {
		states = append(states, h.steps[i].state)
	}
	if h.applied > 0 {
		states = append(states, h.base)
	}
	for _, step := range h.steps[h.applied:] {
		states = append(states, step.state)
	}
	for _, state := range states {
		if page := state.Page(id); page != nil && page.Rev == rev {
			return page
		}
	}
	return nil
}

// redraw replaces pages in all states with those that change returns for them, nil for none. It is no step, and the
// changes that led to the states stay as they are.
func (h *History) redraw(change func(p *Page) *Page) bool {
	type look struct {
		id  string
		rev int
	}
	revs, pages, states := map[look]int{}, map[*Page]*Page{}, map[*State]*State{}
	page := func(p *Page) *Page {
		next, known := pages[p]
		if !known {
			if next = change(p); next != nil {
				at := look{p.ID, p.Rev}
				if revs[at] == 0 {
					revs[at] = h.ids.nextRev()
				}
				next.Rev = revs[at]
			} else {
				next = p
			}
			pages[p] = next
		}
		return next
	}
	state := func(s *State) *State {
		next, known := states[s]
		if !known {
			copied := *s
			copied.Pages = make([]*Page, len(s.Pages))
			for i, p := range s.Pages {
				copied.Pages[i] = page(p)
			}
			if next = &copied; slices.Equal(copied.Pages, s.Pages) {
				next = s
			}
			states[s] = next
		}
		return next
	}
	h.base, h.saved = state(h.base), state(h.saved)
	for i := range h.steps {
		h.steps[i].state = state(h.steps[i].state)
	}
	return len(revs) > 0
}
