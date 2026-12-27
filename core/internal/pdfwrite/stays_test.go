package pdfwrite

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The word is at one place in each file, which the pages don't show.
func TestEveryPlaceOutsideOfThePagesIsLookedAt(t *testing.T) {
	const word = "Quavondrel"
	outline := "/Outlines 6 0 R"
	item := func(more string) []string {
		return []string{"<</First 7 0 R/Last 7 0 R/Count 1>>", "<</Title(One)/Parent 6 0 R" + more + ">>"}
	}
	annot := func(more string) string {
		return "/Annots[<</Type/Annot/Rect[10 10 50 50]" + more + ">>]"
	}
	signature := "3082" + strings.Repeat("00", 30) + fmt.Sprintf("%x", "\x0c\x0a"+word) + strings.Repeat("00", 30)
	for name, test := range map[string]struct {
		kind, catalog, page, trailer string
		objects                      []string
	}{
		"program that made it":           {kind: InProperties, trailer: "/Info 6 0 R", objects: []string{"<</Creator(" + word + ")>>"}},
		"library that made it":           {kind: InProperties, trailer: "/Info 6 0 R", objects: []string{"<</Producer(by " + word + ")>>"}},
		"signer":                         {kind: InFields, catalog: "/AcroForm<</Fields[<</FT/Sig/T(a)/V<</Type/Sig/Filter/F/Name(" + word + ")>>>>]>>"},
		"reason of a signature":          {kind: InFields, catalog: "/AcroForm<</Fields[<</FT/Sig/T(a)/V<</Type/Sig/Reason(" + word + ")>>>>]>>"},
		"certificate":                    {kind: InFields, catalog: "/AcroForm<</Fields[<</FT/Sig/T(a)/V<</Type/Sig/Contents<" + signature + ">>>>>]>>"},
		"link to another file":           {kind: InLinks, page: annot("/Subtype/Link/A<</S/GoToR/F(" + word + ".pdf)/D[0/Fit]>>")},
		"link to a file with a list":     {kind: InLinks, page: annot("/Subtype/Link/A<</S/GoToR/F<</Type/Filespec/UF(" + word + ".pdf)>>/D[0/Fit]>>")},
		"program to start":               {kind: InLinks, page: annot("/Subtype/Link/A<</S/Launch/F(" + word + ".sh)>>")},
		"address in the contents":        {kind: InLinks, catalog: outline, objects: item("/A<</S/URI/URI(https://example.org/" + word + ")>>")},
		"script in the contents":         {kind: InScripts, catalog: outline, objects: item("/A<</S/JavaScript/JS(" + word + ")>>")},
		"start of all addresses":         {kind: InLinks, catalog: "/URI<</Base(https://" + word + ".example)>>"},
		"output intent":                  {kind: InOther, catalog: "/OutputIntents[<</S/GTS_PDFX/Info(" + word + ")>>]"},
		"collection":                     {kind: InOther, catalog: "/Collection<</Schema<</a<</Subtype/S/N(" + word + ")>>>>>>"},
		"language":                       {kind: InOther, catalog: "/Lang(x-" + word + ")"},
		"name of a comment":              {kind: InComments, page: annot("/Subtype/Text/NM(" + word + ")")},
		"style of a comment":             {kind: InComments, page: annot("/Subtype/FreeText/DS(font: " + word + ")")},
		"name of a stamp":                {kind: InComments, page: annot("/Subtype/Stamp/Name/" + word)},
		"what a stamp shows":             {kind: InComments, page: annot("/Subtype/Stamp/AP<</N 6 0 R>>"), objects: []string{stream("/Subtype/Form/BBox[0 0 9 9]", "BT [(Qua)-20(vondrel)]TJ ET")}},
		"state of a button":              {kind: InFields, page: annot("/Subtype/Widget/FT/Btn/T(a)/AP<</N<</" + word + " 6 0 R/Off 6 0 R>>>>"), objects: []string{stream("/Subtype/Form/BBox[0 0 9 9]", "")}},
		"name of a picture":              {kind: InOther, page: "/Group<<>>/Extra 6 0 R", objects: []string{"<</Resources<</XObject<</" + word + " 4 0 R>>>>>>"}},
		"color for printing":             {kind: InOther, page: "/Extra 6 0 R", objects: []string{"<</Resources<</ColorSpace<</C[/Separation/" + word + "/DeviceGray 4 0 R]>>>>>>"}},
		"movie":                          {kind: InComments, page: annot("/Subtype/Movie/Movie<</F(" + word + ".avi)>>")},
		"type of an element":             {kind: InTags, catalog: "/StructTreeRoot<</Type/StructTreeRoot/RoleMap<</" + word + "/P>>>>"},
		"name that isn't written simply": {kind: InComments, page: annot("/Subtype/Stamp/Name/Q#75avondrel")},
	} {
		t.Run(name, func(t *testing.T) {
			data := written(test.trailer, append([]string{
				"<</Type/Catalog/Pages 2 0 R" + test.catalog + ">>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
				"<</Type/Page/Parent 2 0 R/MediaBox[0 0 99 99]/Contents 4 0 R/Resources 5 0 R" + test.page + ">>",
				stream("", "BT /F1 12 Tf ("+word+") Tj ET"), "<</Font<</F1<</BaseFont/" + word + ">>>>>>",
			}, test.objects...)...)
			found, err := FindExtras(t.Context(), section(data), "")
			require.NoError(t, err)
			for kind, texts := range found.Texts {
				assert.Equal(t, kind == test.kind, strings.Contains(strings.Join(texts, "\n"), word), "%s: %q", kind, texts)
			}
			assert.Contains(t, found.Texts, test.kind)
			assert.Equal(t, test.kind == InScripts, found.Scripts)
		})
	}
}

func stream(entries, data string) string {
	return fmt.Sprintf("<<%s/Length %d>>\nstream\n%s\nendstream", entries, len(data), data)
}

// The text of a tag for a whole chapter doesn't say which page has it.
func TestATagForManyPagesHasNoPage(t *testing.T) {
	objects := []string{"<</Type/Catalog/Pages 2 0 R/StructTreeRoot 6 0 R>>", "<</Type/Pages/Count 3/Kids[3 0 R 4 0 R 5 0 R]>>"}
	for range 3 {
		objects = append(objects, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 99 99]>>")
	}
	const below = "/P 7 0 R/S/P/K 0"
	objects = append(objects, "<</Type/StructTreeRoot/K 7 0 R>>", "<</S/Sect/P 6 0 R/T(chapter)/K[8 0 R 11 0 R]>>",
		"<</S/P/P 7 0 R/Alt(two pages)/K[9 0 R 10 0 R]>>", "<<"+below+"/Pg 3 0 R/Alt(first)>>", "<<"+below+"/Pg 4 0 R/T(second)>>", "<<"+below+"/Pg 5 0 R/E(third)>>")
	found, err := FindExtras(t.Context(), section(written("", objects...)), "")
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{InTags: {"chapter"}}, found.Texts)
	for _, texts := range found.Tags {
		slices.Sort(texts)
	}
	assert.Equal(t, map[int][]string{0: {"first", "two pages"}, 1: {"second", "two pages"}, 2: {"third"}}, found.Tags)
}
