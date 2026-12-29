package doc

import (
	"encoding/json/v2"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWhatLiesInARedactedAreaGoesWithIt(t *testing.T) {
	quad := func(l, b, r, t float64) [8]float64 { return [8]float64{l, t, r, t, l, b, r, b} }
	annots := []FileAnnot{
		{Annot{Kind: Redact, Rect: [4]float64{100, 100, 200, 112}, Quads: [][8]float64{quad(100, 100, 200, 112)}}, -1},
		{Annot{Rect: [4]float64{110, 101, 150, 110}}, -1}, // a link or a field in the area
		{Annot{Rect: [4]float64{110, 88, 150, 101}}, -1},  // one of the line below
		{Annot{Rect: [4]float64{110, 111, 150, 124}}, -1}, // and above
		{Annot{Kind: Note, Rect: [4]float64{190, 105, 210, 125}}, -1},
		{Annot{Rect: [4]float64{300, 300, 400, 400}}, 4},              // its popup
		{Annot{Kind: Note, Rect: [4]float64{300, 300, 310, 310}}, 4},  // an answer to it
		{Annot{Kind: Note, Rect: [4]float64{400, 300, 410, 310}}, -1}, // another note
		{Annot{Rect: [4]float64{100, 100, 200, 112}}, 7},              // whose popup covers the area
		{Annot{Kind: Highlight, Rect: [4]float64{50, 90, 300, 130}, Quads: [][8]float64{quad(50, 120, 300, 130), quad(50, 90, 90, 98)}}, -1},
		{Annot{Kind: Ink, Rect: [4]float64{0, 0, 10, 10}, Strokes: [][]float64{{1, 1, 9, 9}}, Width: 1, Color: "#112233"}, -1}, // moved into it below
		{Annot{Rect: [4]float64{150, 105, 150, 105}}, -1},                                                                      // without a size
	}
	s := testState(2)
	env := func() Env {
		e := testEnv(s)
		e.Annots = func(p *Page) ([]FileAnnot, error) {
			if p.Index == 0 {
				return annots, nil
			}
			return nil, nil
		}
		return e
	}
	do := func(op string) {
		t.Helper()
		decoded, err := Decode([]byte(op), env())
		require.NoError(t, err)
		next, change, err := decoded.Apply(s, &IDs{})
		require.NoError(t, err)
		require.True(t, change.Pages)
		s = next
	}
	page := s.Pages[0].ID
	do(`{"type":"annot.update","id":"` + fileID(page, 10) + `","move":[140,-100]}`)
	do(`{"type":"annot.add","annots":[{"page":"` + page + `","kind":"textbox","color":"#000000","fontSize":12,"rect":[100,300,60,20],"text":"over it"},
		{"page":"` + page + `","kind":"textbox","color":"#000000","fontSize":12,"rect":[100,20,60,20],"text":"apart"}]}`)
	do(`{"type":"redact.apply"}`)

	require.Equal(t, []int{0, 1, 4, 5, 6, 10, 11}, s.Pages[0].Deleted)
	require.Empty(t, s.Pages[0].Changed)
	require.Len(t, s.Pages[0].Added, 1)
	require.Equal(t, "apart", s.Pages[0].Added[0].Text)
	require.Equal(t, &Redacted{Areas: [][4]float64{{100, 100, 200, 112}}}, s.Pages[0].Redacted)
	require.Nil(t, s.Pages[1].Redacted)
}

func TestARedactionWithoutAPlaceIsRefused(t *testing.T) {
	s := testState(1)
	page := s.Pages[0].ID
	for name, op := range map[string]*RedactApply{
		"no page":      {},
		"no area":      {Pages: []RedactedPage{{Page: page}}},
		"empty":        {Pages: []RedactedPage{{Page: page, Redacted: Redacted{Areas: [][4]float64{{1, 1, 1, 9}}}}}},
		"not a number": {Pages: []RedactedPage{{Page: page, Redacted: Redacted{Areas: [][4]float64{{1, 1, math.NaN(), 9}}}}}},
		"far away":     {Pages: []RedactedPage{{Page: page, Redacted: Redacted{Areas: [][4]float64{{1, 1, 1e9, 9}}}}}},
		"too many":     {Pages: []RedactedPage{{Page: page, Redacted: Redacted{Areas: make([][4]float64, maxAreas+1)}}}},
		"unknown page": {Pages: []RedactedPage{{Page: "nope", Redacted: Redacted{Areas: [][4]float64{{1, 1, 9, 9}}}}}},
		"lost annotation": {Pages: []RedactedPage{{
			Page: page, Redacted: Redacted{Areas: [][4]float64{{1, 1, 9, 9}}}, Annots: []string{"a5"},
		}}},
	} {
		_, _, err := op.Apply(s, &IDs{})
		require.Error(t, err, name)
	}
	_, err := decode(t, s, object{"type": "redact.apply"})
	require.Equal(t, CodeInvalid, codeOf(err), "no marks")
	marked := object{"page": page, "kind": "redact", "quads": [][]float64{{10, 10, 50, 10, 10, 20, 50, 20}}}
	for key, value := range map[string]any{"text": "secret", "fill": "#000000", "width": 2, "rect": []float64{1, 1, 5, 5}} {
		item := object{key: value}
		for k, v := range marked {
			item[k] = v
		}
		_, err := decode(t, s, object{"type": "annot.add", "annots": []object{item}})
		require.Equal(t, CodeInvalid, codeOf(err), key)
	}
	h := NewHistory(s)
	apply(t, h, object{"type": "annot.add", "annots": []object{marked}})
	_, err = decode(t, h.State(), object{"type": "redact.apply", "picture": []string{"p1"}})
	require.Equal(t, CodeInvalid, codeOf(err), "a page without marks")
	apply(t, h, object{"type": "redact.apply", "picture": []string{page}})
	require.True(t, h.State().Pages[0].Redacted.Picture)
}

func TestARecordKeepsTheBlackBoxesAndOlderOnesHaveNone(t *testing.T) {
	area, box := [4]float64{10, 20, 60, 34}, [4]float64{12, 20, 63, 34}
	op := &RedactApply{Pages: []RedactedPage{{Page: "p1", Redacted: Redacted{
		Areas: [][4]float64{area}, Paint: []Painted{{Area: area, Black: box, Fill: &[3]uint8{255, 255, 255}}},
	}}}}
	line, err := json.Marshal(Record{Action: ActionApply, Op: op})
	require.NoError(t, err)
	var read Record
	require.NoError(t, json.Unmarshal(line, &read))
	page := read.Op.(*RedactApply).Pages[0]
	assert.Equal(t, [][4]float64{box}, page.Black())
	assert.Equal(t, [][4]float64{area}, page.Areas)
	page.Picture = true
	assert.Equal(t, [][4]float64{area}, page.Black(), "a picture would show the old letters beside a shorter box")

	old := `{"v":7,"action":"apply","type":"redact.apply","op":{"pages":[{"page":"p1","areas":[[10,20,60,34]]}]}}`
	require.NoError(t, json.Unmarshal([]byte(old), &read))
	assert.Equal(t, [][4]float64{area}, read.Op.(*RedactApply).Pages[0].Black())
}

func TestABlackBoxWithoutItsAreaIsRefused(t *testing.T) {
	area := [4]float64{10, 20, 60, 34}
	page := Redacted{Areas: [][4]float64{area}, Paint: []Painted{{Area: [4]float64{10, 40, 60, 54}, Black: area}}}
	assert.Error(t, page.check())
}
