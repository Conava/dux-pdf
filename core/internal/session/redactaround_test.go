package session

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// These tests look at what is around a redacted page: what other pages list, fonts, names and tags.

const (
	pictureWidth, pictureHeight = 40, 20
	plainFont                   = "<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>"
)

var pictureArea = [4]float64{50, 690, 300, 725}

// pixels of a picture that no other data looks like.
func secretPixels() []byte {
	pixels := make([]byte, pictureWidth*pictureHeight)
	for i := range pixels {
		pixels[i] = byte(i*i*7 + i*31 + 100)
	}
	return pixels
}

// oneListForAll is a file whose three pages have the same list of resources, like those of LibreOffice. Only the first
// page draws the picture, unless other has more for the second one.
func oneListForAll(other string) []byte {
	page := func(content int) string {
		return fmt.Sprintf("<</Type/Page/Parent 2 0 R/Resources 9 0 R/MediaBox[0 0 595 842]/Contents %d 0 R>>", content)
	}
	return written("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Resources 9 0 R/Count 3/Kids[3 0 R 4 0 R 5 0 R]>>", page(6), page(7), page(8),
		stream("", "q 200 0 0 20 60 700 cm /Im1 Do Q BT /F1 12 Tf 60 600 Td (stays) Tj ET"),
		stream("", "BT /F1 12 Tf 60 700 Td (second) Tj ET "+other), stream("", "BT /F1 12 Tf 60 700 Td (third) Tj ET"),
		"<</Font<</F1 "+plainFont+">>/XObject<</Im1 10 0 R>>>>",
		stream(fmt.Sprintf("/Type/XObject/Subtype/Image/Width %d/Height %d/ColorSpace/DeviceGray/BitsPerComponent 8", pictureWidth, pictureHeight),
			string(secretPixels())))
}

// pixelsLeft says whether any part of a file still has a few rows of the picture.
func pixelsLeft(t *testing.T, data []byte) bool {
	t.Helper()
	pixels := secretPixels()
	f, _ := parsed(t, data, "")
	for number, entry := range f.Table {
		if entry == nil || entry.Free {
			continue
		}
		object, err := f.Dereference(*types.NewIndirectRef(number, 0))
		require.NoError(t, err)
		if content, ok := object.(types.StreamDict); ok {
			require.NoError(t, content.DecodeWithLimit(1<<26))
			for row := range pictureHeight {
				if bytes.Contains(content.Content, pixels[row*pictureWidth:][:pictureWidth]) {
					return true
				}
			}
		}
	}
	return false
}

