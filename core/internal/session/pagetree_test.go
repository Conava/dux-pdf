package session

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// linesOf are the texts of the pages for a reader that shows nothing in place of a font that is missing.
func linesOf(t *testing.T, path, password string) []string {
	t.Helper()
	pages := strings.Split(poppler(t, "pdftotext", "-q", "-upw", password, path, "-"), "\f")
	for i := range pages {
		pages[i] = strings.TrimSpace(pages[i])
	}
	return pages[:len(pages)-1]
}

// keepsPages saves the document and compares each page with the one it was made from.
func keepsPages(t *testing.T, st *Store, s *Session, password string, texts map[string][]string) {
	t.Helper()
	state := s.Snapshot().State
	path := save(t, s, SaveOptions{Path: filepath.Join(t.TempDir(), "saved.pdf")}).Path
	written := openedSource(t, contents(t, path), password)
	defer st.Engine.Forget(written)
	lines := linesOf(t, path, password)
	require.Len(t, lines, len(state.Pages))
	for i, page := range state.Pages {
		want := ""
		if known := texts[page.Source]; known != nil {
			want = known[page.Index]
		}
		assert.Equal(t, want, lines[i], "page %d", i+1)
		assert.Equal(t, pictureOf(t, st, s.Source(page.Source), page.Index, page.Rotation), pictureOf(t, st, written, i, 0), "page %d", i+1)
	}
}

func TestPagesKeepWhatTheyInheritFromThePageTree(t *testing.T) {
	other := filepath.Join(t.TempDir(), "other.pdf")
	require.NoError(t, os.WriteFile(other, pdftest.Tree(""), 0o600))
	changes := map[string][]string{
		"moved to the front":    {`{"type":"pages.move","pages":["P6"],"before":"P0"}`},
		"moved to the end":      {`{"type":"pages.move","pages":["P2"],"before":null}`},
		"blank page":            {`{"type":"pages.insert","after":"P1","from":{"kind":"blank"}}`},
		"deleted":               {`{"type":"pages.delete","pages":["P1","P5"]}`},
		"rotated":               {`{"type":"pages.rotate","pages":["P1","P2","P5"],"by":90}`},
		"moved and rotated":     {`{"type":"pages.move","pages":["P2","P4"],"before":"P0"}`, `{"type":"pages.rotate","pages":["P0","P1","P3"],"by":90}`},
		"deleted and moved":     {`{"type":"pages.delete","pages":["P4"]}`, `{"type":"pages.move","pages":["P1"],"before":null}`},
		"blank page at the end": {`{"type":"pages.insert","after":"P6","from":{"kind":"blank"}}`},
		"other file at the end": {`{"type":"pages.insert","after":"P6","from":{"kind":"file","path":"` + other + `"}}`},
		"other file":            {`{"type":"pages.insert","after":"P2","from":{"kind":"file","path":"` + other + `"}}`},
		"other file and moved":  {`{"type":"pages.insert","after":null,"from":{"kind":"file","path":"` + other + `"}}`, `{"type":"pages.move","pages":["P9"],"before":"P1"}`},
	}
	files := map[string][]byte{"plain": pdftest.Tree(""), "turned and cropped root": pdftest.Tree("/Rotate 90/CropBox[10 10 390 290]")}
	for name, data := range files {
		for change, ops := range changes {
			for _, password := range []string{"", "open"} {
				t.Run(fmt.Sprintf("%s/%s/password %q", name, change, password), func(t *testing.T) {
					st := saveStore(t)
					opened := data
					if password != "" {
						opened = encrypted(t, data, ciphers["AES-256"], password, model.PermissionsAll)
					}
					s := openEditing(t, st, opened, password)
					for _, op := range ops {
						edit(t, s, op)
					}
					texts := map[string][]string{s.base: pdftest.TreeTexts()}
					if strings.Contains(change, "other file") {
						for _, page := range s.Snapshot().State.Pages {
							texts[page.Source] = pdftest.TreeTexts()
						}
					}
					keepsPages(t, st, s, password, texts)
				})
			}
		}
	}
}

