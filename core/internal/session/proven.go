package session

import (
	"context"
	"reflect"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

// Tests make it smaller.
var mostProven = 256 << 20 // bytes

// proven is the finished file of a check, which the next save can take instead of making and proving it again.
type proven struct {
	state *doc.State
	data  []byte
}

// makeTheSame says whether the file for one state is also right for the other.
func makeTheSame(a, b *doc.State) bool {
	if a == b {
		return true
	}
	if len(a.Pages) != len(b.Pages) {
		return false
	}
	for i, page := range a.Pages {
		if page == b.Pages[i] {
			continue
		}
		one, other := *page, *b.Pages[i]
		one.Rev, other.Rev = 0, 0 // which only counts how often the look changed
		if !reflect.DeepEqual(one, other) {
			return false
		}
	}
	one, other := *a, *b
	one.Pages, other.Pages = nil, nil
	return reflect.DeepEqual(one, other)
}

// remember keeps a proven file until the document is saved or closed, or changes to something else. rev is the one of the
// document that was checked.
func (s *Session) remember(rev int, state *doc.State, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed && s.rev() == rev && len(data) <= mostProven {
		s.proven = &proven{state, data}
	}
}

// keepProven forgets the file after a change that it doesn't fit. The caller holds mu.
func (s *Session) keepProven() {
	if s.proven != nil && !makeTheSame(s.proven.state, s.history.State()) {
		s.proven = nil
	}
}

func (s *Session) forgetProven() {
	s.mu.Lock()
	s.proven = nil
	s.mu.Unlock()
}

// proved returns the file that the last check made when a save would make the same, or nil.
func (s *Session) proved(ctx context.Context, state *doc.State, effect Effect, confirmed bool) ([]byte, error) {
	if err := s.awaitSignatures(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	known := s.proven
	if known == nil || !makeTheSame(known.state, state) {
		s.mu.Unlock()
		return nil, nil
	}
	err := s.signatureGuard(breachRewrite, effect, confirmed)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	for _, page := range state.Pages {
		// Making it anew says what is wrong.
		if file := s.Source(page.Source); file == nil {
			return nil, nil
		} else if intact, err := file.Intact(ctx); err != nil || !intact {
			return nil, err
		}
	}
	return known.data, nil
}