func TestAPictureThatOtherPagesOnlyListGoesFromTheFile(t *testing.T) {
	require.True(t, pixelsLeft(t, oneListForAll("")))
	for name, change := range map[string]func(t *testing.T, s *Session){
		"nothing else": func(*testing.T, *Session) {},
		"another page is copied": func(t *testing.T, s *Session) {
			edit(t, s, copyOp(t, s.Snapshot().State.Pages[1].ID, s.Snapshot().State.Pages[1]))
		},
		"the same file is inserted": func(t *testing.T, s *Session) {
			path := filepath.Join(t.TempDir(), "other.pdf")
			require.NoError(t, os.WriteFile(path, oneListForAll(""), 0o600))
			edit(t, s, `{"type":"pages.insert","after":"P1","from":{"kind":"file","path":"`+path+`","range":"2-3"}}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, oneListForAll(""), "")
			change(t, s)
			count := len(s.Snapshot().State.Pages)
			mark(t, s, 0, pictureArea)
			require.False(t, apply(t, s).Pages[0].Picture)
			printed, err := s.printed(t.Context(), s.Snapshot().State, engine.Sheet{Pages: []int{0, 1, 2}})
			require.NoError(t, err)
			assert.False(t, pixelsLeft(t, printed), "on paper")

			next := saveRedacted(t, s)
			assert.False(t, pixelsLeft(t, contents(t, next.Snapshot().Path)))
			require.Len(t, next.Snapshot().State.Pages, count)
			assert.Equal(t, []string{"stays"}, textOf(t, st, next.Source(next.base), 0))
			assert.Equal(t, []string{"second"}, textOf(t, st, next.Source(next.base), 1))
		})
	}
}

func TestARedactionIsRememberedWithoutItsPage(t *testing.T) {
	for name, asPicture := range map[string]bool{"content": false, "picture": true} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, oneListForAll(""), "")
			mark(t, s, 0, pictureArea)
			page := s.Snapshot().State.Pages[0].ID
			with := ""
			if asPicture {
				with = `"` + page + `"`
			}
			edit(t, s, `{"type":"redact.apply","picture":[`+with+`]}`)
			edit(t, s, `{"type":"pages.delete","pages":["P0"]}`)
			next := saveRedacted(t, s)
			assert.False(t, pixelsLeft(t, contents(t, next.Snapshot().Path)))
			assert.Equal(t, []string{"second"}, textOf(t, st, next.Source(next.base), 0))
		})
	}

	st := saveStore(t)
	s := openEditing(t, st, oneListForAll(""), "")
	mark(t, s, 0, pictureArea)
	apply(t, s)
	edit(t, s, `{"type":"pages.delete","pages":["P0"]}`)
	for range 2 {
		require.Equal(t, true, s.Document()["needsName"])
		_, err := s.Undo(s.Snapshot().Rev)
		require.NoError(t, err)
	}
	assert.Equal(t, false, s.Document()["needsName"], "the redaction was undone")
	saved, err := s.Save(t.Context(), SaveOptions{})
	require.NoError(t, err)
	assert.True(t, pixelsLeft(t, contents(t, saved.Path)))
}

func TestTheTagsOfADeletedRedactedPageGo(t *testing.T) {
	for name, elements := range map[string][]string{
		"of one page each": {"<</Type/StructElem/S/Text#20body/P 8 0 R/Pg 3 0 R/K[0 1]>>", "<</Type/StructElem/S/Text#20body/P 8 0 R/Pg 4 0 R/K[0]>>"},
		"of both pages": {"<</Type/StructElem/S/P/P 8 0 R/Pg 3 0 R/K[0]>>",
			"<</Type/StructElem/S/P/P 8 0 R/Pg 3 0 R/ActualText(Quavondrel two)/K[0<</Type/MCR/Pg 4 0 R/MCID 0>>]>>"},
	} {
		t.Run(name, func(t *testing.T) {
			data := around("/MarkInfo<</Marked true>>/StructTreeRoot 7 0 R", "/StructParents 0", "/StructParents 1",
				"/P<</MCID 0>>BDC BT /F1 12 Tf 60 700 Td (Quavondrel) Tj ET EMC /P<</MCID 1>>BDC BT /F1 12 Tf 60 600 Td (one) Tj ET EMC",
				append([]string{"<</Type/StructTreeRoot/K[8 0 R]/RoleMap<</Text#20body/P>>/ParentTree<</Nums[0[9 0 R 9 0 R]1[10 0 R]]>>>>",
					"<</Type/StructElem/S/Document/P 7 0 R/Pg 3 0 R/K[9 0 R 10 0 R]>>"}, elements...)...)
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			mark(t, s, 0, [4]float64{50, 690, 300, 720})
			apply(t, s)
			edit(t, s, `{"type":"pages.delete","pages":["P0"]}`)
			next := saveRedacted(t, s)
			hasNone(t, contents(t, next.Snapshot().Path), "")
			assert.Equal(t, []string{"two"}, textOf(t, st, next.Source(next.base), 0))
			f, catalog := parsed(t, contents(t, next.Snapshot().Path), "")
			root, err := f.DereferenceDict(catalog["StructTreeRoot"])
			require.NoError(t, err)
			assert.NotEmpty(t, root["K"], "the other page keeps its tags")
		})
	}
}

// The same file can be in a document twice. Its tags aren't left over then where nobody marked anything.
func TestAPageOfTheSameFileThatIsNotRedactedStays(t *testing.T) {
	data := around("/MarkInfo<</Marked true>>/StructTreeRoot 7 0 R", "/StructParents 0", "/StructParents 1",
		"/P<</MCID 0>>BDC BT /F1 12 Tf 60 700 Td (Quavondrel) Tj ET EMC",
		"<</Type/StructTreeRoot/K[8 0 R]/ParentTree<</Nums[0[8 0 R]1[8 0 R]]>>>>",
		"<</Type/StructElem/S/P/P 7 0 R/Pg 3 0 R/ActualText(Quavondrel two)/K[0<</Type/MCR/Pg 4 0 R/MCID 0>>]>>")
	for _, redacted := range []int{0, 2} {
		st := saveStore(t)
		s := openEditing(t, st, data, "")
		edit(t, s, insertAfter(t, s, 1, data))
		mark(t, s, redacted, [4]float64{50, 690, 300, 720})
		apply(t, s)
		next := saveRedacted(t, s)
		assert.Empty(t, textOf(t, st, next.Source(next.base), redacted))
		assert.Equal(t, []string{"Quavondrel"}, textOf(t, st, next.Source(next.base), 2-redacted))
	}
}

// What was redacted counts longer than the steps to undo go back.
func TestARedactionOfAnInsertedPageOutlivesItsHistory(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	edit(t, s, insertAfter(t, s, 0, oneListForAll("")))
	mark(t, s, 1, pictureArea)
	edit(t, s, `{"type":"redact.apply","picture":[]}`)
	edit(t, s, `{"type":"pages.delete","pages":["P1","P2","P3"]}`)
	const steps = 210 // more than are kept
	for range steps {
		edit(t, s, `{"type":"pages.rotate","pages":["P0"],"by":90}`)
	}
	saveRedacted(t, s)
}

// A page that comes from a redacted one keeps what it knows, also when it was cut before the redaction was undone.
func TestARedactedPageThatIsPastedAndDeletedIsRemembered(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, oneListForAll(""), "")
	mark(t, s, 0, pictureArea)
	apply(t, s)
	redacted := s.Snapshot().State.Pages[0]
	paste := copyOp(t, "", redacted)
	_, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	require.Equal(t, false, s.Document()["needsName"])
	edit(t, s, paste)
	pasted := s.Snapshot().State.Pages[0].ID
	edit(t, s, `{"type":"pages.delete","pages":["`+pasted+`"]}`)
	assert.Equal(t, true, s.Document()["needsName"])
}

const (
	wholePicture = "q 100 0 0 10 60 300 cm /Im1 Do Q "
	cutPicture   = "q 60 300 10 10 re W n 100 0 0 10 60 300 cm /Im1 Do Q "
)

// What a page cuts off can't be seen there, but it is in the file.
func TestAPictureInAnAreaStaysOnlyWhereAnotherPageShowsIt(t *testing.T) {
	for name, test := range map[string]struct {
		other string
		stays bool
	}{
		"as a whole":                     {wholePicture, true},
		"in a frame around it":           {"q 50 290 120 30 re W n 100 0 0 10 60 300 cm /Im1 Do Q", true},
		"cut":                            {cutPicture, false},
		"half outside of the page":       {"q 100 0 0 10 -60 300 cm /Im1 Do Q", false},
		"too small to be seen":           {"q 0 0 0 0 60 300 cm /Im1 Do Q", false},
		"on a page that no one can read": {"<< /X (", false},
		"cut and as a whole":             {cutPicture + wholePicture, true},
	} {
		t.Run(name, func(t *testing.T) {
			// A page that becomes a picture or goes leaves the same behind.
			for _, way := range []string{"", "picture", "deleted"} {
				st := saveStore(t)
				s := openEditing(t, st, oneListForAll(test.other), "")
				mark(t, s, 0, pictureArea)
				if way == "" {
					found, err := s.CheckRedaction(t.Context())
					if !test.stays {
						require.Equal(t, CodeRedact, code(err))
						continue
					}
					require.NoError(t, err)
					require.False(t, found.Pages[0].Picture)
				}
				with := ""
				if way == "picture" {
					with = `"` + s.Snapshot().State.Pages[0].ID + `"`
				}
				edit(t, s, `{"type":"redact.apply","picture":[`+with+`]}`)
				if way == "deleted" {
					edit(t, s, `{"type":"pages.delete","pages":["P0"]}`)
				}
				path := filepath.Join(t.TempDir(), "redacted.pdf")
				_, err := s.Save(t.Context(), SaveOptions{Path: path})
				if !test.stays {
					require.Equal(t, CodeRedact, code(err), way)
					require.NoFileExists(t, path)
					continue
				}
				require.NoError(t, err)
				assert.True(t, pixelsLeft(t, contents(t, path)))
			}
		})
	}
}

// A form is only as large as its frame, however large the area is.
func TestAFormInAnAreaStaysWhereAnotherPageShowsIt(t *testing.T) {
	for name, test := range map[string]struct {
		place   string
		refused bool
	}{
		"at the edge of the page": {"1 0 0 1 480 300 cm", false},
		"over the edge":           {"1 0 0 1 520 300 cm", true},
	} {
		t.Run(name, func(t *testing.T) {
			page := func(content int) string {
				return fmt.Sprintf("<</Type/Page/Parent 2 0 R/Resources<</XObject<</Fm 7 0 R>>>>/MediaBox[0 0 595 842]/Contents %d 0 R>>", content)
			}
			st := saveStore(t)
			s := openEditing(t, st, written("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]>>", page(5), page(6),
				stream("", "q 1 0 0 1 60 700 cm /Fm Do Q"), stream("", "q "+test.place+" /Fm Do Q"),
				stream("/Type/XObject/Subtype/Form/BBox[0 0 100 20]/Resources<</Font<</F1 "+plainFont+">>>>", "BT /F1 12 Tf 2 4 Td (Quavondrel) Tj ET")), "")
			mark(t, s, 0, pictureArea)
			found, err := s.CheckRedaction(t.Context())
			if test.refused {
				require.Equal(t, CodeRedact, code(err))
				return
			}
			require.NoError(t, err)
			require.False(t, found.Pages[0].Picture)
			apply(t, s)
			next := saveRedacted(t, s)
			assert.Empty(t, textOf(t, st, next.Source(next.base), 0))
			assert.Equal(t, []string{"Quavondrel"}, textOf(t, st, next.Source(next.base), 1))
		})
	}
}

func TestTheCheckNamesPagesThatStillShowAMarkedPicture(t *testing.T) {
	const none = ""
	for name, test := range map[string]struct {
		first  string
		others []string
		change func(t *testing.T, s *Session)
		also   []int
	}{
		"nowhere":                             {none, []string{none, pdftest.ShowOther}, nil, []int{}},
		"on two pages":                        {none, []string{pdftest.ShowPicture, none, pdftest.ShowTwin}, nil, []int{1, 3}},
		"the page that shows it cut isn't":    {none, []string{pdftest.CutPicture, pdftest.ShowPicture}, nil, []int{2}},
		"once more on the page itself":        {pdftest.ShowPicture, []string{none}, nil, []int{0}},
		"of a page that becomes a picture":    {pdftest.ShowPattern, []string{pdftest.ShowPicture}, nil, []int{1}},
		"of two, but only one is in the area": {pdftest.ShowPattern + pdftest.ShowOther, []string{pdftest.ShowOther, pdftest.ShowPicture}, nil, []int{2}},
		"on a page of the same file": {none, []string{pdftest.ShowPicture}, func(t *testing.T, s *Session) {
			edit(t, s, insertAfter(t, s, 1, pdftest.SamePicture(none, pdftest.ShowPicture)))
		}, []int{1, 2, 3}},
	} {
		t.Run(name, func(t *testing.T) {
			s := openEditing(t, saveStore(t), pdftest.SamePicture(test.first, test.others...), "")
			if test.change != nil {
				test.change(t, s)
			}
			mark(t, s, 0, pdftest.PictureArea)
			found, err := s.CheckRedaction(t.Context())
			require.NoError(t, err)
			assert.Equal(t, strings.Contains(test.first, pdftest.ShowPattern), found.Pages[0].Picture)
			also := []string{}
			for _, page := range test.also {
				also = append(also, s.Snapshot().State.Pages[page].ID)
			}
			assert.Equal(t, also, found.AlsoOn)
		})
	}
}

func TestACutPictureIsAlsoFoundInACopyOfTheFileAndAfterMoreRedactions(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, s *Session){
		"in another file with the same bytes": func(t *testing.T, s *Session) {
			path := filepath.Join(t.TempDir(), "other.pdf")
			require.NoError(t, os.WriteFile(path, oneListForAll(cutPicture), 0o600))
			edit(t, s, `{"type":"pages.insert","after":"P2","from":{"kind":"file","path":"`+path+`","range":"2"}}`)
			edit(t, s, `{"type":"pages.delete","pages":["P1"]}`)
		},
		"after another area of the page": func(t *testing.T, s *Session) {
			mark(t, s, 0, [4]float64{50, 590, 300, 620})
			edit(t, s, `{"type":"redact.apply","picture":[]}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := openEditing(t, saveStore(t), oneListForAll(cutPicture), "")
			change(t, s)
			mark(t, s, 0, pictureArea)
			_, err := s.CheckRedaction(t.Context())
			assert.Equal(t, CodeRedact, code(err))
		})
	}
}