// nested has a node with pages 1 and 2 and page 3 beside it. The pages of the node take their font and size from it. node
// and first are more entries of the node and of page 1, and second is the content of page 2, which is object 9.
func nested(node, first, second string) []byte {
	page := func(parent int, content, entries string) string {
		return fmt.Sprintf("<</Type/Page/Parent %d 0 R/Contents %s%s>>", parent, content, entries)
	}
	text := func(number int) string {
		content := fmt.Sprintf("BT /F 18 Tf 60 140 Td (Page %d) Tj ET", number)
		return fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(content), content)
	}
	const fonts = "/Resources<</Font<</F 7 0 R>>>>/MediaBox[0 0 300 200]"
	return written(
		"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 3/Kids[3 0 R 6 0 R]/MediaBox[0 0 400 400]>>",
		"<</Type/Pages/Count 2/Kids[4 0 R 5 0 R]"+fonts+node+">>", page(3, "8 0 R", first), page(3, second, ""), page(2, "10 0 R", fonts),
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>", text(1), text(2), text(3),
	)
}

func TestPagesOfADamagedFileKeepWhatTheyInherit(t *testing.T) {
	for name, data := range map[string][]byte{
		"a node above itself":                    nested("/Parent 3 0 R", "", "9 0 R"),
		"a node above nothing":                   nested("", "", "9 0 R"),
		"an entry that leads nowhere":            nested("/Parent 2 0 R", "/Resources 99 0 R", "9 0 R"),
		"a wrong place for the table of objects": bytes.Replace(nested("/Parent 2 0 R", "", "9 0 R"), []byte("startxref\n"), []byte("startxref\n9"), 1),
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			edit(t, s, `{"type":"pages.move","pages":["P2"],"before":"P0"}`)
			keepsPages(t, st, s, "", map[string][]string{s.base: {"Page 1", "Page 2", "Page 3"}})
		})
	}
}

func TestPagesOfOtherFilesTakeNothingFromTheRootOfThePageTree(t *testing.T) {
	page := func(content int) string {
		return fmt.Sprintf("<</Type/Page/Parent 2 0 R/Rotate 0/CropBox[0 0 400 300]/Contents %d 0 R>>", content)
	}
	data := written(
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]/MediaBox[0 0 400 300]/CropBox[50 50 350 250]/Rotate 180/Resources<</Font<</F 7 0 R>>>>>>",
		page(5), page(6), stream("", "BT /F 18 Tf 60 140 Td (Page 1) Tj ET"), stream("", "BT /F 18 Tf 60 140 Td (Page 2) Tj ET"),
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
	)
	other := filepath.Join(t.TempDir(), "other.pdf")
	require.NoError(t, os.WriteFile(other, pdftest.Tree(""), 0o600))
	for name, from := range map[string]string{"blank page": `{"kind":"blank"}`, "other file": `{"kind":"file","path":"` + other + `"}`} {
		for _, after := range []string{"P0", "P1"} {
			t.Run(name+" after "+after, func(t *testing.T) {
				st := saveStore(t)
				s := openEditing(t, st, data, "")
				edit(t, s, `{"type":"pages.insert","after":"`+after+`","from":`+from+`}`)
				texts := map[string][]string{s.base: {"Page 1", "Page 2"}}
				for _, page := range s.Snapshot().State.Pages {
					if name == "other file" && page.Source != s.base {
						texts[page.Source] = pdftest.TreeTexts()
					}
				}
				keepsPages(t, st, s, "", texts)
			})
		}
	}
}

func TestAPageInThePlaceOfThePageTreeKeepsItsSizeWhenRedacted(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, written(
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Page/MediaBox[0 0 400 300]/CropBox[20 20 300 250]/Rotate 90/Contents 3 0 R/Resources<</Font<</F 4 0 R>>>>>>",
		stream("", "BT /F 18 Tf 60 140 Td (Page 1) Tj ET BT /F 18 Tf 60 60 Td (Rest) Tj ET"), "<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
	), "")
	width, height := s.Snapshot().State.Pages[0].Size()
	mark(t, s, 0, [4]float64{60, 130, 200, 160})
	apply(t, s)
	redacted := saveRedacted(t, s)
	nowWidth, nowHeight := redacted.Snapshot().State.Pages[0].Size()
	assert.Equal(t, [2]float64{width, height}, [2]float64{nowWidth, nowHeight})
	assert.Equal(t, []string{"Rest"}, linesOf(t, redacted.Snapshot().Path, ""))
}

