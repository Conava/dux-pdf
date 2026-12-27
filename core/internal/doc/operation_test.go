package doc

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPageRevisionFollowsTheLook(t *testing.T) {
	base := testState(3)
	p1, p2, p3 := base.Pages[0].ID, base.Pages[1].ID, base.Pages[2].ID
	h := NewHistory(base)
	created := apply(t, h, object{"type": "annot.add", "annots": []object{
		{"page": p1, "kind": "note", "color": "#00ff00", "rect": []int{10, 10, 20, 20}},
		{"page": p1, "kind": "textbox", "color": "#000000", "fontSize": 12, "rect": []int{50, 10, 90, 20}, "text": "a"},
		{"page": p1, "kind": "ink", "color": "#000000", "width": 2, "strokes": [][]int{{1, 1, 9, 9}}},
	}}).Created
	note, box, ink := created[0], created[1], created[2]
	fileHighlight, fileBox := fileID(p1, 0), fileID(p1, 4)

	update := func(id string, fields object) object {
		op := object{"type": "annot.update", "id": id}
		for k, v := range fields {
			op[k] = v
		}
		return op
	}
	annots := Change{AnnotPages: []string{p1}}
	look := Change{AnnotPages: []string{p1}, Pages: true}
	pages := Change{Pages: true, Structure: true}
	tests := []struct {
		name    string
		op      object
		changed []string
		want    Change
	}{
		{"note text", update(note, object{"text": "b"}), nil, annots},
		{"note color", update(note, object{"color": "#ff0000"}), []string{p1}, look},
		{"note place", update(note, object{"move": []int{5, 5}}), []string{p1}, look},
		{"text box text", update(box, object{"text": "b"}), []string{p1}, look},
		{"text box size", update(box, object{"rect": []int{50, 10, 100, 40}}), []string{p1}, look},
		{"text box font size", update(box, object{"fontSize": 20}), []string{p1}, look},
		{"background", update(box, object{"fill": "#FFFFFF"}), []string{p1}, look},
		{"no background and border, as it was", update(box, object{"fill": "", "border": 0}), nil, Change{}},
		{"border", update(box, object{"border": 1}), []string{p1}, look},
		{"border color", update(box, object{"borderColor": "#FF0000"}), []string{p1}, look},
		{"border in the text color, as it was", update(box, object{"borderColor": "#000000", "radius": 0}), nil, Change{}},
		{"round corners", update(box, object{"radius": 4}), []string{p1}, look},
		{"drawing width", update(ink, object{"width": 4}), []string{p1}, look},
		{"comment on a highlight of the file", update(fileHighlight, object{"text": "b"}), nil, annots},
		{"text of a text box of the file", update(fileBox, object{"text": "b"}), []string{p1}, look},
		{"color as it was", update(fileHighlight, object{"color": "#FFEE00"}), nil, Change{}},
		{"delete", object{"type": "annot.delete", "ids": []string{note}}, []string{p1}, look},
		{"rotate", object{"type": "pages.rotate", "pages": []string{p1, p3}, "by": 270}, []string{p1, p3}, Change{Pages: true, Structure: true, AnnotPages: []string{p1, p3}}},
		{"move", object{"type": "pages.move", "pages": []string{p3}, "before": p1}, nil, pages},
		{"delete a page", object{"type": "pages.delete", "pages": []string{p2}}, nil, pages},
		{"properties", object{"type": "meta.set", "author": "Eve"}, nil, Change{Meta: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := map[string]int{}
			for _, p := range h.State().Pages {
				before[p.ID] = p.Rev
			}
			require.Equal(t, tt.want, apply(t, h, tt.op))
			var changed []string
			for _, p := range h.State().Pages {
				if p.Rev != before[p.ID] {
					changed = append(changed, p.ID)
				}
			}
			require.Equal(t, tt.changed, changed)
			used := h.State().Page(p1)

			if !reflect.DeepEqual(tt.want, Change{}) {
				undone, ok := h.Undo()
				require.True(t, ok)
				require.Equal(t, tt.want, undone)
			}
			for _, p := range h.State().Pages {
				require.Equal(t, before[p.ID], p.Rev)
			}
			apply(t, h, object{"type": "pages.rotate", "pages": []string{p1}, "by": 90})
			require.NotEqual(t, before[p1], h.State().Page(p1).Rev)
			require.NotEqual(t, used.Rev, h.State().Page(p1).Rev, "a number is used once")
			h.Undo()
		})
	}
}