func TestAPageThatShowsAPictureTwiceKeepsNoHiddenPartOfIt(t *testing.T) {
	for name, test := range map[string]struct {
		again          string
		picture, stays bool
	}{
		"as a whole": {wholePicture, false, true},
		"cut":        {cutPicture, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			data := strings.Replace(string(oneListForAll("")), "(stays) Tj ET", "(stays) Tj ET "+test.again, 1)
			s := openEditing(t, st, []byte(data), "")
			mark(t, s, 0, pictureArea)
			assert.Equal(t, test.picture, apply(t, s).Pages[0].Picture)
			next := saveRedacted(t, s)
			assert.Equal(t, test.stays, pixelsLeft(t, contents(t, next.Snapshot().Path)))
			assert.Equal(t, []string{"stays"}, textOf(t, st, next.Source(next.base), 0))
		})
	}
}

// letters returns what each glyph of the TrueType fonts in a file is, in their order. known has the letters by outline.
func letters(t *testing.T, data []byte, known map[string]string) (fonts []string) {
	t.Helper()
	eachFont(t, data, func(f *model.Context, font types.Dict, meanings map[int]string) {
		program := programOf(t, f, font, "FontFile2")
		order := ""
		for index, outline := range outlinesOf(program) {
			if len(outline) == 0 {
				continue
			}
			letter, ok := known[outline]
			if !ok {
				// Here the numbers of glyphs are the codes.
				require.NotEmpty(t, meanings[index], "a glyph that no code leads to")
				letter = meanings[index]
				known[outline] = letter
			}
			order += letter
		}
		fonts = append(fonts, order)
	})
	return fonts
}