func TestACopyInheritsInThePlaceOfAnEntryThatLeadsNowhere(t *testing.T) {
	st := saveStore(t)
	dead := filepath.Join(t.TempDir(), "dead.pdf")
	require.NoError(t, os.WriteFile(dead, nested("/Parent 2 0 R/Rotate 90/CropBox[20 20 280 190]",
		"/Resources 99 0 R/MediaBox 99 0 R/Rotate 99 0 R/CropBox 99 0 R", "9 0 R"), 0o600))
	s := openEditing(t, st, pdftest.Tree(""), "")
	edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+dead+`"}}`)
	keepsPages(t, st, s, "", map[string][]string{s.base: pdftest.TreeTexts(), s.Snapshot().State.Pages[1].Source: {"Page 1", "Page 2", "Page 3"}})
}

func TestARedactionKeepsPagesWithAnEntryThatLeadsNowhere(t *testing.T) {
	st := saveStore(t)
	data := nested("/Parent 2 0 R", "/Resources 99 0 R", "9 0 R")
	s := openEditing(t, st, data, "")
	mark(t, s, 1, [4]float64{60, 130, 200, 160})
	apply(t, s)
	redacted := saveRedacted(t, s)
	assert.Equal(t, []string{"Page 1", "", "Page 3"}, linesOf(t, redacted.Snapshot().Path, ""))
}

func TestACopyKeepsItsContentWhenAPartOfItIsMissing(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, nested("/Parent 2 0 R", "", "[99 0 R 9 0 R]"), "")
	page := s.Snapshot().State.Pages[1]
	shown := pictureOf(t, st, s.Source(page.Source), page.Index, 0)
	edit(t, s, copyOp(t, page.ID, page))
	path := save(t, s, SaveOptions{}).Path
	written := openedSource(t, contents(t, path), "")
	defer st.Engine.Forget(written)
	assert.Equal(t, shown, pictureOf(t, st, written, 1, 0), "the page")
	assert.Equal(t, shown, pictureOf(t, st, written, 2, 0), "its copy")
	assert.Equal(t, "Page 2", linesOf(t, path, "")[2])
}

func TestALongEntryForManyPagesIsNotWrittenIntoEachOfThem(t *testing.T) {
	const pages = 2000
	objects := []string{"<</Type/Catalog/Pages 2 0 R>>", fmt.Sprintf("<</Type/Pages/Count %d/Kids[3 0 R]>>", pages), ""}
	var kids strings.Builder
	for i := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", i+4)
		objects = append(objects, "<</Type/Page/Parent 3 0 R>>")
	}
	objects[2] = fmt.Sprintf("<</Type/Pages/Parent 2 0 R/Count %d/Kids[%s]/MediaBox[0 0 300 200%s]>>", pages, kids.String(), strings.Repeat(" 0", 50_000))
	st := saveStore(t)
	s := openEditing(t, st, written(objects...), "")
	edit(t, s, `{"type":"pages.move","pages":["P2"],"before":"P0"}`)
	var err error
	made := allocated(func() { _, err = s.Save(t.Context(), SaveOptions{}) })
	assert.Equal(t, engine.CodeTooLarge, code(err))
	assert.Less(t, made, uint64(500), "MB allocated")
}

func TestUnlockedAndRedactedPagesKeepWhatTheyInherit(t *testing.T) {
	st := saveStore(t)
	path := filepath.Join(t.TempDir(), "locked.pdf")
	require.NoError(t, os.WriteFile(path, encrypted(t, pdftest.Tree(""), ciphers["AES-256"], "", model.PermissionsPrint), 0o600))
	s, _, err := st.Open(t.Context(), path, "")
	require.NoError(t, err)
	unlocked, _, err := st.Unlock(t.Context(), s.ID, UnlockOptions{Copy: true})
	require.NoError(t, err)
	require.NoError(t, unlocked.SetMode(Edit))
	texts := map[string][]string{unlocked.base: pdftest.TreeTexts()}
	edit(t, unlocked, `{"type":"pages.move","pages":["P2"],"before":"P1"}`)
	keepsPages(t, st, unlocked, "", texts)

	s = openEditing(t, st, pdftest.Tree(""), "")
	edit(t, s, `{"type":"pages.move","pages":["P2"],"before":"P0"}`)
	before := s.Snapshot().State.Pages
	mark(t, s, 1, [4]float64{60, 130, 200, 160})
	apply(t, s)
	redacted := saveRedacted(t, s)
	want := pdftest.TreeTexts()
	want = append([]string{want[2], "", want[1]}, want[3:]...)
	assert.Equal(t, want, linesOf(t, redacted.Snapshot().Path, ""))
	original := openedSource(t, pdftest.Tree(""), "")
	defer st.Engine.Forget(original)
	for i, page := range redacted.Snapshot().State.Pages {
		if i != 1 {
			assert.Equal(t, pictureOf(t, st, original, before[i].Index, 0), pictureOf(t, st, redacted.Source(page.Source), i, 0), "page %d", i+1)
		}
	}
}