func TestNewAnnotationsAreComplete(t *testing.T) {
	h := NewHistory(testState(2))
	turned := h.State().Pages[1].ID // its file turns it once, so x runs down in user space
	change := apply(t, h, object{"type": "annot.add", "annots": []object{
		{"page": turned, "kind": "highlight", "color": "#FFEE00", "text": "a\r\nb\u0000\tc", "quads": [][]int{{10, 20, 50, 20, 10, 32, 50, 32}, {10, 40, 90, 40, 10, 52, 90, 52}}},
		{"page": turned, "kind": "ink", "color": "#000000", "width": 4, "strokes": [][]int{{10, 20, 30, 60}, {12, 22}}},
		{"page": turned, "kind": "textbox", "color": "#000000", "fontSize": 12, "rect": []int{10, 20, 100, 30}, "text": "漢字", "fill": "#FFffFF", "border": 1.5, "borderColor": "#FF0000", "radius": 4.5},
	}})
	got := h.State().Pages[1].Added
	names := map[string]bool{}
	for i := range got {
		require.True(t, strings.HasPrefix(got[i].NM, NamePrefix))
		require.False(t, got[i].Foreign())
		names[got[i].NM] = true
		got[i].NM = ""
	}
	require.Len(t, names, 3)
	common := Annot{Author: "Ada", Created: testTime, Modified: testTime, Rotation: 1}
	highlight, ink, box := common, common, common
	// On this page a displayed point x, y is 10+y, 20+x in user space.
	highlight.ID, highlight.Kind, highlight.Color, highlight.Text = change.Created[0], Highlight, "#ffee00", "a\nb c"
	highlight.Quads = [][8]float64{{30, 30, 30, 70, 42, 30, 42, 70}, {50, 30, 50, 110, 62, 30, 62, 110}}
	highlight.Rect = [4]float64{30, 30, 62, 110}
	ink.ID, ink.Kind, ink.Color, ink.Width = change.Created[1], Ink, "#000000", 4
	ink.Strokes, ink.Rect = [][]float64{{30, 30, 70, 50}, {32, 32}}, [4]float64{28, 28, 72, 52}
	box.ID, box.Kind, box.Color, box.FontSize, box.Text = change.Created[2], TextBox, "#000000", 12, "漢字"
	box.Rect, box.Fill, box.Border, box.Padding = [4]float64{30, 30, 60, 130}, "#ffffff", 1.5, TextBoxPadding
	box.BorderColor, box.Radius = "#ff0000", 4.5
	require.Equal(t, []Annot{highlight, ink, box}, got)
}

func TestTheBorderHasTheTextColorUntilItGetsItsOwn(t *testing.T) {
	h := NewHistory(testState(1))
	id := apply(t, h, object{"type": "annot.add", "annots": []object{
		{"page": h.State().Pages[0].ID, "kind": "textbox", "color": "#AA0000", "fontSize": 12, "rect": []int{10, 20, 100, 30}, "text": "a", "border": 1},
	}}).Created[0]
	type look struct {
		color, border string
		radius        float64
	}
	check := func(want look) {
		t.Helper()
		a := h.State().Pages[0].Added[0]
		require.Equal(t, want, look{a.Color, a.BorderColor, a.Radius})
	}
	check(look{"#aa0000", "#aa0000", 0})
	apply(t, h, object{"type": "annot.update", "id": id, "color": "#0000ff"})
	check(look{"#0000ff", "#aa0000", 0})
	apply(t, h, object{"type": "annot.update", "id": id, "borderColor": "#00BB00", "radius": 6})
	check(look{"#0000ff", "#00bb00", 6})
	apply(t, h, object{"type": "annot.update", "id": id, "border": 0, "text": "b"})
	check(look{"#0000ff", "#00bb00", 6})
	h.Undo()
	h.Undo()
	check(look{"#0000ff", "#aa0000", 0})
	h.Redo()
	check(look{"#0000ff", "#00bb00", 6})
}

