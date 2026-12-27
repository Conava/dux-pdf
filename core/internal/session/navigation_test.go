package session

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// paged has its pages in the objects from 3 on, and more behind them. Pages are 300 points high.
func paged(count int, catalog string, annots map[int]string, more ...string) []byte {
	kids := make([]string, count)
	objects := make([]string, 2, 2+count+len(more))
	for i := range count {
		kids[i] = fmt.Sprintf("%d 0 R", 3+i)
		objects = append(objects, "<</Type/Page/Parent 2 0 R/Annots["+annots[i]+"]>>")
	}
	objects[0] = "<</Type/Catalog/Pages 2 0 R" + catalog + ">>"
	objects[1] = fmt.Sprintf("<</Type/Pages/Count %d/Kids[%s]/MediaBox[0 0 200 300]>>", count, strings.Join(kids, " "))
	return written(append(objects, more...)...)
}

func parsed(t *testing.T, data []byte, password string) (*model.Context, types.Dict) {
	t.Helper()
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	require.NoError(t, err)
	conf.UserPW, conf.OwnerPW = password, password
	ctx, err := api.ReadContext(t.Context(), bytes.NewReader(data), conf)
	require.NoError(t, err)
	catalog, err := ctx.Catalog()
	require.NoError(t, err)
	return ctx, catalog
}

// labels are written like "A-D3": prefix, style and number.
func labels(t *testing.T, data []byte, password string) (labels []string) {
	t.Helper()
	ctx, catalog := parsed(t, data, password)
	require.NoError(t, ctx.EnsurePageCount())
	tree, err := ctx.DereferenceDict(catalog["PageLabels"])
	require.NoError(t, err)
	if tree == nil {
		return nil
	}
	list, err := ctx.DereferenceArray(tree["Nums"])
	require.NoError(t, err)
	starts := map[int]types.Dict{}
	for pair := range slices.Chunk(list, 2) {
		starts[pair[0].(types.Integer).Value()], err = ctx.DereferenceDict(pair[1])
		require.NoError(t, err)
	}
	require.Contains(t, starts, 0)
	require.Less(t, slices.Max(slices.Collect(maps.Keys(starts))), ctx.PageCount)
	var now types.Dict
	number := 0
	for page := range ctx.PageCount {
		if found := starts[page]; found != nil {
			now, number = found, 1
			if first := found.IntEntry("St"); first != nil {
				number = *first
			}
		}
		label := ""
		if now["P"] != nil {
			prefix, err := types.StringOrHexLiteral(now["P"])
			require.NoError(t, err)
			label = *prefix
		}
		if style := now.NameEntry("S"); style != nil {
			label += *style + strconv.Itoa(number)
		}
		labels = append(labels, label)
		number++
	}
	return labels
}

func insertion(t *testing.T, data []byte, after, pages string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "other.pdf")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	if after != "null" {
		after = `"` + after + `"`
	}
	return `{"type":"pages.insert","after":` + after + `,"from":{"kind":"file","path":"` + path + `","range":"` + pages + `"}}`
}

