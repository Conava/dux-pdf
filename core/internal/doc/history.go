package doc

import "slices"

const maxSteps = 200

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
	next, change, err := op.Apply(h.State(), &ids)
	if err != nil || next == h.State() {
		return Change{}, err
	}
	h.ids = ids
	h.steps = append(slices.Delete(h.steps, h.applied, len(h.steps)), step{op, next, change})
	h.applied++
	h.rev++
	if len(h.steps) > maxSteps {
		h.base = h.steps[0].state
		h.steps = slices.Delete(h.steps, 0, 1)
		h.applied--
		h.dropped++
	}
	return change, nil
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

func (h *History) CanUndo() bool { return h.applied > 0 }
func (h *History) CanRedo() bool { return h.applied < len(h.steps) }

// s may be an older state than the current one.
func (h *History) MarkSaved(s *State) { h.saved = s }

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