func eachFont(t *testing.T, data []byte, do func(f *model.Context, font types.Dict, meanings map[int]string)) {
	t.Helper()
	f, _ := parsed(t, data, "")
	seen := map[string]bool{}
	var walk func(o types.Object)
	walk = func(o types.Object) {
		if ref, ok := o.(types.IndirectRef); ok {
			if seen[ref.String()] {
				return
			}
			seen[ref.String()] = true
		}
		found, err := f.Dereference(o)
		require.NoError(t, err)
		switch found := found.(type) {
		case types.StreamDict:
			walk(found.Dict)
		case types.Array:
			for _, entry := range found {
				walk(entry)
			}
		case types.Dict:
			if kind := found.Type(); kind != nil && *kind == "Font" && found["DescendantFonts"] == nil && found["FontDescriptor"] != nil || found["CharProcs"] != nil {
				do(f, found, meaningsOf(t, f, found["ToUnicode"]))
			}
			for _, entry := range found {
				walk(entry)
			}
		}
	}
	walk(*f.Root)
}

func unpackedOf(t *testing.T, f *model.Context, o types.Object) []byte {
	t.Helper()
	if o == nil {
		return nil
	}
	content, _, err := f.DereferenceStreamDict(o)
	require.NoError(t, err)
	require.NotNil(t, content)
	require.NoError(t, content.DecodeWithLimit(1<<26))
	return content.Content
}

func programOf(t *testing.T, f *model.Context, font types.Dict, key string) []byte {
	t.Helper()
	descriptor, err := f.DereferenceDict(font["FontDescriptor"])
	require.NoError(t, err)
	return unpackedOf(t, f, descriptor[key])
}

var (
	single  = regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>`)
	section = regexp.MustCompile(`(?s)beginbf(char|range)(.*?)endbf`)
	ranged  = regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>\s*(?:<([0-9A-Fa-f]+)>|\[(.*?)\])`)
)

func meaningsOf(t *testing.T, f *model.Context, o types.Object) map[int]string {
	t.Helper()
	found := map[int]string{}
	number := func(digits string) int {
		n, err := strconv.ParseInt(digits, 16, 32)
		require.NoError(t, err)
		return int(n)
	}
	text := func(digits string) string {
		var units []uint16
		for i := 0; i+4 <= len(digits); i += 4 {
			units = append(units, uint16(number(digits[i:i+4])))
		}
		return string(utf16.Decode(units))
	}
	for _, part := range section.FindAllStringSubmatch(string(unpackedOf(t, f, o)), -1) {
		if part[1] == "char" {
			for _, pair := range single.FindAllStringSubmatch(part[2], -1) {
				found[number(pair[1])] = text(pair[2])
			}
			continue
		}
		for _, r := range ranged.FindAllStringSubmatch(part[2], -1) {
			require.Equal(t, r[1], r[2], "a range of more than one code")
			found[number(r[1])] = text(r[3])
		}
	}
	return found
}