func TestAPageKeepsItsLabel(t *testing.T) {
	const first, last = `{"type":"pages.delete","pages":["P0"]}`, `{"type":"pages.delete","pages":["P2","P3"]}`
	own := paged(4, "/PageLabels<</Nums[0<</S/r>>2<</S/D>>]>>", nil)
	nested := paged(4, "/PageLabels 7 0 R", nil, "<</Kids[8 0 R 9 0 R]>>",
		"<</Limits[0 0]/Nums[0 10 0 R]>>", "<</Limits[1 3]/Nums[1 11 0 R 3 12 0 R]>>",
		"<</P(SECRET)>>", "<</S/D/P<412D>/St 7>>", "<</S/A>>")
	plain := pdftest.Text(3)
	for name, test := range map[string]struct {
		data []byte
		ops  []string
		want []string
	}{
		"moved":             {own, []string{`{"type":"pages.move","pages":["P3"],"before":"P0"}`}, []string{"D2", "r1", "r2", "D1"}},
		"first deleted":     {own, []string{first}, []string{"r2", "D1", "D2"}},
		"last deleted":      {own, []string{last}, []string{"r1", "r2"}},
		"other changes":     {own, []string{rotateFirst}, []string{"r1", "r2", "D1", "D2"}},
		"a tree":            {nested, []string{first}, []string{"A-D7", "A-D8", "A1"}},
		"labels inserted":   {own, []string{insertion(t, nested, "P0", "1-2")}, []string{"r1", "SECRET", "A-D7", "r2", "D1", "D2"}},
		"none inserted":     {own, []string{insertion(t, plain, "P0", "1-2")}, []string{"r1", "", "", "r2", "D1", "D2"}},
		"only inserted":     {plain, []string{insertion(t, own, "P0", "2-3")}, []string{"D1", "r2", "D1", "D4", "D5"}},
		"nobody has labels": {plain, []string{insertion(t, plain, "P0", "1-2")}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, test.data, "")
			for _, op := range test.ops {
				edit(t, s, op)
			}
			data := contents(t, save(t, s, SaveOptions{}).Path)
			assert.Equal(t, test.want, labels(t, data, ""))
			if name == "a tree" {
				assert.NotContains(t, string(data), "SECRET")
			}
		})
	}
	t.Run("of encrypted files", func(t *testing.T) {
		st := saveStore(t)
		s := openEditing(t, st, encrypted(t, nested, ciphers["AES-256"], "open", model.PermissionsAll), "open")
		edit(t, s, first)
		edit(t, s, insertion(t, nested, "P0", "1-2"))
		assert.Equal(t, []string{"A-D7", "SECRET", "A-D7", "A-D8", "A1"}, labels(t, contents(t, save(t, s, SaveOptions{}).Path), "open"))
	})
	t.Run("neighbors share an entry", func(t *testing.T) {
		st := saveStore(t)
		s := openEditing(t, st, own, "")
		edit(t, s, `{"type":"pages.move","pages":["P0"],"before":"P2"}`)
		edit(t, s, `{"type":"pages.move","pages":["P1"],"before":"P0"}`)
		edit(t, s, insertion(t, own, "P3", "3-4"))
		data := contents(t, save(t, s, SaveOptions{}).Path)
		require.Equal(t, []string{"r1", "r2", "D1", "D2", "D1", "D2"}, labels(t, data, ""))
		ctx, catalog := parsed(t, data, "")
		tree, err := ctx.DereferenceDict(catalog["PageLabels"])
		require.NoError(t, err)
		assert.Len(t, tree["Nums"], 2*3)
	})
}

// The places of the pages that the links of a page lead to, by how far down the links are.
func linkedPages(t *testing.T, s *Session, page int) (places []int) {
	t.Helper()
	pages := s.Snapshot().State.Pages
	info, err := s.PageInfo(t.Context(), pages[page].ID)
	require.NoError(t, err)
	slices.SortFunc(info.Links, func(a, b Link) int { return int(a.Rect[1] - b.Rect[1]) })
	for _, link := range info.Links {
		place := -1
		for i := range pages {
			if pages[i].ID == link.Page {
				place = i
			}
		}
		places = append(places, place)
	}
	return places
}

func linksTo(targets ...string) string {
	var list strings.Builder
	for i, target := range targets {
		fmt.Fprintf(&list, "<</Type/Annot/Subtype/Link/Rect[0 %d 9 %d]%s>>", 280-20*i, 290-20*i, target)
	}
	return list.String()
}