func TestWhatOnlyOtherReadersFindInADamagedFileKeepsNoPageFromBeingSaved(t *testing.T) {
	st := saveStore(t)
	// PDFium finds no stream when a space stands behind its keyword instead of a line break.
	data := bytes.Replace(nested("/Parent 2 0 R", "", "9 0 R"), []byte("stream\nBT /F 18 Tf 60 140 Td (Page 2)"), []byte("stream BT /F 18 Tf 60 140 Td (Page 2)"), 1)
	s := openEditing(t, st, data, "")
	edit(t, s, `{"type":"pages.move","pages":["P2"],"before":"P0"}`)
	edit(t, s, copyOp(t, "", s.Snapshot().State.Pages[2]))
	state := s.Snapshot().State
	path := save(t, s, SaveOptions{}).Path
	written := openedSource(t, contents(t, path), "")
	defer st.Engine.Forget(written)
	for i, page := range state.Pages {
		assert.Equal(t, pictureOf(t, st, s.Source(page.Source), page.Index, 0), pictureOf(t, st, written, i, 0), "page %d", i+1)
	}
}

func TestAPageThatLostItsContentIsNotWritten(t *testing.T) {
	const drawn = "42 54 20 2f 46 20 31 38 20 54 66 20 36 30 20 31 34 30 20 54 64 20 28 50 61 67 65 29 20 54 6a 20 45 54 >"
	data := written(
		"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
		`<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 300]/Contents 4 0 R/Resources<</Font<</F 5 0 R>>/XObject<</X 6 0 R>>
			/ColorSpace<</C[/Indexed/DeviceGray 0<00>]>>/Pattern<</P 7 0 R>>>>>>`,
		stream("/Filter/ASCIIHexDecode", drawn), "<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
		stream("/Type/XObject/Subtype/Form/BBox[0 0 9 9]", "0 0 9 9 re f"),
		stream("/Type/Pattern/PatternType 1/PaintType 1/TilingType 1/BBox[0 0 9 9]/XStep 9/YStep 9/Resources<<>>", "0 0 5 5 re f"),
	)
	length := []byte(fmt.Sprintf("/Length %d", len(drawn)))
	for name, lose := range map[string][2][]byte{
		"fonts":    {[]byte("/Font<<"), []byte("/Lost<<")},
		"pictures": {[]byte("/XObject<<"), []byte("/Lostbox<<")},
		"colors":   {[]byte("/ColorSpace<<"), []byte("/LostSpaces<<")},
		"patterns": {[]byte("/Pattern<<"), []byte("/Lostern<<")},
		"content":  {[]byte("/Contents "), []byte("/Lostones ")},
		// The file stays as long as it was, or its table of objects would be wrong.
		"the end of the content": {[]byte(drawn), []byte(drawn[:30] + "\nendstream\nendobj\n" + strings.Repeat(" ", len(drawn)-48))},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			real := st.Engine
			st.Engine = replacedEngine{Engine: real, assemble: func(ctx context.Context, plan engine.Assembly, w io.Writer) error {
				if plan.Pages[0].Rotation == 0 {
					return real.Assemble(ctx, plan, w)
				}
				var out bytes.Buffer
				if err := real.Assemble(ctx, plan, &out); err != nil {
					return err
				}
				require.Contains(t, out.String(), string(lose[0]))
				data := bytes.ReplaceAll(out.Bytes(), lose[0], lose[1])
				if name == "the end of the content" {
					require.Contains(t, out.String(), string(length))
					data = bytes.Replace(data, length, []byte("/Length 30 "), 1)
				}
				_, err := w.Write(data)
				return err
			}}
			s := openEditing(t, st, data, "")
			before := contents(t, s.Snapshot().Path)
			edit(t, s, rotateFirst)
			_, err := s.Save(t.Context(), SaveOptions{})
			assert.Equal(t, CodeUnbuilt, code(err))
			assert.ErrorContains(t, err, "lost")
			assert.Equal(t, before, contents(t, s.Snapshot().Path))
		})
	}
}
