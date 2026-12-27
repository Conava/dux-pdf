package session

import (
	"bytes"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// fileBox is the dictionary of the first annotation of a saved file, as other apps find it.
func fileBox(t *testing.T, path string) types.Dict {
	t.Helper()
	// without validation, which knows no list as the /LE of a text box
	read, err := api.ReadContext(t.Context(), bytes.NewReader(contents(t, path)), model.NewDefaultConfiguration())
	require.NoError(t, err)
	require.NoError(t, read.EnsurePageCount())
	page, _, _, err := read.PageDict(t.Context(), 1, false)
	require.NoError(t, err)
	list, err := read.DereferenceArray(page["Annots"])
	require.NoError(t, err)
	d, err := read.DereferenceDict(list[0])
	require.NoError(t, err)
	return d
}

// entry is an entry of the box in PDF syntax, "" for none.
func entry(t *testing.T, d types.Dict, key string) string {
	t.Helper()
	if d[key] == nil {
		return ""
	}
	return d[key].PDFString()
}

func numbersOf(t *testing.T, d types.Dict, key string) []float64 {
	t.Helper()
	list, _ := d[key].(types.Array)
	var numbers []float64
	for _, o := range list {
		switch n := o.(type) {
		case types.Integer:
			numbers = append(numbers, float64(n))
		case types.Float:
			numbers = append(numbers, float64(n))
		}
	}
	return numbers
}

const moveBox = `{"type":"annot.update","id":"P0a0","move":[10,20],"color":"#800000"}`

type keptCallout struct {
	tip, knee *[2]float64
	ending    string
	cloud     float64
}

func keptBy(a doc.Annot) keptCallout {
	return keptCallout{a.Tip, a.Extra().Knee, a.Extra().Ending, a.Extra().Cloud}
}

// assertKept allows for the thousandths that a point is saved in.
func assertKept(t *testing.T, want keptCallout, a doc.Annot, what string) {
	t.Helper()
	got := keptBy(a)
	assert.Equal(t, []any{want.ending, want.cloud}, []any{got.ending, got.cloud}, what)
	for i, pair := range [][2]*[2]float64{{want.tip, got.tip}, {want.knee, got.knee}} {
		require.Equal(t, pair[0] == nil, pair[1] == nil, "%s: point %d", what, i)
		if pair[0] != nil {
			assert.InDeltaSlice(t, pair[0][:], pair[1][:], 0.01, what)
		}
	}
}

func TestAnEditedCalloutOfAnotherAppKeepsItsBendEndingAndCloud(t *testing.T) {
	st := saveStore(t)
	tip, knee := &[2]float64{40, 150}, &[2]float64{60, 230}
	bent := []float64{40, 250, 60, 170}
	for name, file := range map[string]struct {
		box     pdftest.CalloutBox
		want    keptCallout
		callout []float64 // on the page, y down
		written string    // LE in the saved file
		points  int       // numbers of CL after the edit
	}{
		"bent":             {pdftest.CalloutBox{Line: pdftest.CalloutLine}, keptCallout{tip, knee, "", 0}, bent, "", 6},
		"bent, no AP":      {pdftest.CalloutBox{Line: pdftest.CalloutLine, NoAP: true}, keptCallout{tip, knee, "", 0}, bent, "", 6},
		"straight":         {pdftest.CalloutBox{Line: pdftest.CalloutStraight}, keptCallout{tip, nil, "", 0}, bent[:2], "", 4},
		"straight, no AP":  {pdftest.CalloutBox{Line: pdftest.CalloutStraight, NoAP: true}, keptCallout{tip, nil, "", 0}, bent[:2], "", 4},
		"ending as a name": {pdftest.CalloutBox{Line: pdftest.CalloutStraight, Ending: "/ClosedArrow"}, keptCallout{tip, nil, "ClosedArrow", 0}, bent[:2], "/ClosedArrow", 4},
		"ending in a list": {pdftest.CalloutBox{Line: pdftest.CalloutLine, Ending: "[/Diamond/None]", NoAP: true}, keptCallout{tip, knee, "Diamond", 0}, bent, "[/Diamond/None]", 6},
		"unknown ending":   {pdftest.CalloutBox{Line: pdftest.CalloutLine, Ending: "/Wiggle"}, keptCallout{tip, knee, "Wiggle", 0}, bent, "/Wiggle", 6},
		"cloud":            {pdftest.CalloutBox{Cloud: 1}, keptCallout{nil, nil, "", 1}, nil, "", 0},
		"cloud, no AP":     {pdftest.CalloutBox{Cloud: 2, NoAP: true}, keptCallout{nil, nil, "", 2}, nil, "", 0},
		"all of it":        {pdftest.CalloutBox{Line: pdftest.CalloutLine, Ending: "/OpenArrow", Cloud: 1}, keptCallout{tip, knee, "OpenArrow", 1}, bent, "/OpenArrow", 6},
		"all of it, no AP": {pdftest.CalloutBox{Line: pdftest.CalloutLine, Ending: "/OpenArrow", Cloud: 1, NoAP: true}, keptCallout{tip, knee, "OpenArrow", 1}, bent, "/OpenArrow", 6},
	} {
		t.Run(name, func(t *testing.T) {
			s := openEditing(t, st, pdftest.Callout(file.box), "")
			check := func(what string, box [4]float64) {
				t.Helper()
				got := firstAnnot(t, st, s)
				assertKept(t, file.want, stored(t, s), what)
				assert.InDeltaSlice(t, file.callout, got.Callout, 0.01, what)
				assert.Equal(t, []any{file.want.ending, file.want.cloud}, []any{got.Ending, got.Cloud}, what)
				assert.Equal(t, []any{"#ffff00", 2.0, 4.0}, []any{*got.Fill, *got.Border, *got.Padding}, what)
				assert.InDeltaSlice(t, box[:], got.Rect[:], 0.02, what)
			}
			check("as another app wrote it", [4]float64{105, 145, 150, 50})

			edit(t, s, moveBox)
			check("moved", [4]float64{115, 165, 150, 50})
			path := save(t, s, SaveOptions{}).Path

			d := fileBox(t, path)
			assert.Equal(t, file.written, entry(t, d, "LE"), "LE")
			line := numbersOf(t, d, "CL")
			require.Len(t, line, file.points)
			if file.want.tip != nil {
				assert.Equal(t, []float64{40, 150}, line[:2])
				assert.Equal(t, []float64{111, 210}, line[len(line)-2:], "the side that faces the knee")
				assert.Equal(t, "FreeTextCallout", strings.TrimPrefix(entry(t, d, "IT"), "/"))
			}
			if file.want.knee != nil {
				assert.Equal(t, []float64{60, 230}, line[2:4])
			}
			if file.want.cloud > 0 {
				be, _ := d["BE"].(types.Dict)
				assert.Equal(t, "/C", entry(t, be, "S"))
				// RD leads from Rect to the box the cloud is drawn around.
				rect, rd := numbersOf(t, d, "Rect"), numbersOf(t, d, "RD")
				require.Len(t, rd, 4)
				assert.InDeltaSlice(t, []float64{110, 180, 270, 240}, []float64{rect[0] + rd[0], rect[1] + rd[3], rect[2] - rd[2], rect[3] - rd[1]}, 0.02)
			}
			assert.Equal(t, "[0 1 0]", entry(t, d, "IC"))

			s = reopened(t, st, path)
			check("reopened", [4]float64{115, 165, 150, 50})
			edit(t, s, `{"type":"annot.update","id":"P0a0","color":"#008000"}`)
			check("changed again", [4]float64{115, 165, 150, 50})
			again := save(t, s, SaveOptions{}).Path
			assert.Equal(t, line, numbersOf(t, fileBox(t, again), "CL"))
			s = reopened(t, st, again)
			check("reopened again", [4]float64{115, 165, 150, 50})
		})
	}
}

func TestAKneeUnderItsBoxIsNotDrawnButKept(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Callout(pdftest.CalloutBox{Line: pdftest.CalloutLine, Ending: "/OpenArrow"}), "")
	// The box goes over the knee at [60 230].
	edit(t, s, `{"type":"annot.update","id":"P0a0","move":[-50,0]}`)
	path := save(t, s, SaveOptions{}).Path
	assert.Equal(t, []float64{40, 150, 130, 201}, numbersOf(t, fileBox(t, path), "CL"), "straight to the side that faces the tip")

	s = reopened(t, st, path)
	edit(t, s, `{"type":"annot.update","id":"P0a0","move":[50,0]}`)
	line := numbersOf(t, fileBox(t, save(t, s, SaveOptions{}).Path), "CL")
	assert.Equal(t, []float64{40, 150, 60, 230, 101, 230}, line)
}