func TestLinksOfInsertedPagesLeadToTheSamePages(t *testing.T) {
	names := "/Names<</Dests 7 0 R>>/Dests<</old[6 0 R/XYZ 0 120 0]>>"
	other := paged(4, names, map[int]string{
		0: linksTo("/Dest[4 0 R/XYZ 0 200 0]", "/A<</S/GoTo/D[6 0 R/Fit]>>", "/Dest(chapter)", "/A<</S/GoTo/D(hex)>>",
			"/Dest/old", "/Dest[1/Fit]", "/A 11 0 R"),
		1: linksTo("/Dest[3 0 R/Fit]", "/Dest[5 0 R/Fit]", "/A<</S/GoTo/D(gone)>>", "/Dest(unknown)", "/A<</S/URI/URI(https://example.org/)>>"),
	}, "<</Kids[8 0 R 9 0 R]>>", "<</Limits[(a)(gone)]/Names[(chapter)10 0 R(gone)[5 0 R/Fit]]>>",
		"<</Limits[(hex)(hex)]/Names[<686578><</D[4 0 R/Fit]>>]>>", "[4 0 R/XYZ 0 100 0]", "<</S/GoTo/D[6 0 R/FitH 50]>>")
	// The document has the same names for other pages.
	own := paged(2, "/Names<</Dests<</Names[(chapter)[3 0 R/Fit](gone)[3 0 R/Fit](unknown)[3 0 R/Fit]]>>>>/Dests<</old[3 0 R/Fit]>>",
		map[int]string{0: linksTo("/Dest[4 0 R/Fit]", "/Dest(chapter)")})
	check := func(t *testing.T, s *Session, shift int) {
		assert.Equal(t, []int{shift + 1, shift + 2, shift + 1, shift + 1, shift + 2, shift + 1, shift + 2}, linkedPages(t, s, shift))
		assert.Equal(t, []int{shift, -1}, linkedPages(t, s, shift+1), "the last one is an address")
		assert.Equal(t, []int{shift + 3, 0}, linkedPages(t, s, 0), "the document's own")
		info, err := s.PageInfo(t.Context(), s.Snapshot().State.Pages[shift].ID)
		require.NoError(t, err)
		var heights []float64
		for _, link := range info.Links {
			heights = append(heights, link.Y)
		}
		assert.ElementsMatch(t, []float64{100, 0, 200, 0, 180, 0, 250}, heights)
	}
	for name, data := range map[string][]byte{"sound": other, "damaged": bytes.Replace(other, []byte("startxref\n"), []byte("startxref\n9"), 1)} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, own, "")
			edit(t, s, insertion(t, data, "P0", "1,2,4"))
			check(t, s, 1)
			path := save(t, s, SaveOptions{}).Path
			again := openEditing(t, st, contents(t, path), "")
			check(t, again, 1)
			assert.NotContains(t, poppler(t, "pdftotext", path, "-"), "Warning")
		})
	}
	t.Run("of the document's own file, inserted twice", func(t *testing.T) {
		st := saveStore(t)
		s := openEditing(t, st, other, "")
		for range 2 {
			edit(t, s, insertion(t, other, "P3", "1-4"))
		}
		before := make([][]int, len(s.Snapshot().State.Pages))
		for i := range before {
			before[i] = linkedPages(t, s, i)
		}
		require.Contains(t, before[4], 5)
		require.Contains(t, before[8], 9)
		again := openEditing(t, st, contents(t, save(t, s, SaveOptions{}).Path), "")
		for i, want := range before {
			assert.Equal(t, want, linkedPages(t, again, i), "page %d", i+1)
		}
	})
}

// entries are written like "  2 Title @3+100": level, place of the page and how far down.
func entries(t *testing.T, s *Session) (list []string) {
	t.Helper()
	items, err := s.Outline(t.Context())
	require.NoError(t, err)
	places := map[string]int{}
	for i, page := range s.Snapshot().State.Pages {
		places[page.ID] = i + 1
	}
	for _, item := range items {
		entry := strings.Repeat(" ", item.Level) + item.Title
		if item.Page != nil {
			entry += fmt.Sprintf(" @%d+%g", places[*item.Page], item.Y)
		}
		list = append(list, entry)
	}
	return list
}

// line is an entry of a table of contents, with its target.
type line struct {
	level         int
	title, target string
}