func TestBlankTextBoxesThatAlreadyExistKeepWorking(t *testing.T) {
	t.Run("in the file", func(t *testing.T) {
		blank := []FileAnnot{{Annot{Kind: TextBox, Rect: [4]float64{20, 30, 60, 50}, Color: "#000000", FontSize: 12, Text: " "}, -1}}
		state := testState(1)
		id := fileID(state.Pages[0].ID, 0)
		for name, fields := range map[string]string{
			"moved":               `"annot.update","id":"` + id + `","move":[5,5]`,
			"resized":             `"annot.update","id":"` + id + `","rect":[1,1,50,50]`,
			"resized, still bare": `"annot.update","id":"` + id + `","rect":[1,1,50,50],"text":""`,
			"filled in":           `"annot.update","id":"` + id + `","text":"a"`,
			"deleted":             `"annot.delete","ids":["` + id + `"]`,
		} {
			t.Run(name, func(t *testing.T) {
				env := testEnv(state)
				env.Annots = func(*Page) ([]FileAnnot, error) { return blank, nil }
				op, err := Decode([]byte(`{"type":`+fields+`}`), env)
				require.NoError(t, err)
				change, err := NewHistory(state).Apply(op)
				require.NoError(t, err)
				require.Len(t, change.AnnotPages, 1)
			})
		}
	})
	t.Run("in a record", func(t *testing.T) {
		// Decode refuses an empty text box, a record may still hold one.
		base := testState(1)
		page := base.Pages[0].ID
		h := NewHistory(base)
		id := apply(t, h, object{"type": "annot.add", "annots": []object{
			{"page": page, "kind": "textbox", "color": "#000000", "fontSize": 12, "rect": []int{10, 20, 100, 30}, "text": "a"},
		}}).Created[0]
		added := h.State().Pages[0].Added[0]
		emptied := added
		emptied.Text = ""
		blank := emptied
		blank.ID = "a-blank"
		records := []Record{
			{Action: ActionApply, Op: &AnnotAdd{Annots: []PageAnnot{{page, added}}}},
			{Action: ActionApply, Op: &AnnotUpdate{Page: page, Annot: emptied, Look: true}},
			{Action: ActionUndo}, {Action: ActionRedo},
			{Action: ActionApply, Op: &AnnotAdd{Annots: []PageAnnot{{page, blank}}}},
		}
		repeated, err := Replay(t.Context(), base, records)
		require.NoError(t, err)
		require.Equal(t, id, repeated.State().Pages[0].Added[0].ID)
		require.Empty(t, repeated.State().Pages[0].Added[0].Text)
		require.Len(t, repeated.State().Pages[0].Added, 2)
		repeated.Undo()
		repeated.Undo()
		require.Equal(t, "a", repeated.State().Pages[0].Added[0].Text)
	})
}

// The note is at 5, 7 and 20 by 10 on the page as displayed. The page is 300 by 400 with its corner at
// 10, 20, so in user space the note is at
// not turned: x 10+5 to 10+25, y 420-17 to 420-7
// a quarter: x 10+7 to 10+17, y 20+5 to 20+25
// two: x 310-25 to 310-5, y 20+7 to 20+17
func TestNewAnnotationsOnPagesTurnedHere(t *testing.T) {
	upright, quarter, half := [4]float64{15, 403, 35, 413}, [4]float64{17, 25, 27, 45}, [4]float64{285, 27, 305, 37}
	for _, tt := range []struct {
		name  string
		index int
		own   int
		rects [][4]float64
	}{
		{"upright in the file", 0, 0, [][4]float64{quarter, upright, quarter}},
		{"turned in the file", 1, 1, [][4]float64{half, quarter, half}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := NewHistory(testState(2))
			page := h.State().Pages[tt.index]
			for i, by := range []int{90, 270, 90} {
				apply(t, h, object{"type": "pages.rotate", "pages": []string{page.ID}, "by": by})
				apply(t, h, object{"type": "annot.add", "annots": []object{{"page": page.ID, "kind": "note", "color": "#00ff00", "rect": []int{5, 7, 20, 10}}}})
				turned := h.State().Pages[tt.index]
				turns := []int{1, 0, 1}[i]
				require.Equal(t, turns, turned.Rotation)
				require.Equal(t, tt.rects[i], turned.Added[i].Rect)
				require.Equal(t, turns+tt.own, turned.Added[i].Rotation)
				width, height := turned.Size()
				require.Equal(t, (turns+tt.own)%2 == 1, width > height)
			}
		})
	}
}

