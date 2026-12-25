package doc

import (
	"encoding/json/v2"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Every state that shows up must still be the same at the end.
func editAtRandom(t *testing.T, seed uint64, h *History) []Record {
	t.Helper()
	rng := rand.New(rand.NewPCG(seed, 0))
	seen := map[*State]string{h.State(): snapshot(t, h.State())}
	var journal []Record
	for range 25 {
		before := h.State()
		switch rng.IntN(6) {
		case 0:
			if _, ok := h.Undo(); ok {
				journal = append(journal, Record{Action: ActionUndo})
			}
		case 1:
			if _, ok := h.Redo(); ok {
				journal = append(journal, Record{Action: ActionRedo})
			}
		default:
			op, err := decode(t, before, randomOp(rng, before))
			if err != nil {
				require.Equal(t, CodeLastPage, codeOf(err), err)
				continue
			}
			_, err = h.Apply(op)
			require.NoError(t, err)
			if h.State() != before {
				journal = append(journal, Record{Action: ActionApply, Op: op})
			}
		}
		if _, ok := seen[h.State()]; !ok {
			seen[h.State()] = snapshot(t, h.State())
		}
	}
	for state, was := range seen {
		require.Equal(t, was, snapshot(t, state), "a state was changed after it was returned")
	}
	return journal
}

func TestAnyHistoryUndoesAndReplays(t *testing.T) {
	t.Run("undo returns to the state on disk", func(t *testing.T) {
		for seed := range uint64(1000) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				h := NewHistory(testState(4))
				first := snapshot(t, h.State())
				journal := editAtRandom(t, seed, h)
				require.NotEmpty(t, journal)
				for h.CanRedo() {
					h.Redo()
				}
				last := snapshot(t, h.State())
				require.NotEqual(t, first, last)
				require.True(t, h.Dirty())

				for h.CanUndo() {
					h.Undo()
				}
				require.Equal(t, first, snapshot(t, h.State()))
				require.False(t, h.Dirty())
				require.Zero(t, h.Position())

				for h.CanRedo() {
					h.Redo()
				}
				require.Equal(t, last, snapshot(t, h.State()))
				require.True(t, h.Dirty())
			})
		}
	})
	t.Run("the journal gives the same document", func(t *testing.T) {
		for seed := range uint64(1000) {
			base := testState(4)
			h := NewHistory(base)
			journal := editAtRandom(t, seed, h)

			raw, err := json.Marshal(journal)
			require.NoError(t, err)
			var read []Record
			require.NoError(t, json.Unmarshal(raw, &read))
			replayed, err := Replay(base, read)
			require.NoError(t, err)

			require.Equal(t, h.State(), replayed.State(), "seed %d", seed)
			require.Equal(t, h.Position(), replayed.Position())
			require.Equal(t, h.Rev(), replayed.Rev())
			require.Equal(t, h.Operations(), replayed.Operations())
		}
	})
}

func TestReplayAfterARestart(t *testing.T) {
	start := lastID.Load()
	first := testState(2)
	ids := []string{first.Pages[0].ID, first.Pages[1].ID}
	h := NewHistory(first)
	var journal []Record
	for _, wire := range []object{
		{"type": "annot.update", "id": fileID(ids[1], 0), "text": "b"},
		{"type": "pages.insert", "after": ids[0], "from": object{"kind": "blank"}},
	} {
		op, err := decode(t, h.State(), wire)
		require.NoError(t, err)
		_, err = h.Apply(op)
		require.NoError(t, err)
		journal = append(journal, Record{Action: ActionApply, Op: op})
	}
	h.Undo()
	redone, _ := h.Redo()
	require.Empty(t, redone.Created)

	lastID.Store(start)
	reopened := testStateWith(ids, 2)
	require.Equal(t, first, reopened)
	require.NotContains(t, ids, testState(1).Pages[0].ID, "the ids of a reopened document are taken")
	replayed, err := Replay(reopened, journal)
	require.NoError(t, err)
	require.Equal(t, h.State(), replayed.State())
	created := apply(t, replayed, object{"type": "pages.insert", "after": nil, "from": object{"kind": "blank"}}).Created
	require.Len(t, created, 1)
	require.Nil(t, h.State().Page(created[0]), "a new page takes an id of its own")

	for _, wrong := range [][]string{{"p1"}, {"p1", "p1"}, {"p1", ""}, {}} {
		_, err := NewState("file", make([]Box, 2), Meta{}, wrong)
		require.Equal(t, CodeInvalid, codeOf(err), "%q", wrong)
	}
}

func TestReplayOfAJournalThatDoesNotFit(t *testing.T) {
	t.Run("keeps what worked", func(t *testing.T) {
		op, err := decode(t, testState(1), setTitle("New title"))
		require.NoError(t, err)
		h, err := Replay(testState(1), []Record{{Action: ActionApply, Op: op}, {Action: ActionRedo}, {Action: ActionUndo}})
		require.Error(t, err)
		require.NotNil(t, h)
		require.Equal(t, "New title", h.State().Meta.Title)
	})
	t.Run("refuses a broken line", func(t *testing.T) {
		for name, line := range map[string]string{
			"newer version":    `{"v":2,"action":"apply","type":"meta.set","op":{"title":"a"}}`,
			"no version":       `{"action":"apply","type":"meta.set","op":{"title":"a"}}`,
			"unknown action":   `{"v":1,"action":"jump"}`,
			"unknown type":     `{"v":1,"action":"apply","type":"pages.burn","op":{}}`,
			"unknown field":    `{"v":1,"action":"apply","type":"pages.delete","op":{"pages":["p1"],"x":1}}`,
			"operation absent": `{"v":1,"action":"apply","type":"meta.set"}`,
			"undo of nothing":  `{"v":1,"action":"undo"}`,
			"unknown page":     `{"v":1,"action":"apply","type":"pages.delete","op":{"pages":["nope"]}}`,
		} {
			t.Run(name, func(t *testing.T) {
				var record Record
				err := json.Unmarshal([]byte(line), &record)
				if err == nil {
					_, err = Replay(testState(2), []Record{record})
				}
				require.Error(t, err)
			})
		}
	})
}