// outlined returns objects for a table of contents. The first one, its root, has the number first.
func outlined(first int, lines ...line) []string {
	objects := make([]string, len(lines)+1)
	entry := func(at int) string { return fmt.Sprintf("%d 0 R", first+1+at) }
	links := func(parent, from, level int) (string, int) {
		var children []int
		for i := from; i < len(lines) && lines[i].level >= level; i++ {
			if lines[i].level == level {
				children = append(children, i)
			}
		}
		for i, child := range children {
			objects[child+1] = "/Parent " + entry(parent)
			if i > 0 {
				objects[child+1] += "/Prev " + entry(children[i-1])
			}
			if i+1 < len(children) {
				objects[child+1] += "/Next " + entry(children[i+1])
			}
		}
		if len(children) == 0 {
			return "", 0
		}
		return "/First " + entry(children[0]) + "/Last " + entry(children[len(children)-1]), len(children)
	}
	root, _ := links(-1, 0, 0)
	for i, l := range lines {
		below, count := links(i, i+1, l.level+1)
		if count > 0 {
			below += fmt.Sprintf("/Count -%d", count)
		}
		objects[i+1] = "<</Title(" + l.title + ")" + objects[i+1] + below + l.target + ">>"
	}
	objects[0] = "<</Type/Outlines" + root + ">>"
	return objects
}

func TestContentsAndNamesOfDeletedPagesLeaveTheFile(t *testing.T) {
	on := func(page int) string { return fmt.Sprintf("/Dest[%d 0 R/XYZ 0 200 0]", 3+page) }
	lines := []line{
		{0, "KEPT-cover", on(0)},
		{0, "GONE-part", on(1)},
		{1, "GONE-chapter", "/A<</S/GoTo/D(GONE-name)>>"},
		{0, "KEPT-part", on(1)},
		{1, "GONE-first", on(1)},
		{1, "KEPT-second", "/Dest(KEPT-name)"},
		{2, "GONE-deep", "/Dest/GONE-old"},
		{1, "GONE-third", on(1)},
		{0, "KEPT-address", "/A<</S/URI/URI(https://example.org/)>>"},
		{1, "GONE-below", on(1)},
		{0, "KEPT-nowhere", ""},
		{0, "KEPT-number", "/Dest[99/Fit]"},
		{0, "GONE-last", on(1)},
	}
	names := []string{"<</Kids[8 0 R 9 0 R]>>",
		"<</Limits[(GONE-a)(GONE-name)]/Names[(GONE-a)[4 0 R/Fit](GONE-name)[4 0 R/Fit]]>>",
		"<</Limits[(GONE-z)(KEPT-name)]/Names[(GONE-z)10 0 R(KEPT-name)11 0 R]>>", "<</D[4 0 R/Fit]>>", "<</D[5 0 R/FitH 100]>>"}
	data := paged(4, "/Outlines 12 0 R/Names<</Dests 7 0 R>>/Dests<</GONE-old[4 0 R/Fit]/KEPT-old[5 0 R/Fit]>>",
		map[int]string{0: linksTo("/Dest(KEPT-name)", "/Dest/KEPT-old")}, append(names, outlined(12, lines...)...)...)
	for name, data := range map[string][]byte{
		"sound": data, "stream": streamed(t, data), "damaged": bytes.Replace(data, []byte("startxref\n"), []byte("startxref\n9"), 1),
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			all := entries(t, s)
			require.Len(t, all, len(lines))
			edit(t, s, `{"type":"pages.delete","pages":["P1"]}`)
			want := []string{"KEPT-cover @1+100", "KEPT-part", " KEPT-second @2+200", "KEPT-address", "KEPT-nowhere", "KEPT-number"}
			assert.Equal(t, want, entries(t, s))

			path := save(t, s, SaveOptions{}).Path
			saved := contents(t, path)
			assert.NotContains(t, string(saved), "GONE")
			again := openEditing(t, st, saved, "")
			assert.Equal(t, want, entries(t, again))
			assert.Equal(t, []int{1, 1}, linkedPages(t, again, 0))
			assert.NotContains(t, poppler(t, "pdfinfo", "-dests", path), "Error")

			_, err := s.Undo(s.Snapshot().Rev)
			require.NoError(t, err)
			assert.Equal(t, all, entries(t, s))
			save(t, s, SaveOptions{})
			assert.Equal(t, all, entries(t, openEditing(t, st, contents(t, path), "")))
		})
	}
}