// outlinesOf returns the data of all glyphs of a TrueType font.
func outlinesOf(font []byte) (list []string) {
	table := func(name string) []byte {
		for i := range int(binary.BigEndian.Uint16(font[4:])) {
			entry := font[12+16*i:]
			if string(entry[:4]) == name {
				from := binary.BigEndian.Uint32(entry[8:])
				return font[from:][:binary.BigEndian.Uint32(entry[12:])]
			}
		}
		return nil
	}
	places, outlines := table("loca"), table("glyf")
	long := binary.BigEndian.Uint16(table("head")[50:]) != 0
	var starts []int
	for i := 0; i < len(places); {
		if long {
			starts, i = append(starts, int(binary.BigEndian.Uint32(places[i:]))), i+4
		} else {
			starts, i = append(starts, 2*int(binary.BigEndian.Uint16(places[i:]))), i+2
		}
	}
	for i := range len(starts) - 1 {
		list = append(list, strings.TrimRight(string(outlines[starts[i]:starts[i+1]]), "\x00"))
	}
	return list
}

// LibreOffice numbers the glyphs in the order in which the text has them.
func TestTheGlyphsOfAFontDoNotSpellWhatIsGone(t *testing.T) {
	st := saveStore(t)
	data := contents(t, "../redact/testdata/office.pdf")
	known := map[string]string{}
	before := letters(t, data, known)
	require.True(t, slices.ContainsFunc(before, func(order string) bool { return strings.HasPrefix(order, "Dear") }), "the first word of the text: %v", before)
	s := openEditing(t, st, data, "")
	first := areaOf(t, s, 0, "Dear")
	mark(t, s, 0, first)
	require.False(t, apply(t, s).Pages[0].Picture)
	next := saveRedacted(t, s)

	shown := strings.Join(textOf(t, st, next.Source(next.base), 0), "")
	after := letters(t, contents(t, next.Snapshot().Path), known)
	require.Len(t, after, len(before))
	for _, order := range after {
		assert.True(t, slices.IsSorted([]rune(order)), order)
		for _, letter := range order {
			assert.Contains(t, shown, string(letter), "a glyph of a character that no page shows")
		}
	}
	require.NotContains(t, shown, "D")
	assert.NotContains(t, strings.Join(after, ""), "D")
}

func areaOf(t *testing.T, s *Session, page int, word string) (area [4]float64) {
	t.Helper()
	p := s.Snapshot().State.Pages[page]
	require.NoError(t, s.store.Engine.With(t.Context(), s.Source(p.Source), engine.Interactive, func(d engine.Doc) error {
		text, err := d.Text(p.Index)
		before, _, found := strings.Cut(string(text.Runes), word)
		require.True(t, found, word)
		at := len([]rune(before))
		area = text.Boxes[at]
		for _, box := range text.Boxes[at:][:len([]rune(word))] {
			area = [4]float64{min(area[0], box[0]), min(area[1], box[1]), max(area[2], box[2]), max(area[3], box[3])}
		}
		return err
	}))
	return area
}

// The files have fonts of all kinds, as real programs write them.
func TestFontsOfRealProgramsHaveOnlyWhatIsShown(t *testing.T) {
	marks := regexp.MustCompile(`[A-Z]{6}\+`)
	for _, name := range []string{"latex", "typst", "office", "ghostscript", "matplotlib", "cairo"} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			data := contents(t, "../redact/testdata/"+name+".pdf")
			s := openEditing(t, st, data, "")
			text := strings.Fields(strings.Join(textOf(t, st, s.Source(s.base), 0), " "))
			word := slices.MaxFunc(text, func(a, b string) int { return len(a) - len(b) })
			mark(t, s, 0, areaOf(t, s, 0, word))
			apply(t, s)
			next := saveRedacted(t, s)
			// A file that was redacted once can be redacted again.
			require.NoError(t, next.SetMode(Edit))
			text = strings.Fields(strings.Join(textOf(t, st, next.Source(next.base), 0), " "))
			word = slices.MaxFunc(text, func(a, b string) int { return len(a) - len(b) })
			mark(t, next, 0, areaOf(t, next, 0, word))
			apply(t, next)
			next = saveRedacted(t, next)
			saved := contents(t, next.Snapshot().Path)
			before, _ := parsed(t, data, "")
			after, _ := parsed(t, saved, "")
			require.Len(t, after.ID, 2)
			assert.NotContains(t, before.ID, after.ID[0], "some programs make the mark of a file from its text")
			for _, old := range marks.FindAll(data, -1) {
				assert.NotContains(t, string(saved), string(old), "some programs make these letters from the characters of a font")
			}
			eachFont(t, saved, func(f *model.Context, font types.Dict, meanings map[int]string) {
				for _, key := range []string{"FontFile", "FontFile2", "FontFile3"} {
					if program := programOf(t, f, font, key); program != nil {
						for _, old := range marks.FindAll(program, -1) {
							assert.True(t, bytes.HasPrefix(old, []byte("AAAA")), "%s", old)
						}
					}
				}
				if font["Subtype"] == types.Name("CIDFontType0") || font["Subtype"] == types.Name("CIDFontType2") {
					return // the font above it has the meanings
				}
				var order []string
				for code := range 256 {
					if meaning, ok := meanings[code]; ok && code != ' ' {
						order = append(order, meaning)
					}
				}
				assert.True(t, slices.IsSorted(order), "%q", order)
			})
		})
	}
}

