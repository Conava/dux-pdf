package doc

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Every state that shows up must still be the same at the end.
func editAtRandom(t *testing.T, seed uint64, h *History, saves bool) []Record {
	t.Helper()
	rng := rand.New(rand.NewPCG(seed, 0))
	seen := map[*State]string{h.State(): snapshot(t, h.State())}
	var journal []Record
	// A save takes a state first and is done some changes later.
	var saving *State
	var savingRev int
	kinds := 6
	if saves {
		kinds = 8
	}
	for range 25 {
		before := h.State()
		switch rng.IntN(kinds) {
		case 6:
			saving, savingRev = before, h.Rev()
		case 7:
			if saving != nil {
				h.MarkSaved(saving)
				journal = append(journal, Record{Action: ActionSaved, Rev: savingRev})
			}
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
				journal := editAtRandom(t, seed, h, false)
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
			journal := editAtRandom(t, seed, h, true)

			raw, err := json.Marshal(journal)
			require.NoError(t, err)
			var read []Record
			require.NoError(t, json.Unmarshal(raw, &read))
			replayed, err := Replay(t.Context(), base, read)
			require.NoError(t, err)

			require.Equal(t, h.State(), replayed.State(), "seed %d", seed)
			require.Equal(t, h.Dirty(), replayed.Dirty(), "seed %d", seed)
			require.Equal(t, h.Position(), replayed.Position())
			require.Equal(t, h.Rev(), replayed.Rev())
			require.Equal(t, h.Operations(), replayed.Operations())
			for h.CanRedo() {
				h.Redo()
				_, ok := replayed.Redo()
				require.True(t, ok)
			}
			require.False(t, replayed.CanRedo())
			for {
				require.Equal(t, h.State(), replayed.State(), "seed %d", seed)
				require.Equal(t, h.Dirty(), replayed.Dirty(), "seed %d", seed)
				if !h.CanUndo() {
					break
				}
				h.Undo()
				replayed.Undo()
			}
			require.False(t, replayed.CanUndo())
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
	replayed, err := Replay(t.Context(), reopened, journal)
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

// An app that was updated finds what the version before it kept.
func TestALogOfVersion1IsReplayed(t *testing.T) {
	const box = `{"id":"a9","kind":"textbox","rect":[30,30,60,130],"color":"#000000","fontSize":12,"border":1.5,"borderColor":"#ff0000","padding":4,"text":"a","nm":"dux-pdf-A"}`
	lines := `[{"v":1,"action":"apply","type":"annot.add","op":{"annots":[{"page":"p7",` + box[1:] + `]}},
		{"v":1,"action":"apply","type":"annot.update","op":{"page":"p7","annot":` + strings.Replace(box, "1.5", "2.5", 1) + `,"look":true}},
		{"v":1,"action":"saved","rev":1},
		{"v":1,"action":"undo"},{"v":1,"action":"redo"}]`
	var records []Record
	require.NoError(t, json.Unmarshal([]byte(lines), &records))
	h, err := Replay(t.Context(), testStateWith([]string{"p7"}, 1), records)
	require.NoError(t, err)
	want := Annot{
		ID: "a9", Kind: TextBox, Rect: [4]float64{30, 30, 60, 130}, Color: "#000000", FontSize: 12, Border: 2.5,
		BorderColor: "#ff0000", Padding: 4, Text: "a", NM: "dux-pdf-A",
	}
	require.Equal(t, []Annot{want}, h.State().Pages[0].Added)
	require.True(t, h.Dirty())
}

func TestIdsOfTwoProcessesDiffer(t *testing.T) {
	require.Greater(t, lastID.Load(), int64(1<<20), "the count starts at a random number")

	for _, id := range []string{"p9223372036854775807", "p4611686018427387905"} {
		testStateWith([]string{id}, 1)
		require.Less(t, lastID.Load(), int64(1<<49), "a huge id must not use up the numbers")
	}
}

func TestReplayOfAJournalThatDoesNotFit(t *testing.T) {
	t.Run("keeps what worked", func(t *testing.T) {
		op, err := decode(t, testState(1), setTitle("New title"))
		require.NoError(t, err)
		h, err := Replay(t.Context(), testState(1), []Record{{Action: ActionApply, Op: op}, {Action: ActionRedo}, {Action: ActionUndo}})
		require.Error(t, err)
		require.NotNil(t, h)
		require.Equal(t, "New title", h.State().Meta.Title)
	})
	t.Run("refuses a broken line", func(t *testing.T) {
		for name, line := range map[string]string{
			"newer version":    `{"v":6,"action":"apply","type":"meta.set","op":{"title":"a"}}`,
			"no version":       `{"action":"apply","type":"meta.set","op":{"title":"a"}}`,
			"unknown action":   `{"v":1,"action":"jump"}`,
			"unknown type":     `{"v":1,"action":"apply","type":"pages.burn","op":{}}`,
			"unknown field":    `{"v":1,"action":"apply","type":"pages.delete","op":{"pages":["p1"],"x":1}}`,
			"operation absent": `{"v":1,"action":"apply","type":"meta.set"}`,
			"undo of nothing":  `{"v":1,"action":"undo"}`,
			"saved too early":  `{"v":1,"action":"saved","rev":1}`,
			"saved before all": `{"v":1,"action":"saved","rev":-1}`,
			"unknown member":   `{"v":1,"action":"saved","x":1}`,
			"unknown page":     `{"v":1,"action":"apply","type":"pages.delete","op":{"pages":["nope"]}}`,
		} {
			t.Run(name, func(t *testing.T) {
				var record Record
				err := json.Unmarshal([]byte(line), &record)
				if err == nil {
					_, err = Replay(t.Context(), testState(2), []Record{record})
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

func marks(count int) *AnnotAdd {
	op := &AnnotAdd{Annots: make([]PageAnnot, count)}
	for i := range op.Annots {
		op.Annots[i] = PageAnnot{"p1", mark(newID("a"), "")}
	}
	return op
}

func mark(id, text string) Annot {
	return Annot{ID: id, Kind: Highlight, Color: "#ffee00", Rect: [4]float64{1, 1, 9, 9}, Quads: [][8]float64{{1, 9, 9, 9, 1, 1, 9, 1}}, Text: text}
}

// trail describes every state that undo and redo reach, by the first annotations of the page.
func trail(h *History) []string {
	for h.CanRedo() {
		h.Redo()
	}
	var states []string
	for {
		text := fmt.Sprint(h.Position(), h.Dirty(), len(h.State().Pages[0].Added))
		for _, annot := range h.State().Pages[0].Added[:min(200, len(h.State().Pages[0].Added))] {
			text += " " + annot.Text
		}
		states = append(states, text)
		if _, ok := h.Undo(); !ok {
			return states
		}
	}
}

func TestAPageWithManyAnnotationsDoesNotFillTheMemory(t *testing.T) {
	for name, tt := range map[string]struct {
		annots int
		all    bool
	}{
		"a full page keeps every step":      {1000, true},
		"a hostile one keeps the last ones": {40_000, false},
	} {
		t.Run(name, func(t *testing.T) {
			base := testStateWith([]string{"p1"}, 1)
			h := NewHistory(base)
			var journal []Record
			var ids []string
			do := func(op Operation) {
				_, err := h.Apply(op)
				require.NoError(t, err)
				journal = append(journal, Record{Action: ActionApply, Op: op})
			}
			for range max(1, tt.annots/maxListed) {
				op := marks(min(tt.annots, maxListed))
				for i := range op.Annots {
					ids = append(ids, op.Annots[i].ID)
				}
				do(op)
			}
			for i := range maxSteps + 10 {
				do(&AnnotUpdate{Page: "p1", Annot: mark(ids[i%200], fmt.Sprint(i)), Look: true})
				if i%7 == 0 {
					h.Undo()
					journal = append(journal, Record{Action: ActionUndo})
				}
				if i%14 == 0 {
					h.Redo()
					journal = append(journal, Record{Action: ActionRedo})
				}
				if i == maxSteps {
					h.MarkSaved(h.State())
					journal = append(journal, Record{Action: ActionSaved, Rev: h.Rev()})
				}
			}
			if tt.all {
				for i := range 20 {
					do(&AnnotUpdate{Page: "p1", Annot: mark(ids[i], "last"), Look: true})
				}
				require.Len(t, h.Operations(), maxSteps)
			} else {
				require.Less(t, len(h.Operations()), maxSteps)
				require.Greater(t, len(h.Operations()), minSteps)
			}
			position, rev, want := h.Position(), h.Rev(), trail(h)
			h = nil

			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			replayed, err := Replay(t.Context(), base, journal)
			require.NoError(t, err)
			runtime.GC()
			runtime.ReadMemStats(&after)
			require.Less(t, (int64(after.HeapAlloc)-int64(before.HeapAlloc))>>20, int64(300), "MB")
			require.Equal(t, position, replayed.Position())
			require.Equal(t, rev, replayed.Rev())
			require.Equal(t, want, trail(replayed))
		})
	}
}

func TestTheLastStepsStayHoweverLargeTheyAre(t *testing.T) {
	base := testState(1)
	page := base.Pages[0]
	page.Added = make([]Annot, 400_000)
	page.Added[0].ID = "a1"
	h := NewHistory(base)
	for i := range minSteps + 2 {
		_, err := h.Apply(&AnnotUpdate{Page: page.ID, Annot: mark("a1", fmt.Sprint(i))})
		require.NoError(t, err)
	}
	require.Len(t, h.Operations(), minSteps)
	require.Equal(t, minSteps+2, h.Position())
}

func TestAReplayEndsInTime(t *testing.T) {
	base := testState(5000)
	records := make([]Record, 200)
	for i := range records {
		records[i] = Record{Action: ActionApply, Op: &PagesRotate{Pages: []string{base.Pages[i%5000].ID}, By: 90}}
	}
	ctx := &expiring{Context: t.Context(), left: 100}
	h, err := Replay(ctx, base, records)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Equal(t, 100, h.Position(), "it went on after the time was over")
}

// expiring is a request whose time is over once it was asked often enough.
type expiring struct {
	context.Context
	left int
}

func (c *expiring) Err() error {
	if c.left == 0 {
		return context.DeadlineExceeded
	}
	c.left--
	return nil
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