// titles reads the contents like another viewer and checks how they hang together. Open entries have a "+" at the end.
func titles(t *testing.T, data []byte, password string) []string {
	t.Helper()
	ctx, catalog := parsed(t, data, password)
	var walk func(ref types.Object, indent string) (titles []string, visible int)
	walk = func(ref types.Object, indent string) (titles []string, visible int) {
		parent, err := ctx.DereferenceDict(ref)
		require.NoError(t, err)
		var last types.Object
		for next := parent["First"]; next != nil; {
			d, err := ctx.DereferenceDict(next)
			require.NoError(t, err)
			assert.Equal(t, ref, d["Parent"])
			assert.Equal(t, last, d["Prev"])
			title, err := types.StringOrHexLiteral(d["Title"])
			require.NoError(t, err)
			below, count := walk(next, indent+" ")
			visible++
			if open := d.IntEntry("Count"); open != nil && *open > 0 {
				assert.Equal(t, count, *open)
				visible += count
				*title += "+"
			} else if count > 0 {
				assert.Equal(t, types.Integer(-count), d["Count"])
			} else {
				assert.NotContains(t, d, "Count")
			}
			titles = append(append(titles, indent+*title), below...)
			last, next = next, d["Next"]
		}
		assert.Equal(t, last, parent["Last"])
		return titles, visible
	}
	root, err := ctx.DereferenceDict(catalog["Outlines"])
	require.NoError(t, err)
	list, visible := walk(catalog["Outlines"], "")
	if root["Count"] != nil {
		assert.Equal(t, types.Integer(visible), root["Count"])
	}
	return list
}

func TestContentsAreWellFormedWithoutADeletedPage(t *testing.T) {
	st := saveStore(t)
	on := func(page int) string { return fmt.Sprintf("/Dest[%d 0 R/Fit]", 3+page) }
	data := paged(2, "/Outlines 5 0 R", nil, outlined(5,
		line{0, "x", on(1)}, line{0, "a", on(0)}, line{1, "x", on(1)}, line{1, "a1", on(0)}, line{1, "x", on(1)}, line{1, "a2", on(0)},
		line{0, "x", on(1)}, line{0, "b", on(0)}, line{1, "x", on(1)}, line{0, "x", on(1)})...)
	s := openEditing(t, st, bytes.Replace(data, []byte("/Count -4"), []byte("/Count  4"), 1), "")
	edit(t, s, `{"type":"pages.delete","pages":["P1"]}`)
	assert.Equal(t, []string{"a+", " a1", " a2", "b"}, titles(t, contents(t, save(t, s, SaveOptions{}).Path), ""))
}

// chapters has six pages: a cover, a part with two chapters, and another part.
func chapters(name string) []byte {
	on := func(page int) string { return fmt.Sprintf("/Dest[%d 0 R/XYZ 0 %d 0]", 3+page, 250-10*page) }
	data := paged(6, "/Outlines 9 0 R/Names<</Dests<</Names[(two)[6 0 R/FitH 100]]>>>>", nil, outlined(9,
		line{0, name + "-cover", on(0)}, line{0, name + "-I", on(1)}, line{1, name + "-I.1", on(2) + "/C[1 0 0]/F 2"},
		line{1, name + "-I.2", "/A<</S/GoTo/D(two)>>"}, line{0, name + "-site", "/A<</S/URI/URI(https://example.org/)>>"},
		line{0, name + "-II", on(4)})...)
	return bytes.Replace(data, []byte("/Count -2"), []byte("/Count  2"), 1)
}