// linked has targets with names, as programs make them from headings.
func linked() []byte {
	page := func(more string) string {
		return "<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Resources<</Font<</F1 " + plainFont + ">>>>" + more + ">>"
	}
	link := func(top int, where string) string {
		return fmt.Sprintf("<</Type/Annot/Subtype/Link/Rect[10 %d 50 %d]/%s>>", top-20, top, where)
	}
	return written("<</Type/Catalog/Pages 2 0 R/Names<</Dests<</Names[(Quavondrel deal)[3 0 R/XYZ 60 712 0](z)<</D[4 0 R/XYZ 0 500 null]>>]>>>>"+
		"/Dests<</Quavondrel.old[4 0 R/XYZ 0 300 0]>>/Outlines 8 0 R/OpenAction<</S/GoTo/D(z)>>>>",
		"<</Type/Pages/Count 3/Kids[3 0 R 4 0 R 5 0 R]>>",
		page("/Contents 6 0 R"), page("/Contents 7 0 R"),
		page("/Annots["+link(800, "Dest(Quavondrel deal)")+link(700, "A<</S/GoTo/D/Quavondrel.old>>")+link(600, "A<</S/GoTo/D(z)>>")+
			link(500, "A<</S/GoTo/D(nowhere)>>")+link(400, "A<</S/URI/URI(https://example.org)/Next<</S/GoTo/D(Quavondrel deal)>>>>")+"]"),
		stream("", "BT /F1 12 Tf 60 700 Td (Quavondrel deal) Tj ET"), stream("", "BT /F1 12 Tf 60 700 Td (two) Tj ET"),
		"<</Type/Outlines/First 9 0 R/Last 9 0 R/Count 1>>", "<</Title(Second)/Parent 8 0 R/A<</S/GoTo/D(z)>>>>")
}

func TestLinksFindTheirPlaceAfterItsNameIsGone(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, linked(), "")
	links := func(s *Session) (found []string) {
		pages := s.Snapshot().State.Pages
		info, err := s.PageInfo(t.Context(), pages[2].ID)
		require.NoError(t, err)
		for _, link := range info.Links {
			at := slices.IndexFunc(pages, func(p *doc.Page) bool { return p.ID == link.Page })
			found = append(found, fmt.Sprint(at, " ", link.Y, " ", link.URI))
		}
		return found
	}
	before := links(s)
	require.Len(t, before, 4)
	mark(t, s, 0, [4]float64{50, 690, 300, 720})
	found := apply(t, s)
	assert.Empty(t, found.Stays.Found)
	next := saveRedacted(t, s)
	assert.Equal(t, before, links(next))
	hasNone(t, contents(t, next.Snapshot().Path), "")
	outline, err := next.Outline(t.Context())
	require.NoError(t, err)
	require.Len(t, outline, 1)
	require.NotNil(t, outline[0].Page)
	assert.Equal(t, next.Snapshot().State.Pages[1].ID, *outline[0].Page)
}

// around makes a file with a word on its first page, which more objects can have too. They start with number 7.
func around(catalog, first, second, content string, more ...string) []byte {
	page := func(number int, more string) string {
		return fmt.Sprintf("<</Type/Page/Parent 2 0 R/Resources<</Font<</F1 %s>>>>/MediaBox[0 0 595 842]/Contents %d 0 R%s>>", plainFont, number, more)
	}
	if content == "" {
		content = "BT /F1 12 Tf 60 700 Td (Quavondrel) Tj 0 -100 Td (stays) Tj ET"
	}
	return written(append([]string{
		"<</Type/Catalog/Pages 2 0 R" + catalog + ">>", "<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]>>", page(5, first), page(6, second),
		stream("", content), stream("", "/P<</MCID 0>>BDC BT /F1 12 Tf 60 700 Td (two) Tj ET EMC"),
	}, more...)...)
}