func TestAResizedCalloutLeadsToTheSideThatFacesItsKnee(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Callout(pdftest.CalloutBox{Line: pdftest.CalloutLine}), "")
	// below the knee, which now faces its top
	edit(t, s, `{"type":"annot.update","id":"P0a0","rect":[45,185,150,50]}`)
	line := numbersOf(t, fileBox(t, save(t, s, SaveOptions{}).Path), "CL")
	assert.Equal(t, []float64{40, 150, 60, 230, 120, 219}, line)
}

func TestAHiddenLineKeepsItsEnding(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Callout(pdftest.CalloutBox{Line: pdftest.CalloutStraight, Ending: "/Circle"}), "")
	// The box goes over the tip.
	edit(t, s, `{"type":"annot.update","id":"P0a0","move":[-80,80]}`)
	path := save(t, s, SaveOptions{}).Path
	assert.Empty(t, numbersOf(t, fileBox(t, path), "CL"))
	s = reopened(t, st, path)
	assert.Equal(t, "Circle", stored(t, s).Extras.Ending)
	edit(t, s, `{"type":"annot.update","id":"P0a0","move":[80,-80]}`)
	d := fileBox(t, save(t, s, SaveOptions{}).Path)
	assert.Equal(t, "/Circle", entry(t, d, "LE"))
	assert.Len(t, numbersOf(t, d, "CL"), 4)
}