func TestACommentOnAnAnnotationWithBrokenEntries(t *testing.T) {
	h := NewHistory(testState(1))
	page := h.State().Pages[0].ID
	apply(t, h, object{"type": "annot.update", "id": fileID(page, 2), "text": "b"})
	apply(t, h, object{"type": "annot.update", "id": fileID(page, 5), "text": "b"})
	reply, stamp := h.State().Pages[0].Changed[0].Annot, h.State().Pages[0].Changed[1].Annot
	require.Equal(t, time.Date(2020, 1, 1, 2, 0, 0, 0, time.UTC), reply.Created)
	require.Equal(t, "J\uFFFDrg", stamp.Author)
	require.Zero(t, stamp.Created)
}

func TestMovingAndResizingOnATurnedPage(t *testing.T) {
	h := NewHistory(testState(2))
	page := h.State().Pages[1]
	ink, box := fileID(page.ID, 6), fileID(page.ID, 4)
	apply(t, h, object{"type": "annot.update", "id": ink, "move": []int{5, 7}})
	apply(t, h, object{"type": "annot.update", "id": ink, "move": []int{5, 7}, "width": 4})
	apply(t, h, object{"type": "annot.update", "id": box, "rect": []int{10, 20, 100, 30}})

	page = h.State().Pages[1]
	require.Equal(t, []Override{
		{4, Annot{ID: box, Kind: TextBox, Rect: [4]float64{30, 30, 60, 130}, Color: "#000000", FontSize: 12, Text: "typed", Modified: testTime}, true},
		{6, Annot{ID: ink, Kind: Ink, Rect: [4]float64{22, 18, 46, 42}, Strokes: [][]float64{{24, 20, 44, 40}}, Color: "#112233", Width: 4, Modified: testTime}, true},
	}, page.Changed)
	require.Equal(t, [][]float64{{10, 10, 30, 30}}, fileAnnots[6].Strokes, "the original stays")
}

func TestChangedAndDeletedAnnotationsOfTheFile(t *testing.T) {
	t.Run("changed, then deleted", func(t *testing.T) {
		h := NewHistory(testState(1))
		page := h.State().Pages[0].ID
		id := func(i int) string { return fileID(page, i) }
		listed := func() (ids []string) {
			for _, a := range annotsOf(h.State().Pages[0]) {
				ids = append(ids, a.ID)
			}
			return ids
		}
		require.Equal(t, []string{id(0), id(2), id(3), id(4), id(5), id(6)}, listed())

		// A comment leaves the original in place, a color doesn't, and a comment after it changes nothing.
		apply(t, h, object{"type": "annot.update", "id": id(5), "text": "b"})
		apply(t, h, object{"type": "annot.update", "id": id(0), "color": "#ff0000"})
		apply(t, h, object{"type": "annot.update", "id": id(0), "text": "b"})
		added := apply(t, h, object{"type": "annot.add", "annots": []object{{"page": page, "kind": "note", "color": "#00ff00", "rect": []int{1, 1, 20, 20}}}}).Created[0]
		hide, draw := h.State().Pages[0].Layer()
		require.Equal(t, []int{0}, hide)
		require.Len(t, draw, 2)
		require.Equal(t, []string{id(0), "b", "#ff0000", added}, []string{draw[0].ID, draw[0].Text, draw[0].Color, draw[1].ID})

		apply(t, h, object{"type": "annot.delete", "ids": []string{id(4), id(0)}})
		require.Equal(t, []string{id(5), id(6), added}, listed())
		require.Equal(t, []int{0, 1, 2, 3, 4}, h.State().Pages[0].Deleted)
		hide, draw = h.State().Pages[0].Layer()
		require.Equal(t, []int{0, 1, 2, 3, 4}, hide)
		require.Len(t, draw, 1)

		apply(t, h, object{"type": "annot.delete", "ids": []string{added, id(5)}})
		require.Equal(t, []string{id(6)}, listed())
	})
	t.Run("deleted is gone", func(t *testing.T) {
		h := NewHistory(testState(1))
		id := fileID(h.State().Pages[0].ID, 0)
		reply := fileID(h.State().Pages[0].ID, 2)
		apply(t, h, object{"type": "annot.delete", "ids": []string{id}})
		for _, op := range []object{
			{"type": "annot.delete", "ids": []string{id}},
			{"type": "annot.update", "id": id, "text": "b"},
			{"type": "annot.update", "id": reply, "text": "b"},
		} {
			_, err := decode(t, h.State(), op)
			require.Equal(t, CodeNotFound, codeOf(err))
		}
	})
}