func TestInsertedPagesBringTheirContents(t *testing.T) {
	own, other, plain := chapters("own"), chapters("new"), pdftest.Text(3)
	mine := []string{"own-cover @1+50", "own-I @2+60", " own-I.1 @3+70", " own-I.2 @4+200", "own-site", "own-II @5+90"}
	for name, test := range map[string]struct {
		into []byte
		ops  []string
		want []string // nil leaves it to the comparison of before and after
	}{
		"in the middle": {own, []string{insertion(t, other, "P1", "1-6")}, []string{
			"own-cover @1+50", "own-I @2+60", " own-I.1 @9+70", " own-I.2 @10+200", "own-site",
			"new-cover @3+50", "new-I @4+60", " new-I.1 @5+70", " new-I.2 @6+200", "new-II @7+90", "own-II @11+90",
		}},
		"at the start": {own, []string{insertion(t, other, "null", "1")}, []string{
			"new-cover @1+50", "own-cover @2+50", "own-I @3+60", " own-I.1 @4+70", " own-I.2 @5+200", "own-site", "own-II @6+90",
		}},
		"a part of a file at the end": {own, []string{insertion(t, other, "P5", "3")}, append(slices.Clone(mine), "new-I", " new-I.1 @7+70")},
		"pages without entries":       {own, []string{insertion(t, other, "P5", "6")}, mine},
		"none before":                 {plain, []string{insertion(t, other, "P0", "4-5")}, []string{"new-I", " new-I.2 @2+200", "new-II @3+90"}},
		"twice": {plain, []string{insertion(t, other, "P2", "1,5"), insertion(t, other, "P0", "1,5")}, []string{
			"new-cover @2+50", "new-II @3+90", "new-cover @6+50", "new-II @7+90",
		}},
		"between pages of another": {plain, []string{insertion(t, other, "P0", "1,5"), insertion(t, own, "P1", "1")}, []string{
			"new-cover @2+50", "own-cover @3+50", "new-II @4+90",
		}},
		"the document itself":     {own, []string{insertion(t, own, "P2", "1-6"), insertion(t, own, "P0", "2-3")}, nil},
		"moved, turned and fewer": {own, []string{insertion(t, other, "P0", "1-6"), `{"type":"pages.move","pages":["P2"],"before":"P0"}`, `{"type":"pages.delete","pages":["P1","P4","P7"]}`, rotateFirst}, nil},
		"instead of all pages":    {plain, []string{insertion(t, other, "P2", "1-2"), `{"type":"pages.delete","pages":["P0","P1","P2"]}`}, []string{"new-cover @1+50", "new-I @2+60"}},
		"undone":                  {own, []string{insertion(t, other, "P2", "1-6"), ""}, mine},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, test.into, "")
			for _, op := range test.ops {
				if op != "" {
					edit(t, s, op)
				} else {
					_, err := s.Undo(s.Snapshot().Rev)
					require.NoError(t, err)
					edit(t, s, addHighlight)
				}
			}
			before := entries(t, s)
			if test.want != nil {
				assert.Equal(t, test.want, before)
			}
			data := contents(t, save(t, s, SaveOptions{}).Path)
			assert.Equal(t, before, entries(t, openEditing(t, st, data, "")))
			if name != "undone" {
				assert.Len(t, titles(t, data, ""), len(before))
			}
		})
	}
	t.Run("as they look in their file", func(t *testing.T) {
		st := saveStore(t)
		s := openEditing(t, st, encrypted(t, own, ciphers["AES-256"], "open", model.PermissionsAll), "open")
		edit(t, s, insertion(t, other, "P5", "3"))
		data := contents(t, save(t, s, SaveOptions{}).Path)
		assert.Equal(t, []string{"new-I+", " new-I.1"}, titles(t, data, "open")[6:])
		assert.NotContains(t, string(data), "new-I")
		text := decrypted(t, data, "open")
		assert.Regexp(t, `/C ?\[ ?1 0 0 ?\]`, text)
		assert.Regexp(t, `/F 2\b`, text)
	})
	t.Run("up to as many as are read", func(t *testing.T) {
		many := make([]line, engine.MaxOutline-1)
		for i := range many {
			many[i] = line{0, strconv.Itoa(i), "/Dest[3 0 R/Fit]"}
		}
		st := saveStore(t)
		s := openEditing(t, st, paged(1, "/Outlines 4 0 R", nil, outlined(4, many...)...), "")
		edit(t, s, insertion(t, other, "P0", "1-6"))
		before := entries(t, s)
		require.Len(t, before, engine.MaxOutline)
		assert.Equal(t, "new-cover @2+50", before[len(before)-1])
		data := contents(t, save(t, s, SaveOptions{}).Path)
		assert.Len(t, titles(t, data, ""), engine.MaxOutline)
		assert.Equal(t, before, entries(t, openEditing(t, st, data, "")))
	})
}