// Poppler draws it from the entries alone when there is no drawing.
func TestCalloutsStayThroughCopiesTurnsCrashesAndPrinting(t *testing.T) {
	file := pdftest.Callout(pdftest.CalloutBox{Line: pdftest.CalloutLine, Ending: "/ClosedArrow", Cloud: 1, Page: "/CropBox[20 20 380 380]"})
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openEditing(t, st, file, "")
	edit(t, s, moveBox)
	want := stored(t, s)
	require.NotNil(t, want.Extra().Knee)

	edit(t, s, `{"type":"pages.rotate","pages":["P0"],"by":90}`)
	edit(t, s, copyOp(t, "", s.Snapshot().State.Pages[0]))
	copied := s.Snapshot().State.Pages[1]
	info, err := s.PageInfo(t.Context(), copied.ID)
	require.NoError(t, err)
	require.Len(t, info.Annots, 1)
	assert.InDeltaSlice(t, firstAnnot(t, st, s).Callout, info.Annots[0].Callout, 0.01)
	_, err = s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	_, err = s.Redo(s.Snapshot().Rev)
	require.NoError(t, err)

	picture := pagePicture(t, st, s, 0)
	s, _ = cameBack(t, st, root)
	assertKept(t, keptBy(want), stored(t, s), "after a crash")
	assert.Zero(t, differentColors(picture, pagePicture(t, s.store, s, 0)))
	asOnScreen(t, s.store, s)

	path := save(t, s, SaveOptions{}).Path
	s = reopened(t, s.store, path)
	require.Len(t, s.Snapshot().State.Pages, 2)
	for i := range 2 {
		info, err := s.PageInfo(t.Context(), s.Snapshot().State.Pages[i].ID)
		require.NoError(t, err)
		require.Len(t, info.Annots, 1)
		assert.Equal(t, []any{"ClosedArrow", 1.0}, []any{info.Annots[0].Ending, info.Annots[0].Cloud}, "page %d", i)
		assert.Len(t, info.Annots[0].Callout, 4, "page %d", i)
	}
}

