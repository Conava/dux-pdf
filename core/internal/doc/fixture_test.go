package doc

import (
	"encoding/json/v2"
	"errors"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pathname"
)

var testTime = time.Date(2026, 12, 22, 10, 30, 0, 0, time.UTC)

func codeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code()
	}
	return ""
}

// The stamp's author and both dates have no JSON form.
var fileAnnots = []FileAnnot{
	{Annot{Kind: Highlight, Rect: [4]float64{20, 30, 60, 40}, Quads: [][8]float64{{20, 40, 60, 40, 20, 30, 60, 30}}, Color: "#ffee00"}, -1},
	{Annot{Rect: [4]float64{0, 0, 9, 9}}, 0},
	{Annot{Kind: Note, Rect: [4]float64{20, 30, 40, 50}, Text: "re\rply\xff", Created: time.Date(2020, 1, 2, 3, 0, 0, 0, time.FixedZone("", 25*3600))}, 0},
	{Annot{Kind: Note, Rect: [4]float64{20, 30, 40, 50}, Text: "reply to the reply"}, 2},
	{Annot{Kind: TextBox, Rect: [4]float64{50, 50, 150, 90}, Color: "#000000", FontSize: 12, Text: "typed"}, -1},
	{Annot{Kind: Other, Rect: [4]float64{0, 0, 30, 30}, Author: "J\xf6rg", Created: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}, -1},
	{Annot{Kind: Ink, Rect: [4]float64{8, 8, 32, 32}, Strokes: [][]float64{{10, 10, 30, 30}}, Color: "#112233", Width: 2}, -1},
}

// The corner of the crop box is at 10, 20, and every second page is turned by its file.
func testState(pages int) *State { return testStateWith(nil, pages) }

func testStateWith(ids []string, pages int) *State {
	boxes := make([]Box, pages)
	for i := range boxes {
		boxes[i] = Box{300, 400}
		if i%2 == 1 {
			boxes[i] = Box{400, 300}
		}
	}
	s, err := NewState("file", boxes, Meta{Title: "Old title"}, ids)
	if err != nil {
		panic(err)
	}
	return s
}

func testEnv(s *State) Env {
	return Env{
		State:      s,
		Author:     "Ada",
		Now:        testTime,
		TextHeight: func(a *Annot) (float64, error) { return 16 * float64(1+strings.Count(a.Text, "\n")), nil },
		Box: func(p *Page) ([4]float64, int, error) {
			return [4]float64{10, 20, 310, 420}, p.Index % 2, nil
		},
		Annots: func(p *Page) ([]FileAnnot, error) {
			if p.Source == KindBlank {
				return nil, nil
			}
			return fileAnnots, nil
		},
		Insert: func(from InsertFrom) (Insertion, error) {
			if from.Kind == KindBlank {
				return Insertion{Source: KindBlank, Origin: Origin{Kind: KindBlank}, Pages: []SourcePage{{0, from.Size}}}, nil
			}
			return Insertion{
				Source: "other",
				Origin: Origin{Kind: KindFile, Path: pathname.Path(from.Path), SHA256: "ab12", Range: from.Range},
				Pages:  []SourcePage{{0, Box{300, 400}}, {3, Box{400, 300}}},
			}, nil
		},
	}
}

type object = map[string]any

func decode(t testing.TB, s *State, op object) (Operation, error) {
	t.Helper()
	raw, err := json.Marshal(op)
	require.NoError(t, err)
	return Decode(raw, testEnv(s))
}

func apply(t testing.TB, h *History, op object) Change {
	t.Helper()
	decoded, err := decode(t, h.State(), op)
	require.NoError(t, err)
	change, err := h.Apply(decoded)
	require.NoError(t, err)
	return change
}

// fileID is the id of the i-th annotation in the page's file, also of one that isn't listed.
func fileID(page string, i int) string {
	listed := (&Page{ID: page}).Annots(fileAnnots)
	return strings.TrimSuffix(listed[0].ID, "0") + strconv.Itoa(i)
}

func annotsOf(p *Page) []Annot {
	originals, _ := testEnv(nil).Annots(p)
	return p.Annots(originals)
}

func snapshot(t testing.TB, s *State) string {
	t.Helper()
	raw, err := json.Marshal(s)
	require.NoError(t, err)
	return string(raw)
}

// randomOp may be one that has to be refused, such as deleting every page.
func randomOp(rng *rand.Rand, s *State) object {
	ids := make([]string, len(s.Pages))
	for i, p := range s.Pages {
		ids[i] = p.ID
	}
	page := s.Pages[rng.IntN(len(s.Pages))]
	some := slices.Clone(ids)
	rng.Shuffle(len(some), func(i, j int) { some[i], some[j] = some[j], some[i] })
	some = some[:1+rng.IntN(min(3, len(some)))]
	number := func() float64 { return 1 + 99*rng.Float64() }

	switch rng.IntN(8) {
	case 0:
		items := []object{
			{"page": page.ID, "kind": "highlight", "color": "#FFEE00", "text": "why?", "quads": [][]float64{
				{number(), number(), number(), number(), number(), number(), number(), number()},
			}},
			{"page": page.ID, "kind": "note", "color": "#00ff00", "rect": []float64{number(), number(), 20, 20}},
			{"page": page.ID, "kind": "ink", "color": "#0000ff", "width": number(), "strokes": [][]float64{{number(), number(), number(), number()}}},
			{"page": some[0], "kind": "textbox", "color": "#000000", "fontSize": 12, "rect": []float64{5, 5, number(), number()}, "text": "漢字\nßé", "fill": "#ffffff", "border": number(), "borderColor": "#00ff00", "radius": number()},
		}
		return object{"type": "annot.add", "annots": items[:1+rng.IntN(len(items))]}
	case 1, 2:
		annots := annotsOf(page)
		if len(annots) == 0 {
			break
		}
		annot := annots[rng.IntN(len(annots))]
		switch rng.IntN(9) {
		case 0, 1:
			return object{"type": "annot.delete", "ids": []string{annot.ID}}
		case 2:
			return object{"type": "annot.clear", "page": page.ID, "kind": annot.Kind}
		}
		op := object{"type": "annot.update", "id": annot.ID, "text": "changed"}
		if annot.Can().Move {
			op["move"] = []float64{number(), number()}
		}
		if annot.Can().Color && rng.IntN(2) == 0 {
			op["color"] = "#123456"
		}
		if annot.Kind == TextBox && rng.IntN(2) == 0 {
			op["fill"], op["border"] = []string{"", "#ffffff"}[rng.IntN(2)], rng.IntN(3)
			op["borderColor"], op["radius"] = []string{"#ff0000", "#0000ff"}[rng.IntN(2)], rng.IntN(3)
		}
		return op
	case 3:
		return object{"type": "pages.delete", "pages": some}
	case 4:
		before := any(ids[rng.IntN(len(ids))])
		if rng.IntN(4) == 0 {
			before = nil
		}
		return object{"type": "pages.move", "pages": some, "before": before}
	case 5:
		return object{"type": "pages.rotate", "pages": some, "by": 90 * (1 + rng.IntN(3))}
	case 6:
		from := object{"kind": "blank"}
		if rng.IntN(2) == 0 {
			from = object{"kind": "file", "path": "/tmp/other.pdf", "range": "1,4"}
		}
		return object{"type": "pages.insert", "after": page.ID, "from": from}
	}
	return object{"type": "meta.set", "title": "New title", "keywords": string(rune('a' + rng.IntN(26)))}
}