func TestDamagedContentsNamesAndLabelsKeepNoDocumentFromBeingSaved(t *testing.T) {
	on := func(page int) string { return fmt.Sprintf("/Dest[%d 0 R/Fit]", 3+page) }
	var wide strings.Builder
	for range 2000 {
		wide.WriteString("6 0 R ")
	}
	deep := make([]string, 3000)
	for i := range deep {
		deep[i] = fmt.Sprintf("<</Kids[%d 0 R %[1]d 0 R]/First %[1]d 0 R>>", 7+i)
	}
	for name, data := range map[string][]byte{
		"wrong types":            paged(3, "/Outlines 7/PageLabels[1]/Names(x)/Dests 8", nil),
		"missing objects":        paged(3, "/Outlines 70 0 R/PageLabels 71 0 R/Names 72 0 R/Dests 73 0 R", nil),
		"wrong entries":          paged(3, "/Outlines<</First 5>>/PageLabels<</Nums[(a)1 0 3 1]>>/Names<</Dests<</Names[1 2 3]>>>>/Dests<</a 1/b(c)>>", nil),
		"entries in a loop":      paged(3, "/Outlines 6 0 R", nil, "<</First 7 0 R>>", "<</Title(a)/Next 8 0 R"+on(0)+">>", "<</Title(b)/Next 7 0 R/First 7 0 R"+on(0)+">>"),
		"an entry of itself":     paged(3, "/Outlines 6 0 R", nil, "<</First 6 0 R/Next 6 0 R/Title(a)"+on(0)+">>"),
		"pages as entries":       paged(3, "/Outlines 6 0 R", nil, "<</First 7 0 R>>", "<</Title(a)/First 4 0 R/Next 2 0 R"+on(0)+">>"),
		"the catalog as entry":   paged(3, "/Outlines 1 0 R/First 2 0 R/Title(a)/Next 1 0 R", nil),
		"trees in a loop":        paged(3, "/PageLabels 6 0 R/Names<</Dests 6 0 R>>", nil, "<</Kids[6 0 R 7 0 R]>>", "<</Kids[6 0 R]/Nums[0<</S/D>>]/Names[(a)[3 0 R/Fit]]>>"),
		"trees that branch":      paged(3, "/PageLabels 6 0 R/Names<</Dests 6 0 R>>/Outlines 6 0 R", nil, deep...),
		"one list for all nodes": paged(3, "/PageLabels<</Kids 7 0 R>>/Names<</Dests<</Kids 7 0 R>>>>", nil, "<</Kids 7 0 R/Names 7 0 R/Nums 7 0 R>>", "["+wide.String()+"]"),
		"a huge first number":    paged(3, "/PageLabels<</Nums[0<</S/D/St 9223372036854775807>>-5<</S/r>>]>>", nil),
		"names of names":         paged(3, "/Names<</Dests<</Names[(a)(a)(b)<</D(b)>>]>>>>", map[int]string{1: linksTo("/Dest(a)", "/A<</S/GoTo/D(b)>>")}),
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) //nolint:forbidigo // only a loop that never ends takes this long
			defer cancel()
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			require.NoError(t, tryEdit(ctx, s, `{"type":"pages.delete","pages":["P0"]}`, false))
			require.NoError(t, tryEdit(ctx, s, `{"type":"pages.move","pages":["P1"],"before":"P0"}`, false))
			require.NoError(t, tryEdit(ctx, s, insertion(t, data, "P0", "1-2"), false))
			saved, err := s.Save(ctx, SaveOptions{})
			require.NoError(t, err)
			again := openEditing(t, st, contents(t, saved.Path), "")
			assert.Len(t, again.Snapshot().State.Pages, 4)
			assert.Regexp(t, `Pages: +4\n`, poppler(t, "pdfinfo", saved.Path))
			require.NoError(t, ctx.Err())
		})
	}
}