func TestAHostileCalloutIsDrawnWithinLimits(t *testing.T) {
	st := saveStore(t)
	for name, file := range map[string]struct {
		box   pdftest.CalloutBox
		cloud float64
		knee  bool
	}{
		"many points":      {pdftest.CalloutBox{Line: strings.Repeat("40 150 ", 100_000), NoAP: true}, 0, false},
		"a far point":      {pdftest.CalloutBox{Line: "40 150 99999999999999999999 230 100 230", NoAP: true}, 0, false},
		"no numbers":       {pdftest.CalloutBox{Line: "/a /b /c /d", NoAP: true}, 0, false},
		"a huge intensity": {pdftest.CalloutBox{Line: pdftest.CalloutLine, Cloud: 1000, NoAP: true}, 2, true},
		"a long name":      {pdftest.CalloutBox{Line: pdftest.CalloutLine, Ending: "/" + strings.Repeat("a", 100_000)}, 0, true},
	} {
		t.Run(name, func(t *testing.T) {
			s := openEditing(t, st, pdftest.Callout(file.box), "")
			edit(t, s, moveBox)
			got := stored(t, s)
			assert.Equal(t, file.cloud, got.Extra().Cloud)
			assert.Equal(t, file.knee, got.Extra().Knee != nil)
			assert.LessOrEqual(t, len(got.Extra().Ending), 64)
			path := save(t, s, SaveOptions{}).Path
			assert.Less(t, len(contents(t, path)), 400_000+2*len(pdftest.Callout(file.box)))
			assert.Len(t, pageOne(t, reopened(t, st, path)), 1)
		})
	}
}

// Such a box was saved with the tip in our own entry, and /CL may be stale where another app moved only /Rect.
func TestOurOwnStraightCalloutOfAnOlderVersionTakesItsTipFromOurEntry(t *testing.T) {
	st := saveStore(t)
	file := boxOf("", "/Rect[40 150 260 260]/CL[60 170 100 230]/RD[60 10 10 50]/DuxPDFInsets(65 15 15 55)/DuxPDFTip(2 2)",
		"/BBox[40 150 260 260]", "2 w 42 152 m 101 230 l S 101 201 158 58 re B")
	s := openEditing(t, st, file, "")
	got := firstAnnot(t, st, s)
	assert.InDeltaSlice(t, []float64{42, 248}, got.Callout, 0.02)
	assert.Empty(t, got.Drawn)
}

// pdfcpu can't follow this table, PDFium rebuilds it.
func TestACalloutOfADamagedFileKeepsItsBendEndingAndCloud(t *testing.T) {
	st := saveStore(t)
	data := pdftest.Callout(pdftest.CalloutBox{Line: pdftest.CalloutLine, Ending: "/OpenArrow", Cloud: 1})
	before, _, found := bytes.Cut(data, []byte("startxref\n"))
	require.True(t, found)
	s := openEditing(t, st, append(before, "startxref\n17\n%%EOF\n"...), "")
	edit(t, s, moveBox)
	path := save(t, s, SaveOptions{}).Path
	s = reopened(t, st, path)
	assertKept(t, keptCallout{&[2]float64{40, 150}, &[2]float64{60, 230}, "OpenArrow", 1}, stored(t, s), "reopened")
}