func setTitle(title string) object { return object{"type": "meta.set", "title": title} }

func TestSavedStateIsClean(t *testing.T) {
	h := NewHistory(testState(1))
	apply(t, h, setTitle("one"))
	saving := h.State()
	apply(t, h, setTitle("two"))
	h.MarkSaved(saving)
	require.True(t, h.Dirty(), "edited while saving")

	h.Undo()
	require.False(t, h.Dirty())
	h.Undo()
	require.True(t, h.Dirty(), "undone past the save")

	apply(t, h, setTitle("three"))
	require.False(t, h.CanRedo())
	require.True(t, h.Dirty())
	require.Equal(t, 5, h.Rev())
}

func TestOldStepsAreDroppedAndPositionKeepsCounting(t *testing.T) {
	h := NewHistory(testState(1))
	for i := range maxSteps + 50 {
		apply(t, h, setTitle(fmt.Sprint(i)))
	}
	require.Equal(t, maxSteps+50, h.Position())
	require.Len(t, h.Operations(), maxSteps)
	for h.CanUndo() {
		h.Undo()
	}
	require.Equal(t, 50, h.Position())
	require.Equal(t, "49", h.State().Meta.Title)
	require.True(t, h.Dirty())
}

func TestAChangeThatChangesNothingIsNoStep(t *testing.T) {
	s := testState(3)
	h := NewHistory(s)
	apply(t, h, object{"type": "pages.move", "pages": []string{s.Pages[1].ID}, "before": s.Pages[2].ID})
	apply(t, h, setTitle("Old title"))
	page := s.Pages[0].ID
	for _, op := range []object{
		{"id": fileID(page, 0), "text": "", "color": "#FFEE00"},
		{"id": fileID(page, 2), "text": "re\nply\uFFFD"}, // as the original is shown
		{"id": fileID(page, 4), "text": "typed", "fontSize": 12},
		{"id": fileID(page, 6), "width": 2, "move": []int{0, 0}},
	} {
		op["type"] = "annot.update"
		require.Equal(t, Change{}, apply(t, h, op))
	}
	require.Same(t, s, h.State())
	require.False(t, h.CanUndo())
	require.False(t, h.Dirty())
	require.Zero(t, h.Rev())

	apply(t, h, setTitle("New title"))
	h.Undo()
	apply(t, h, object{"type": "annot.update", "id": fileID(page, 3), "text": "reply to the reply"})
	require.True(t, h.CanRedo())
}

func TestAChangeCopiesThePageListOnly(t *testing.T) {
	s := testState(1000)
	ops := map[string]object{
		"rotate": {"type": "pages.rotate", "pages": []string{s.Pages[500].ID}, "by": 90},
		"note":   {"type": "annot.add", "annots": []object{{"page": s.Pages[500].ID, "kind": "note", "color": "#00ff00", "rect": []int{1, 1, 20, 20}}}},
	}
	for name, wire := range ops {
		t.Run(name, func(t *testing.T) {
			op, err := decode(t, s, wire)
			require.NoError(t, err)
			next, _, err := op.Apply(s, &IDs{})
			require.NoError(t, err)
			for i, page := range next.Pages {
				if i != 500 {
					require.Same(t, s.Pages[i], page)
				}
			}
			require.NotSame(t, s.Pages[500], next.Pages[500])
			allocs := testing.AllocsPerRun(20, func() { _, _, _ = op.Apply(s, &IDs{}) })
			require.Less(t, allocs, 20.0)
		})
	}
}

func FuzzDecode(f *testing.F) {
	rng := rand.New(rand.NewPCG(1, 0))
	s := testState(3)
	for range 40 {
		raw, _ := json.Marshal(randomOp(rng, s))
		f.Add(strings.ReplaceAll(string(raw), s.Pages[0].ID, "FIRST"))
	}
	f.Add(`{"type":"annot.update","id":"FIRSTa0","text":""}`)
	f.Fuzz(func(t *testing.T, wire string) {
		op, err := Decode([]byte(strings.ReplaceAll(wire, "FIRST", s.Pages[0].ID)), testEnv(s))
		if err != nil {
			require.NotEmpty(t, codeOf(err), err)
			return
		}
		h := NewHistory(s)
		_, err = h.Apply(op)
		require.NoError(t, err)
		if h.State() == s {
			return // no step, so it is never recorded
		}
		raw, err := json.Marshal(Record{Action: ActionApply, Op: op})
		require.NoError(t, err)
		var record Record
		require.NoError(t, json.Unmarshal(raw, &record))
		require.Equal(t, op, record.Op)
	})
}