func TestAWordAroundItsPageGoesToo(t *testing.T) {
	const tags = "/MarkInfo<</Marked true>>/StructTreeRoot 7 0 R"
	inTags := "/P<</MCID 0>>BDC BT /F1 12 Tf 60 700 Td (Quavondrel) Tj ET EMC /P<</MCID 1>>BDC BT /F1 12 Tf 60 600 Td (stays) Tj ET EMC"
	drawn := func(size int) string {
		return stream("", fmt.Sprintf("1000 0 0 0 1000 1000 d1 0 0 %d 900 re f", size))
	}
	for name, data := range map[string][]byte{
		"an element that only a page leads to": around(tags, "/StructParents 0", "/StructParents 1", inTags,
			"<</Type/StructTreeRoot/K[9 0 R]/ParentTree<</Nums[0[8 0 R]1[9 0 R]]>>>>",
			"<</Type/StructElem/S/P/P 7 0 R/Pg 3 0 R/ActualText(Quavondrel)/K 0>>", "<</Type/StructElem/S/P/P 7 0 R/Pg 4 0 R/K 0>>"),
		"an element without a page": around(tags, "/StructParents 0", "", inTags,
			"<</Type/StructTreeRoot/K[8 0 R]/ParentTree<</Nums[0[8 0 R]]>>>>",
			"<</Type/StructElem/S/P/P 7 0 R/A<</O/Table/Summary(Quavondrel)>>/K 0>>"),
		"the name of a style": around(tags, "/StructParents 0", "/StructParents 1", inTags,
			"<</Type/StructTreeRoot/K[8 0 R 9 0 R]/RoleMap<</Quavondrel/P/Other/H1>>/ClassMap<</Quavondrel<</O/Layout>>>>>>",
			"<</Type/StructElem/S/Quavondrel/C/Quavondrel/P 7 0 R/Pg 3 0 R/K[0 1]>>", "<</Type/StructElem/S/Other/P 7 0 R/Pg 4 0 R/K 0>>"),
		"a highlight without a place": around("", "/Annots[<</Type/Annot/Subtype/Highlight/Rect[60 698 130 712]/QuadPoints[0 0 0 0 0 0 0 0]/C[1 1 0]/Contents(Quavondrel)>>]", "", ""),
		"a layer": around("/OCProperties<</OCGs[7 0 R]/D<</Order[(Quavondrel)[7 0 R]]/AS[<</Event/View/OCGs[7 0 R]/Category[/View]>>]>>>>", "", "", "",
			"<</Type/OCG/Name(Quavondrel)>>"),
		"the name of a style in the content": around("", "", "",
			"/Quavondrel BMC /Quavondrel<</MCID 0>>BDC /Quavondrel MP /Quavondrel<<>>DP BT /F1 12 Tf 60 700 Td (Quavondrel) Tj 0 -100 Td (stays) Tj ET EMC EMC"),
		"entries that nobody knows": around("/MarkInfo<</Marked false/Kind/Quavondrel>>/ViewerPreferences<</Kind/Quavondrel>>/Extensions<</Quavondrel<</ExtensionLevel 1>>>>",
			"", "/Trans<</S/Wipe/Kind/Quavondrel>>/Annots[<</Type/Annot/Subtype/Square/Rect[10 10 30 30]/BS<</W 1/Kind/Quavondrel>>>>]", ""),
		"a legal text":            around("/Legal<</Attestation(Quavondrel)>>", "", "", ""),
		"an article":              around("/Threads[7 0 R]", "/B[8 0 R]", "", "", "<</Type/Thread/F 8 0 R/I<</Title(Quavondrel)>>>>", "<</Type/Bead/T 7 0 R/N 8 0 R/V 8 0 R/P 3 0 R/R[50 690 300 720]>>"),
		"data of another program": around("", "", "/PieceInfo<</App<</Private(Quavondrel)>>>>/Metadata 7 0 R", "", stream("/Type/Metadata/Subtype/XML", "Quavondrel")),
		"a file of another page":  around("", "", "/AF[<</Type/Filespec/F(a)/EF<</F 7 0 R>>>>]", "", stream("/Type/EmbeddedFile", "Quavondrel")),
		"a field's old font": around("/AcroForm<</Fields[]/DR<</Font<</Own 7 0 R>>>>>>", "", "", "",
			"<</Type/Font/Subtype/Type1/BaseFont/Quavondrel/FirstChar 65/LastChar 66/Widths[500 600]/Encoding<</Differences[65/Quavondrel/B]>>>>"),
		"the name of a drawn letter": written("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
			"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Resources<</Font<</F1 5 0 R>>>>/Contents 4 0 R>>",
			stream("", "BT /F1 12 Tf 60 700 Td (a) Tj 0 -100 Td (b) Tj ET"),
			"<</Type/Font/Subtype/Type3/Name/Quavondrel/FontBBox[0 0 1000 1000]/FontMatrix[0.001 0 0 0.001 0 0]/CharProcs<</Quavondrel 6 0 R/b 7 0 R>>"+
				"/Encoding<</Differences[97/Quavondrel/b]>>/FirstChar 97/LastChar 98/Widths[1000 1000]/Resources<<>>>>", drawn(900), drawn(500)),
	} {
		t.Run(name, func(t *testing.T) {
			require.NotEmpty(t, pdftest.Mentions(t, data, "", pdftest.SecretWord))
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			mark(t, s, 0, [4]float64{50, 690, 300, 720})
			found := apply(t, s)
			assert.False(t, found.Pages[0].Picture)
			assert.Equal(t, Stays{Found: []string{}, Pages: []string{}}, found.Stays)
			hasNone(t, contents(t, saveRedacted(t, s).Snapshot().Path), "")
		})
	}
}

func TestTheCheckNamesEveryPlaceThatKeepsAWord(t *testing.T) {
	data := around("/MarkInfo<</Marked true>>/StructTreeRoot 7 0 R/OCProperties<</OCGs[9 0 R]/D<</OFF[9 0 R]>>>>/AF[10 0 R]/AcroForm<</Fields[12 0 R]>>"+
		"/PageLabels<</Nums[0<</P(Quavondrel )/S/D>>]>>/Names<</JavaScript<</Names[(a)<</S/JavaScript/JS(// Quavondrel)>>]>>>>",
		"", "/StructParents 1/Annots[12 0 R<</Type/Annot/Subtype/Text/Rect[10 10 30 30]/Contents(about Quavondrel)>>"+
			"<</Type/Annot/Subtype/Link/Rect[90 10 130 30]/A<</S/URI/URI(https://example.org/Quavondrel)>>/OC 9 0 R>>]", "",
		"<</Type/StructTreeRoot/K[8 0 R]/ParentTree<</Nums[1[8 0 R]]>>>>", "<</Type/StructElem/S/P/P 7 0 R/Pg 4 0 R/Alt(a Quavondrel)/K 0>>",
		"<</Type/OCG/Name(Quavondrel notes)>>", "<</Type/Filespec/F(a.txt)/EF<</F 11 0 R>>>>", stream("/Type/EmbeddedFile", "to Quavondrel"),
		"<</Type/Annot/Subtype/Widget/FT/Tx/T(a)/Rect[50 10 80 50]/TU(Quavondrel)>>")
	st := saveStore(t)
	s := openEditing(t, st, data, "")
	mark(t, s, 0, [4]float64{50, 690, 300, 720})
	found := apply(t, s)
	assert.Equal(t, Stays{
		Attachments: 1, Layers: true, LayerNames: true, Scripts: true,
		Found: []string{"attachments", "comments", "fields", "labels", "layers", "links", "scripts"}, Pages: []string{s.Snapshot().State.Pages[1].ID},
	}, found.Stays)
	assert.Equal(t, []string{"stays"}, textOf(t, st, saveRedacted(t, s).Source("s1"), 0))
}