func TestPageOrder(t *testing.T) {
	tests := []struct {
		name   string
		op     string
		pages  []int
		target int
		want   string
	}{
		{"to the front, order kept", "pages.move", []int{3, 1}, 0, "BDACE"},
		{"to the end", "pages.move", []int{0, 2}, -1, "BDEAC"},
		{"before one of the moved", "pages.move", []int{1, 3}, 3, "ACBDE"},
		{"before the last", "pages.move", []int{0}, 4, "BCDAE"},
		{"delete", "pages.delete", []int{0, 4, 2}, -1, "BD"},
		{"insert at the start", "pages.insert", nil, -1, "??ABCDE"},
		{"insert after the second", "pages.insert", nil, 1, "AB??CDE"},
		{"insert at the end", "pages.insert", nil, 4, "ABCDE??"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := NewHistory(testState(5))
			letters := map[string]string{}
			for i, p := range h.State().Pages {
				letters[p.ID] = string(rune('A' + i))
			}
			target := any(nil)
			if tt.target >= 0 {
				target = h.State().Pages[tt.target].ID
			}
			op := object{"type": tt.op}
			switch tt.op {
			case "pages.insert":
				op["after"], op["from"] = target, object{"kind": "file", "path": "/tmp/other.pdf"}
			case "pages.move":
				op["before"] = target
			}
			var ids []string
			for _, i := range tt.pages {
				ids = append(ids, h.State().Pages[i].ID)
			}
			if ids != nil {
				op["pages"] = ids
			}
			apply(t, h, op)
			order := ""
			for _, p := range h.State().Pages {
				letter, ok := letters[p.ID]
				if !ok {
					letter = "?"
				}
				order += letter
			}
			require.Equal(t, tt.want, order)
		})
	}
}

func TestBlankPageTakesTheSizeOfThePageBefore(t *testing.T) {
	h := NewHistory(testState(2))
	first := h.State().Pages[0].ID
	apply(t, h, object{"type": "pages.rotate", "pages": []string{first}, "by": 90})
	blank := func(after any, from object) Box {
		from["kind"] = "blank"
		id := apply(t, h, object{"type": "pages.insert", "after": after, "from": from}).Created[0]
		return h.State().Page(id).Box
	}
	require.Equal(t, Box{400, 300}, blank(first, object{}))
	require.Equal(t, A4, blank(nil, object{}))
	require.Equal(t, Box{100, 200}, blank(first, object{"size": []int{100, 200}}))

	odd := testState(1)
	page := *odd.Pages[0]
	page.Box = Box{1, 20000}
	h = NewHistory(&State{Pages: []*Page{&page}, Meta: odd.Meta})
	require.Equal(t, Box{3, 14400}, blank(page.ID, object{}))
}

