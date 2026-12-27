package session

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWhatWasMarkedIsRecognizedInOtherTexts(t *testing.T) {
	for _, test := range []struct {
		marked, text string
		in, onPage   bool
	}{
		{"Quavondrel", "To quavondrel, again", true, true},
		{"Quavondrel", "Quavondrels", false, false},
		{"Anna Kim", "Report_Anna-Kim.docx", true, true},
		{"Anna Kim", "Anna and Kim", false, false},
		{"Anna Kim", "Hanna Kim", false, false},
		{"Kim", "a letter to Kim", true, false},
		{"Li", "a letter to Li", false, false},
		{"14.03.1978", "born 14/03/1978 there", true, true},
		{"14.03.1978", "14.03.1979", false, false},
		{"48,215.90", "EUR 48 215,90", true, true},
		{"+49 170 5550123", "tel:+491705550123", true, true},
		{"DE89 3704 0044 0532 0130 00", "de89370400440532013000", true, true},
		{"a letter about Quavondrel and others", "Quavondrel", true, false},
		{"a letter about this", "this", false, false},
		{"Zoë Ünal", "zoë ünal", true, true},
		{"", "anything", false, false},
	} {
		words := removedWords{map[string]bool{}, map[string]bool{}}
		words.add(test.marked, true)
		assert.Equal(t, test.in, words.in(test.text), "%q in %q", test.marked, test.text)
		assert.Equal(t, test.onPage, words.onPage(test.text), "%q on a page with %q", test.marked, test.text)
	}
	several := removedWords{map[string]bool{}, map[string]bool{}}
	several.add("Kim", true)
	several.add("Klaus Meier", true)
	assert.False(t, several.onPage("Kim was here"), "too short on its own")
	assert.True(t, several.onPage("Klaus Meier was here"))
}

// Nobody sees most of these, but they can be found and copied.
func TestTheCheckNamesPagesThatStillHaveTheMarkedText(t *testing.T) {
	const word = "(Anna Kim) Tj"
	page := func(content string) string { return "BT /F1 12 Tf 60 700 Td " + content + " ET" }
	pages := []string{
		page("(Dear Anna Kim,) Tj 0 -20 Td (born 1978) Tj"),
		page("(Hanna Kimono) Tj"),
		page(word),
		page("3 Tr " + word),
		page(word) + " 0 g 50 690 200 30 re f",
		"/Span<</Alt(for Anna Kim)>>BDC " + page("(x) Tj") + " EMC",
		page("(born 1978) Tj"),
	}
	kids := ""
	objects := []string{"<</Type/Catalog/Pages 2 0 R/PageLabels<</Nums[0<</P(Anna Kim )/S/D>>]>>/OutputIntents[<</S/GTS_PDFX/OutputConditionIdentifier(ANNA KIM)>>]>>", ""}
	for _, content := range pages {
		at := len(objects) + 1
		kids += fmt.Sprintf("%d 0 R ", at)
		objects = append(objects, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Resources<</Font<</F1 "+plainFont+">>>>/Contents "+fmt.Sprintf("%d 0 R", at+1)+">>", stream("", content))
	}
	objects[1] = "<</Type/Pages/Count 7/Kids[" + kids + "]>>"
	s := openEditing(t, saveStore(t), written(objects...), "")
	mark(t, s, 0, [4]float64{88, 696, 142, 711})
	found, err := s.CheckRedaction(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"labels", "other"}, found.Stays.Found)
	var want []string
	for _, page := range s.Snapshot().State.Pages[2:6] {
		want = append(want, page.ID)
	}
	assert.Equal(t, want, found.Stays.Pages)
}

// Some programs write the same link into the list of each page.
func TestALinkThatAnotherPageHasTooDoesNotStopTheSave(t *testing.T) {
	const link = "/Annots[<</Type/Annot/Subtype/Link/Rect[60 698 130 712]/A<</S/URI/URI(https://example.org)>>>>]"
	links := func(s *Session, page int) int {
		info, err := s.PageInfo(t.Context(), s.Snapshot().State.Pages[page].ID)
		require.NoError(t, err)
		return len(info.Links)
	}
	area := [4]float64{50, 690, 300, 720}

	both := openEditing(t, saveStore(t), around("", link, link, ""), "")
	mark(t, both, 0, area)
	assert.False(t, apply(t, both).Pages[0].Picture)
	next := saveRedacted(t, both)
	assert.Equal(t, []int{0, 1}, []int{links(next, 0), links(next, 1)})

	// The check passes, and then the same file comes in again.
	file := around("", link, "", "")
	once := openEditing(t, saveStore(t), file, "")
	mark(t, once, 0, area)
	apply(t, once)
	edit(t, once, insertAfter(t, once, 1, file))
	next = saveRedacted(t, once)
	assert.Equal(t, []int{0, 0, 1, 0}, []int{links(next, 0), links(next, 1), links(next, 2), links(next, 3)})
}

func TestWhatAClipHidesOfAMarkedLineGoes(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, around("", "", "", "q 50 690 82 30 re W n BT /F1 12 Tf 60 700 Td (Quavondrel, born in Hiddentown) Tj ET Q BT /F1 12 Tf 60 600 Td (stays) Tj ET"), "")
	mark(t, s, 0, [4]float64{55, 696, 132, 712})
	found := apply(t, s)
	assert.False(t, found.Pages[0].Picture)
	next := saveRedacted(t, s)
	assert.Equal(t, []string{"stays"}, textOf(t, st, next.Source(next.base), 0))
}

// Text for screen readers is a part of the page that it describes. Only where no page is known it is a place of its own.
func TestTagsCountForTheirPage(t *testing.T) {
	const word = "/ActualText(for Quavondrel)"
	for name, test := range map[string]struct {
		elements []string
		found    []string
		page     bool
	}{
		"of another page":    {[]string{"/P 7 0 R/S/P/Pg 4 0 R/K 0" + word}, []string{}, true},
		"above its content":  {[]string{"/P 7 0 R/S/Sect/K 9 0 R" + word, "/P 8 0 R/S/P/Pg 4 0 R/K 0"}, []string{}, true},
		"in an attribute":    {[]string{"/P 7 0 R/S/P/Pg 4 0 R/K 0/A<</O/Table/Summary(for Quavondrel)>>"}, []string{}, true},
		"the name of a type": {[]string{"/P 7 0 R/S/Quavondrel/Pg 4 0 R/K 0"}, []string{"tags"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			types := ""
			if len(test.found) > 0 {
				types = "/RoleMap<</Quavondrel/P>>"
			}
			objects := []string{"<</Type/StructTreeRoot/K[8 0 R]" + types + ">>"}
			for _, element := range test.elements {
				objects = append(objects, "<</Type/StructElem"+element+">>")
			}
			s := openEditing(t, saveStore(t), around("/MarkInfo<</Marked true>>/StructTreeRoot 7 0 R", "", "", "", objects...), "")
			mark(t, s, 0, [4]float64{55, 690, 200, 715})
			found, err := s.CheckRedaction(t.Context())
			require.NoError(t, err)
			assert.Equal(t, test.found, found.Stays.Found)
			want := []string{}
			if test.page {
				want = append(want, s.Snapshot().State.Pages[1].ID)
			}
			assert.Equal(t, want, found.Stays.Pages)
		})
	}
}