// What a file shares between many targets would be written out for each of them.
func TestALongTextThatManyTargetsShareIsNotWrittenForEach(t *testing.T) {
	const uses = 1000
	long := strings.Repeat("a", 200_000)
	linked := func() (data []byte) {
		var list strings.Builder
		more := []string{"/" + long, "[3 0 R 4 0 R]"}
		for i := range uses {
			more = append(more, "<</Type/Annot/Subtype/Link/Rect[0 0 9 9]/Dest 5 0 R>>")
			fmt.Fprintf(&list, "%d 0 R ", 6+i)
		}
		return paged(1, "", map[int]string{0: list.String()}, more...)
	}
	listed := func() []byte {
		more := []string{"<</First 7 0 R>>", "/" + long, "[3 0 R 5 0 R]"}
		for i := range uses {
			more = append(more, fmt.Sprintf("<</Title(x)/Dest 6 0 R/Next %d 0 R>>", 8+i))
		}
		return paged(1, "/Outlines 4 0 R", nil, more...)
	}
	var nums strings.Builder
	for i := range uses {
		fmt.Fprintf(&nums, "%d<</P %d 0 R/S/D>>", i, 3+uses)
	}
	labelled := paged(uses, "/PageLabels<</Nums["+nums.String()+"]>>", nil, "("+long+")")

	for name, c := range map[string]struct {
		data []byte
		op   func(t *testing.T) string
	}{
		"page labels": {labelled, func(*testing.T) string { return `{"type":"pages.delete","pages":["P0"]}` }},
		"contents":    {paged(1, "", nil), func(t *testing.T) string { return insertion(t, listed(), "P0", "1") }},
		"links":       {paged(1, "", nil), func(t *testing.T) string { return insertion(t, linked(), "P0", "1") }},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, c.data, "")
			edit(t, s, c.op(t))
			assert.Less(t, len(contents(t, save(t, s, SaveOptions{}).Path)), 80<<20)
		})
	}
}

func TestANameInBothPlacesStaysWhereItsOwnPageStays(t *testing.T) {
	data := paged(4, "/Names<</Dests<</Names[(a)[4 0 R/Fit]]>>>>/Dests<</a[5 0 R/Fit]>>", nil)
	st := saveStore(t)
	s := openEditing(t, st, data, "")
	edit(t, s, `{"type":"pages.delete","pages":["P1"]}`)
	ctx, catalog := parsed(t, contents(t, save(t, s, SaveOptions{}).Path), "")
	old, err := ctx.DereferenceDict(catalog["Dests"])
	require.NoError(t, err)
	assert.Contains(t, old, "a")
}

func TestAStructureThatCanNotBeReadIsKept(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, paged(3, "/Outlines 6 0 R/PageLabels<</Nums[0<</P(LABEL-)>>1 7]>>", nil,
		"<</First 7 0 R>>", "<</Title(FIRST)/Next 8 0 R/Dest[5 0 R/Fit]>>", "<</Title(SECOND)/Next 3 0 R/Dest[4 0 R/Fit]>>"), "")
	edit(t, s, `{"type":"pages.delete","pages":["P2"]}`)
	edit(t, s, `{"type":"pages.move","pages":["P1"],"before":"P0"}`)
	data := string(contents(t, save(t, s, SaveOptions{}).Path))
	for _, text := range []string{"LABEL-", "FIRST", "SECOND"} {
		assert.Contains(t, data, text)
	}
}