func TestRefusedInput(t *testing.T) {
	s := testState(2)
	p1, p2 := s.Pages[0].ID, s.Pages[1].ID
	add := func(change object) object {
		annot := object{"page": p1, "kind": "note", "color": "#00ff00", "rect": []int{1, 1, 20, 20}}
		for k, v := range change {
			annot[k] = v
			if v == nil {
				delete(annot, k)
			}
		}
		return object{"type": "annot.add", "annots": []object{annot}}
	}
	update := func(index int, key string, value any) object {
		return object{"type": "annot.update", "id": fileID(p1, index), key: value}
	}
	ink := func(strokes any) object {
		return add(object{"kind": "ink", "rect": nil, "width": 2, "strokes": strokes})
	}
	quad := []int{1, 2, 3, 4, 5, 6, 7, 8}
	highlight := func(quads any) object { return add(object{"kind": "highlight", "rect": nil, "quads": quads}) }
	tests := []struct {
		name string
		op   object
		code string
	}{
		{"every page deleted", object{"type": "pages.delete", "pages": []string{p2, p1}}, CodeLastPage},
		{"unknown page deleted", object{"type": "pages.delete", "pages": []string{"p0"}}, CodeNotFound},
		{"no page deleted", object{"type": "pages.delete", "pages": []string{}}, CodeInvalid},
		{"page twice", object{"type": "pages.delete", "pages": []string{p1, p1}}, CodeInvalid},
		{"page as a number", object{"type": "pages.delete", "pages": []int{1}}, CodeInvalid},
		{"pages as a string", object{"type": "pages.delete", "pages": p1}, CodeInvalid},
		{"unknown field", object{"type": "pages.delete", "pages": []string{p1}, "force": true}, CodeInvalid},
		{"unknown type", object{"type": "pages.burn"}, CodeInvalid},
		{"no type", object{"pages": []string{p1}}, CodeInvalid},
		{"moved before an unknown page", object{"type": "pages.move", "pages": []string{p1}, "before": "p0"}, CodeNotFound},
		{"moved to nowhere", object{"type": "pages.move", "pages": []string{p1}}, CodeInvalid},
		{"turned by 45", object{"type": "pages.rotate", "pages": []string{p1}, "by": 45}, CodeInvalid},
		{"turned by 0", object{"type": "pages.rotate", "pages": []string{p1}, "by": 0}, CodeInvalid},
		{"inserted after an unknown page", object{"type": "pages.insert", "after": "p0", "from": object{"kind": "blank"}}, CodeNotFound},
		{"inserted nowhere", object{"type": "pages.insert", "from": object{"kind": "blank"}}, CodeInvalid},
		{"inserted from nothing", object{"type": "pages.insert", "after": nil}, CodeInvalid},
		{"inserted from no path", object{"type": "pages.insert", "after": nil, "from": object{"kind": "file"}}, CodeInvalid},
		{"blank page from a path", object{"type": "pages.insert", "after": nil, "from": object{"kind": "blank", "path": "/x"}}, CodeInvalid},
		{"blank page without height", object{"type": "pages.insert", "after": nil, "from": object{"kind": "blank", "size": []int{10, 0}}}, CodeInvalid},
		{"tiny blank page", object{"type": "pages.insert", "after": nil, "from": object{"kind": "blank", "size": []float64{2.9, 10}}}, CodeInvalid},
		{"inserted after an empty id", object{"type": "pages.insert", "after": "", "from": object{"kind": "blank"}}, CodeInvalid},
		{"moved before an empty id", object{"type": "pages.move", "pages": []string{p1}, "before": ""}, CodeInvalid},
		{"huge blank page", object{"type": "pages.insert", "after": nil, "from": object{"kind": "blank", "size": []int{10, 20000}}}, CodeInvalid},
		{"nothing set", object{"type": "meta.set"}, CodeInvalid},
		{"title as a list", object{"type": "meta.set", "title": []string{"a"}}, CodeInvalid},
		{"long title", object{"type": "meta.set", "title": strings.Repeat("a", maxTextBytes+1)}, CodeInvalid},

		{"on an unknown page", add(object{"page": "p0"}), CodeNotFound},
		{"unknown kind", add(object{"kind": "stamp"}), CodeInvalid},
		{"kind other", add(object{"kind": "other"}), CodeInvalid},
		{"no color", add(object{"color": nil}), CodeInvalid},
		{"color name", add(object{"color": "red"}), CodeInvalid},
		{"no rect", add(object{"rect": nil}), CodeInvalid},
		{"short rect", add(object{"rect": []int{1, 1, 20}}), CodeInvalid},
		{"flat rect", add(object{"rect": []int{1, 1, 20, 0}}), CodeInvalid},
		{"rect as a word", add(object{"rect": []any{1, 1, 20, "NaN"}}), CodeInvalid},
		{"far away", add(object{"rect": []float64{1e7, 1, 20, 20}}), CodeInvalid},
		{"note with a width", add(object{"width": 2}), CodeInvalid},
		{"text box without a font size", add(object{"kind": "textbox", "text": "a"}), CodeInvalid},
		{"long text box", add(object{"kind": "textbox", "fontSize": 12, "text": strings.Repeat("ß", maxTextBoxRunes+1)}), CodeInvalid},
		{"background by name", add(object{"kind": "textbox", "fontSize": 12, "text": "a", "fill": "white"}), CodeInvalid},
		{"border of no width", add(object{"kind": "textbox", "fontSize": 12, "text": "a", "border": -1}), CodeInvalid},
		{"text box without text", add(object{"kind": "textbox", "fontSize": 12}), CodeInvalid},
		{"text box of white space", add(object{"kind": "textbox", "fontSize": 12, "text": " \n"}), CodeInvalid},
		{"border color by name", add(object{"kind": "textbox", "fontSize": 12, "text": "a", "borderColor": "red"}), CodeInvalid},
		{"border without a color", add(object{"kind": "textbox", "fontSize": 12, "text": "a", "borderColor": ""}), CodeInvalid},
		{"corners turned inside out", add(object{"kind": "textbox", "fontSize": 12, "text": "a", "radius": -1}), CodeInvalid},
		{"endless corners", add(object{"kind": "textbox", "fontSize": 12, "text": "a", "radius": maxPageSide + 1}), CodeInvalid},
		{"note with a border color", add(object{"borderColor": "#ffffff"}), CodeInvalid},
		{"note with square corners", add(object{"radius": 0}), CodeInvalid},
		{"note with a background", add(object{"fill": "#ffffff"}), CodeInvalid},
		{"note with no background", add(object{"fill": ""}), CodeInvalid},
		{"note with a border", add(object{"border": 0}), CodeInvalid},
		{"highlight with a rect", add(object{"kind": "highlight", "quads": [][]int{quad}}), CodeInvalid},
		{"highlight without quads", highlight([][]int{}), CodeInvalid},
		{"highlight without area", highlight([][]int{{1, 2, 9, 2, 1, 2, 9, 2}, {1, 5, 9, 5, 1, 5, 9, 5}}), CodeInvalid},
		{"short quad", highlight([][]int{quad[:6]}), CodeInvalid},
		{"drawing without strokes", ink([][]int{}), CodeInvalid},
		{"empty stroke", ink([][]int{{}}), CodeInvalid},
		{"half a point", ink([][]int{{1, 2, 3}}), CodeInvalid},
		{"too many points", ink([][]int{make([]int, 2*maxPoints+2)}), CodeInvalid},
		{"too many strokes", ink(slicesOf(make([]int, 2), maxPoints+1)), CodeInvalid},
		{"nothing added", object{"type": "annot.add", "annots": []object{}}, CodeInvalid},

		{"unknown annotation", object{"type": "annot.update", "id": "a0", "text": "b"}, CodeNotFound},
		{"annotation past the last", update(len(fileAnnots), "text", "b"), CodeNotFound},
		{"popup", update(1, "text", "b"), CodeNotFound},
		{"unknown page cleared", object{"type": "annot.clear", "page": "p0"}, CodeNotFound},
		{"unknown kind cleared", object{"type": "annot.clear", "kind": "link"}, CodeInvalid},
		{"unknown annotation deleted", object{"type": "annot.delete", "ids": []string{"a0"}}, CodeNotFound},
		{"nothing updated", object{"type": "annot.update", "id": fileID(p1, 0)}, CodeInvalid},
		{"highlight moved", update(0, "move", []int{1, 1}), CodeInvalid},
		{"note resized", update(2, "rect", []int{1, 1, 9, 9}), CodeInvalid},
		{"note with a font size", update(2, "fontSize", 12), CodeInvalid},
		{"text box with a width", update(4, "width", 2), CodeInvalid},
		{"text box with a background by name", update(4, "fill", "white"), CodeInvalid},
		{"text box with a border of no width", update(4, "border", -1), CodeInvalid},
		{"note given a background", update(2, "fill", "#ffffff"), CodeInvalid},
		{"note given a border", update(2, "border", 1), CodeInvalid},
		{"text box turned", update(4, "turns", 1), CodeInvalid},
		{"text box emptied", update(4, "text", ""), CodeInvalid},
		{"text box left with white space", update(4, "text", " \t\r\n\u00a0"), CodeInvalid},
		{"text box with a border color by name", update(4, "borderColor", "red"), CodeInvalid},
		{"text box with endless corners", update(4, "radius", 1e300), CodeInvalid},
		{"note given a border color", update(2, "borderColor", "#ffffff"), CodeInvalid},
		{"note given round corners", update(2, "radius", 4), CodeInvalid},
		{"text box turned inside out", update(4, "rect", []int{1, 1, -9, 9}), CodeInvalid},
		{"text box without area", update(4, "rect", []float64{1, 1, 1e-30, 9}), CodeInvalid},
		{"stamp colored", update(5, "color", "#000000"), CodeInvalid},
		{"drawing without a width", update(6, "width", 0), CodeInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			op, err := decode(t, s, tt.op)
			require.Equal(t, tt.code, codeOf(err), "%v", err)
			require.Nil(t, op)
		})
	}

	_, err := NewAnnotAdd(testEnv(s), []PageAnnot{{p1, Annot{Kind: Highlight, Color: "#ffee00", Quads: [][8]float64{{0, 9, 9, 9, 0, 0, 9, 0}, {math.NaN()}}}}})
	require.Equal(t, CodeInvalid, codeOf(err))

	full := testState(maxPages - 1)
	_, err = decode(t, full, object{"type": "pages.insert", "after": nil, "from": object{"kind": "file", "path": "/x"}})
	require.Equal(t, CodeTooMany, codeOf(err))
}