func TestTooManyAnnotationsToRedactHaveTheirOwnCode(t *testing.T) {
	const annot = "<</Type/Annot/Subtype/Square/Rect[10 10 20 20]/C[1 0 0]>>"
	for _, count := range []int{engine.MaxAnnots, engine.MaxAnnots + 200} {
		st := saveStore(t)
		s := openEditing(t, st, around("", "/Annots["+strings.Repeat(annot, count)+"]", "", ""), "")
		area := [4]float64{50, 690, 300, 720}
		mark(t, s, 0, area)
		_, err := s.CheckRedaction(t.Context())
		assert.Equal(t, engine.CodeTooLarge, code(err), "the check with %d", count)

		edit(t, s, `{"type":"redact.apply","picture":["P0"]}`)
		_, err = s.Save(t.Context(), SaveOptions{Path: filepath.Join(t.TempDir(), "redacted.pdf")})
		assert.Equal(t, engine.CodeTooLarge, code(err), "the save with %d", count)
	}
}

func TestALayerWithNothingLeftOnItGoes(t *testing.T) {
	const layers = "/OCProperties<</OCGs[5 0 R]/D<</OFF[5 0 R]>>>>"
	for name, test := range map[string]struct {
		more  string
		stays bool
	}{
		"all of it is gone":  {"", false},
		"a word stays on it": {"0 -30 Td (kept)Tj ", true},
		"a line stays on it": {"ET 60 650 100 1 re f\fBT ", true},
	} {
		t.Run(name, func(t *testing.T) {
			content := "/OC/Lay BDC BT /F1 12 Tf 60 700 Td (Quavondrel) Tj " + test.more + "ET EMC BT /F1 12 Tf 60 600 Td (stays) Tj ET"
			data := written("<</Type/Catalog/Pages 2 0 R"+layers+">>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
				"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Contents 4 0 R/Resources<</Font<</F1 "+plainFont+">>/Properties<</Lay 5 0 R>>>>>>",
				stream("", content), "<</Type/OCG/Name(Quavondrel notes)>>")
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			mark(t, s, 0, [4]float64{50, 690, 300, 720})
			found := apply(t, s).Stays
			assert.Equal(t, test.stays, found.Layers)
			assert.Equal(t, test.stays, found.LayerNames)
			next := saveRedacted(t, s)
			if !test.stays {
				hasNone(t, contents(t, next.Snapshot().Path), "")
			}
		})
	}
}

// The codes of these fonts can't be changed, because only a list outside of the file says what they mean.
func TestAFontThatCanNotBeChangedMakesItsPageAPicture(t *testing.T) {
	composite := func(widths string) string {
		return "<</Type/Font/Subtype/Type0/BaseFont/Ryumin-Light/Encoding/UniJIS-UTF16-H/DescendantFonts[<</Type/Font/Subtype/CIDFontType0" +
			"/BaseFont/Ryumin-Light/CIDSystemInfo<</Registry(Adobe)/Ordering(Japan1)/Supplement 2>>" + widths + "/FontDescriptor<</Type/FontDescriptor" +
			"/FontName/Ryumin-Light/Flags 4/FontBBox[0 0 1000 1000]/ItalicAngle 0/Ascent 800/Descent -200/CapHeight 700/StemV 80>>>>]>>"
	}
	named := "<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding<</Differences[0/Quavondrel/A]>>>>"
	page := func(content int, font string) string {
		return fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Contents %d 0 R/Resources<</Font<</F1 %s>>>>>>", content, font)
	}
	const text = "BT /F1 20 Tf 60 700 Td <00530065> Tj 0 -100 Td <0001> Tj ET"
	for name, test := range map[string]struct {
		font            string
		shared, refused bool
	}{
		"only there":                             {composite("/W[1[500 600]]"), false, false},
		"on another page too":                    {composite("/W[1[500 600]]"), true, true},
		"on another page, with widths downwards": {composite("/W2[1[-500 600 700]]"), true, true},
		"on another page, but it says nothing":   {composite(""), true, false},
		"with a word as a name":                  {named, false, false},
		"with a word as a name, on another page": {named, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			second := page(5, plainFont)
			if test.shared {
				second = page(5, "6 0 R")
			}
			st := saveStore(t)
			s := openEditing(t, st, written("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]>>",
				page(5, "6 0 R"), second, stream("", text), test.font), "")
			mark(t, s, 0, [4]float64{50, 690, 300, 730})
			found, err := s.CheckRedaction(t.Context())
			if test.refused {
				assert.Equal(t, CodeRedact, code(err))
				return
			}
			require.NoError(t, err)
			assert.True(t, found.Pages[0].Picture)
			apply(t, s)
			saved := string(contents(t, saveRedacted(t, s).Snapshot().Path))
			assert.Equal(t, test.shared, strings.Contains(saved, "Ryumin"))
			assert.NotContains(t, saved, "Quavondrel")
		})
	}
}