func slicesOf(item []int, count int) [][]int {
	list := make([][]int, count)
	for i := range list {
		list[i] = item
	}
	return list
}

func TestClearingRemovesWhatFitsAndNothingElse(t *testing.T) {
	t.Run("what fits", func(t *testing.T) {
		const popup, reply, deeper, box, stamp, ink = 1, 2, 3, 4, 5, 6
		tests := []struct {
			name  string
			op    object
			count int
			// indexes in the file that are deleted on the first and the second page
			first, second []int
			added         int
		}{
			{"drawings of a page", object{"page": 0, "kind": "ink"}, 2, []int{ink}, nil, 1},
			{"all drawings", object{"kind": "ink"}, 3, []int{ink}, []int{ink}, 1},
			{"a highlight takes its popup and replies along", object{"page": 1, "kind": "highlight"}, 1, nil, []int{0, popup, reply, deeper}, 2},
			{"everything on a page", object{"page": 0}, 6, []int{0, popup, reply, deeper, box, stamp, ink}, nil, 0},
			{"everything", object{}, 10, []int{0, popup, reply, deeper, box, stamp, ink}, []int{0, popup, reply, deeper, box, stamp, ink}, 0},
			{"nothing there", object{"kind": "underline"}, 0, nil, nil, 2},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				h := NewHistory(testState(2))
				p1, p2 := h.State().Pages[0].ID, h.State().Pages[1].ID
				apply(t, h, object{"type": "annot.add", "annots": []object{
					{"page": p1, "kind": "ink", "color": "#000000", "width": 2, "strokes": [][]int{{1, 1, 9, 9}}},
					{"page": p1, "kind": "note", "color": "#00ff00", "rect": []int{10, 10, 20, 20}},
				}})
				before := h.State()
				tt.op["type"] = "annot.clear"
				if index, ok := tt.op["page"].(int); ok {
					tt.op["page"] = before.Pages[index].ID
				}
				op, err := decode(t, before, tt.op)
				require.NoError(t, err)
				require.Equal(t, tt.count, op.(*AnnotDelete).Matched())
				_, err = h.Apply(op)
				require.NoError(t, err)
				require.Equal(t, tt.first, h.State().Page(p1).Deleted)
				require.Equal(t, tt.second, h.State().Page(p2).Deleted)
				require.Len(t, h.State().Page(p1).Added, tt.added)
				if tt.count == 0 {
					require.Same(t, before, h.State(), "no step to undo")
					return
				}
				_, ok := h.Undo()
				require.True(t, ok)
				require.Same(t, before, h.State(), "one step")
			})
		}
	})
	t.Run("pages that cannot be read", func(t *testing.T) {
		s := testState(2)
		env := testEnv(s)
		read := env.Annots
		env.Annots = func(p *Page) ([]FileAnnot, error) {
			if p == s.Pages[0] {
				return nil, errors.New("broken")
			}
			return read(p)
		}
		op, err := Decode([]byte(`{"type":"annot.clear","kind":"ink"}`), env)
		require.NoError(t, err)
		require.Equal(t, []AnnotRef{{Page: s.Pages[1].ID, ID: fileID(s.Pages[1].ID, 6)}}, op.(*AnnotDelete).Annots)
		_, err = Decode([]byte(`{"type":"annot.clear","page":"`+s.Pages[0].ID+`"}`), env)
		require.ErrorContains(t, err, "broken")
		env.Annots = func(*Page) ([]FileAnnot, error) { return nil, errors.New("broken") }
		_, err = Decode([]byte(`{"type":"annot.clear"}`), env)
		require.ErrorContains(t, err, "broken")
	})
}
