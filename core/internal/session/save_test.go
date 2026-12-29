package session

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/duxlabs-dev/dux-go/atomicfile"
	"github.com/duxlabs-dev/dux-go/log"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
	"github.com/Conava/dux-pdf/core/internal/pdfwrite"
)

func saveStore(t *testing.T) *Store {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	st, _ := testStore(t)
	return st
}

func openEditing(t *testing.T, st *Store, data []byte, password string) *Session {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.pdf")
	require.NoError(t, os.WriteFile(path, data, 0o640))
	s, _, err := st.Open(t.Context(), path, password)
	require.NoError(t, err)
	require.NoError(t, s.SetMode(Edit))
	return s
}

// P0 to P9 stand for the ids of the first pages.
func edit(t *testing.T, s *Session, op string) {
	t.Helper()
	require.NoError(t, tryEdit(t.Context(), s, op, false))
}

func tryEdit(ctx context.Context, s *Session, op string, confirmed bool) error {
	snap := s.Snapshot()
	for i, page := range snap.State.Pages[:min(10, len(snap.State.Pages))] {
		op = strings.ReplaceAll(op, "P"+strconv.Itoa(i), page.ID)
	}
	_, err := s.Edit(ctx, Mutation{BaseRev: snap.Rev, ConfirmSigned: confirmed}, []byte(op))
	return err
}

const (
	addHighlight = `{"type":"annot.add","annots":[{"page":"P0","kind":"highlight","color":"#ffd54a","text":"why?","quads":[[60,300,300,300,60,320,300,320]]}]}`
	rotateFirst  = `{"type":"pages.rotate","pages":["P0"],"by":90}`
)

func save(t *testing.T, s *Session, o SaveOptions) SaveResult {
	t.Helper()
	saved, err := s.Save(t.Context(), o)
	require.NoError(t, err)
	assert.False(t, s.Document()["dirty"].(bool))
	return saved
}

func contents(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return data
}

func openedSource(t *testing.T, data []byte, password string) *engine.Source {
	t.Helper()
	src, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), password)
	require.NoError(t, err)
	return src
}

func annotsOf(t *testing.T, st *Store, src *engine.Source, page int) []engine.RawAnnot {
	t.Helper()
	var annots []engine.RawAnnot
	require.NoError(t, st.Engine.With(t.Context(), src, engine.Interactive, func(d engine.Doc) (err error) {
		annots, err = d.Annots(page)
		return err
	}))
	return annots
}

func describe(t *testing.T, st *Store, src *engine.Source) (info engine.DocInfo, err error) {
	t.Helper()
	err = st.Engine.With(t.Context(), src, engine.Interactive, func(d engine.Doc) (err error) {
		info, err = d.Info()
		return err
	})
	return info, err
}

func pictureOf(t *testing.T, st *Store, src *engine.Source, page, rotation int) []byte {
	t.Helper()
	var pixels []byte
	require.NoError(t, st.Engine.With(t.Context(), src, engine.Interactive, func(d engine.Doc) error {
		boxes, err := d.Pages()
		if err != nil {
			return err
		}
		w, h := int(boxes[page].Width), int(boxes[page].Height)
		if rotation%2 != 0 {
			w, h = h, w
		}
		pixels = make([]byte, w*h*4)
		return d.Render(engine.RenderRequest{Page: page, Rotation: rotation, W: w, H: h, Width: w, Height: h}, pixels)
	}))
	for i := 3; i < len(pixels); i += 4 {
		pixels[i] = 0
	}
	return pixels
}

func poppler(t *testing.T, name string, args ...string) string {
	t.Helper()
	name = pdftest.Program(t, name)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute) //nolint:forbidigo // only a program that hangs takes this long
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "HOME="+t.TempDir())
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return string(out)
}

// The part is given in points from the top left, and the picture is Poppler's.
func inked(t *testing.T, path string, page int, x, y, w, h int) (count int) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "page")
	poppler(t, "pdftoppm", "-r", "72", "-png", "-singlefile", "-f", strconv.Itoa(page+1), "-l", strconv.Itoa(page+1), path, out)
	picture, err := png.Decode(bytes.NewReader(contents(t, out+".png")))
	require.NoError(t, err)
	for py := y; py < y+h; py++ {
		for px := x; px < x+w; px++ {
			if r, g, b, _ := picture.At(px, py).RGBA(); min(r, g, b) < 0xf000 {
				count++
			}
		}
	}
	return count
}

func leftovers(t *testing.T, path string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		if entry.Name() != filepath.Base(path) {
			names = append(names, entry.Name())
		}
	}
	return names
}

func TestSavedAnnotationsShowInAnotherViewer(t *testing.T) {
	began := time.Now().Truncate(time.Second) // a PDF has no smaller part of a date
	st := saveStore(t)
	s, err := st.New(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "Ada", s.Snapshot().State.Meta.Author)
	assert.Equal(t, false, s.Document()["dirty"])
	assert.Equal(t, Edit, s.Document()["mode"])
	edit(t, s, `{"type":"annot.add","annots":[
		{"page":"P0","kind":"highlight","color":"#ffd54a","text":"","quads":[[60,100,300,100,60,120,300,120]]},
		{"page":"P0","kind":"note","color":"#4c8dff","text":"Größe?","rect":[60,200,20,20]},
		{"page":"P0","kind":"ink","color":"#e5484d","width":4,"text":"","strokes":[[60,300,200,300,200,340]]},
		{"page":"P0","kind":"textbox","color":"#0b1223","fontSize":20,"text":"Ärger, jj\n5 €","rect":[60,400,200,60]}]}`)
	_, err = s.Save(t.Context(), SaveOptions{})
	assert.Equal(t, CodeInvalid, code(err), "a new document has no file yet")
	path := filepath.Join(t.TempDir(), "new.pdf")
	saved := save(t, s, SaveOptions{Path: path})
	assert.Equal(t, SaveResult{Path: path, Title: "new.pdf", SavedRev: 2}, saved)
	assert.Equal(t, path, s.Snapshot().Path)

	for name, y := range map[string]int{"highlight": 100, "note": 200, "ink": 298, "textbox": 400} {
		assert.Greater(t, inked(t, path, 0, 58, y, 200, 24), 30, name)
	}
	src := openedSource(t, contents(t, path), "")
	defer st.Engine.Forget(src)
	assert.Equal(t, "Ada", s.Snapshot().State.Meta.Author)
	annots := annotsOf(t, st, src, 0)
	require.Len(t, annots, 4)
	for _, a := range annots {
		assert.Equal(t, "Ada", a.Author)
		assert.True(t, strings.HasPrefix(a.Name, doc.NamePrefix))
		assert.False(t, a.Modified.Before(began) || a.Modified.After(time.Now()), "modified %v", a.Modified)
	}
	assert.Equal(t, "Größe?", annots[1].Text)
	assert.Equal(t, "Ärger, jj\n5 €", annots[3].Text)
	assert.Equal(t, "#0b1223", annots[3].Color)
	assert.InDelta(t, 20, annots[3].FontSize, 0.001)
	assert.InDelta(t, 4, annots[2].Width, 0.001)
}

func TestPagesKeepTheirPicturesAnnotationsAndPlaces(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Mixed(), "")
	reviewed := filepath.Join(t.TempDir(), "reviewed.pdf")
	require.NoError(t, os.WriteFile(reviewed, pdftest.Annotations(), 0o600))
	edit(t, s, `{"type":"pages.insert","after":"P1","from":{"kind":"file","path":"`+reviewed+`"}}`)
	edit(t, s, `{"type":"pages.insert","after":null,"from":{"kind":"blank"}}`)
	edit(t, s, `{"type":"pages.delete","pages":["P1","P6"]}`)
	edit(t, s, `{"type":"pages.move","pages":["P8","P2"],"before":"P1"}`)
	edit(t, s, `{"type":"pages.rotate","pages":["P2","P5","P7"],"by":90}`)
	state := s.Snapshot().State
	// Of the file: Letter, A3, turned by 90, 180 and 270, both cropped ones. Two of the review, one blank.
	require.Len(t, state.Pages, 10)
	path := save(t, s, SaveOptions{}).Path

	written := openedSource(t, contents(t, path), "")
	defer st.Engine.Forget(written)
	for i, page := range state.Pages {
		from := s.Source(page.Source)
		assert.Equal(t, pictureOf(t, st, from, page.Index, page.Rotation), pictureOf(t, st, written, i, 0), "page %d", i+1)
		assert.Equal(t, annotsOf(t, st, from, page.Index), annotsOf(t, st, written, i), "page %d", i+1)
	}
	assert.Regexp(t, `Pages: +10`, poppler(t, "pdfinfo", path))
	assert.Empty(t, leftovers(t, path))
}

func TestWhatOnlyADeletedPageHadLeavesTheFile(t *testing.T) {
	t.Run("its text and its entry in the contents", func(t *testing.T) {
		st := saveStore(t)
		// The outline and a link lead to the page, and so would keep it.
		s := openEditing(t, st, bytes.ReplaceAll(pdftest.Links(), []byte("Section 3) Tj"), []byte("SECRET-31) Tj")), "")
		require.Contains(t, string(contents(t, s.Snapshot().Path)), "SECRET-31")
		edit(t, s, `{"type":"pages.delete","pages":["P2"]}`)
		edit(t, s, strings.Replace(addHighlight, "P0", "P2", 1))
		path := save(t, s, SaveOptions{}).Path
		assert.NotContains(t, string(contents(t, path)), "SECRET-31")
		again, _, err := st.Open(t.Context(), copyOf(t, path), "")
		require.NoError(t, err)
		outline, err := again.Outline(t.Context())
		require.NoError(t, err)
		require.Len(t, outline, 3)
		assert.Equal(t, again.Snapshot().State.Pages[2].ID, *outline[2].Page)
	})
	t.Run("what its form field holds", func(t *testing.T) {
		whole := bytes.Replace(signed(0, ""), []byte("/Annots[4 0 R]"), []byte("/Annots[4 0 R]/X(SECRET)"), 1)
		last := bytes.Replace(whole, []byte("Kids[3 0 R 6 0 R]"), []byte("Kids[6 0 R 3 0 R]"), 1)
		for name, data := range map[string][]byte{"sound": whole, "last": last, "damaged": bytes.Replace(whole, []byte("startxref\n"), []byte("startxref\n9"), 1)} {
			t.Run(name, func(t *testing.T) {
				st := saveStore(t)
				s := openEditing(t, st, data, "")
				page := "P0"
				if name == "last" {
					page = "P1"
				}
				edit(t, s, `{"type":"pages.delete","pages":["`+page+`"]}`)
				assert.NotContains(t, string(contents(t, save(t, s, SaveOptions{}).Path)), "SECRET")
			})
		}
	})
	t.Run("its fields and tags, until undone", func(t *testing.T) {
		texts := regexp.MustCompile(`(GONE|KEPT)-[\w-]+`)
		all := texts.FindAllString(string(tagged()), -1)
		for name, data := range map[string][]byte{
			"sound": tagged(), "stream": streamed(t, tagged()),
			"damaged": bytes.Replace(tagged(), []byte("startxref\n"), []byte("startxref\n9"), 1),
		} {
			t.Run(name, func(t *testing.T) {
				st := saveStore(t)
				s := openEditing(t, st, data, "")
				complaints := strings.Count(poppler(t, "pdfinfo", s.Snapshot().Path), "Error")
				edit(t, s, rotateFirst)
				path := save(t, s, SaveOptions{}).Path
				assert.ElementsMatch(t, all, texts.FindAllString(string(contents(t, path)), -1), "nothing is lost without a deletion")

				edit(t, s, `{"type":"pages.delete","pages":["P0"]}`)
				save(t, s, SaveOptions{})
				var kept []string
				for _, text := range all {
					if strings.HasPrefix(text, "KEPT") {
						kept = append(kept, text)
					}
				}
				assert.ElementsMatch(t, kept, texts.FindAllString(string(contents(t, path)), -1))
				assert.LessOrEqual(t, strings.Count(poppler(t, "pdfinfo", path), "Error"), complaints)
				_, err := s.Undo(s.Snapshot().Rev)
				require.NoError(t, err)
				save(t, s, SaveOptions{})
				assert.ElementsMatch(t, all, texts.FindAllString(string(contents(t, path)), -1), "undo brings it back")
			})
		}
	})
	t.Run("of an encrypted file", func(t *testing.T) {
		st := saveStore(t)
		for name, c := range ciphers {
			data := encrypted(t, tagged(), c, "open", model.PermissionsAll)
			for form, data := range map[string][]byte{"object": data, "trailer": inTrailer(t, data)} {
				s := openEditing(t, st, data, "open")
				edit(t, s, `{"type":"pages.delete","pages":["P0"]}`)
				path := save(t, s, SaveOptions{}).Path
				texts := regexp.MustCompile(`<([0-9a-fA-F]+)>`).ReplaceAllStringFunc(decrypted(t, contents(t, path), "open"), func(s string) string {
					raw, _ := hex.DecodeString(strings.Trim(s, "<>"))
					return string(raw)
				})
				assert.NotContains(t, texts, "GONE", "%s, %s", name, form)
				assert.Contains(t, texts, "KEPT-both-value", "%s, %s", name, form)
			}
		}
	})
}

func copyOf(t *testing.T, path string) string {
	t.Helper()
	other := filepath.Join(t.TempDir(), "copy.pdf")
	require.NoError(t, os.WriteFile(other, contents(t, path), 0o600))
	return other
}

// The first object is the catalog.
func written(objects ...string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	var table strings.Builder
	for i, object := range objects {
		fmt.Fprintf(&table, "%010d 00000 n \n", b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n%strailer\n<</Size %[1]d/Root 1 0 R>>\nstartxref\n%[3]d\n%%%%EOF\n",
		len(objects)+1, table.String(), b.Len())
	return b.Bytes()
}

func stream(entries, data string) string {
	return fmt.Sprintf("<<%s/Length %d>>\nstream\n%s\nendstream", entries, len(data), data)
}

// Texts with GONE belong only to the first page.
func tagged() []byte {
	widget := "<</Type/Annot/Subtype/Widget/Rect[10 10 90 30]"
	return written(
		"<</Type/Catalog/Pages 2 0 R/MarkInfo<</Marked true>>/StructTreeRoot 13 0 R/AcroForm<</Fields[5 0 R 6 0 R 7 0 R 10 0 R 12 0 R]/CO[5 0 R 6 0 R]/XFA 20 0 R/DA(/Helv 0 Tf 0 g)>>>>",
		"<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]/MediaBox[0 0 200 200]>>",
		"<</Type/Page/Parent 2 0 R/Annots[5 0 R 8 0 R 11 0 R 18 0 R]>>",
		"<</Type/Page/Parent 2 0 R/Annots[6 0 R 9 0 R]>>",
		widget+"/P 3 0 R/FT/Tx/T(GONE-field)/V(GONE-value)>>",
		widget+"/P 4 0 R/FT/Tx/T(KEPT-field)/V(KEPT-value)>>",
		"<</FT/Tx/T(KEPT-both)/V(KEPT-both-value)/Kids[8 0 R 9 0 R]>>",
		widget+"/P 3 0 R/Parent 7 0 R/MK<</CA(GONE-caption)>>>>",
		widget+"/P 4 0 R/Parent 7 0 R>>",
		"<</FT/Tx/T(GONE-parent)/V(GONE-parent-value)/Kids[11 0 R]>>",
		widget+"/P 3 0 R/Parent 10 0 R/T(GONE-child)>>",
		"<</FT/Tx/T(KEPT-nowhere)/V(KEPT-nowhere-value)>>",
		"<</Type/StructTreeRoot/K[14 0 R 19 0 R 21 0 R]>>",
		"<</Type/StructElem/S/Sect/P 13 0 R/Alt(GONE-section)/K[15 0 R<</Type/StructElem/S/P/P 14 0 R/Pg 3 0 R/E(GONE-direct)/K 1>>]>>",
		"<</Type/StructElem/S/P/P 14 0 R/Pg 3 0 R/ActualText(GONE-text)/T(GONE-title)/K[0<</Type/OBJR/Obj 18 0 R>>]>>",
		"<</Type/StructElem/S/P/P 19 0 R/Pg 4 0 R/ActualText(KEPT-text)/Alt(KEPT-alternative)/K 0>>",
		"<</Type/StructElem/S/Span/P 19 0 R/Alt(GONE-span)/K<</Type/MCR/Pg 3 0 R/MCID 2>>>>",
		"<</Type/Annot/Subtype/Text/Rect[50 50 70 70]/P 3 0 R/Contents(GONE-comment)>>",
		"<</Type/StructElem/S/Sect/P 13 0 R/Alt(KEPT-section)/K[16 0 R 17 0 R]>>",
		stream("/X(GONE-XFA)", "<form/>"),
		"<</Type/StructElem/S/Table/P 13 0 R/Pg 3 0 R/Alt(KEPT-table)/K[3<</Type/MCR/Pg 4 0 R/MCID 1>>]>>",
	)
}

// Four squares from left to right are each in a layer: shown, hidden, hidden inside of a form, hidden through a
// membership.
func layered(base string) []byte {
	square := func(x int) string { return fmt.Sprintf("%d 50 20 20 re f\n", x) }
	config := "/OFF[7 0 R 8 0 R 9 0 R]"
	if base == "OFF" {
		config = "/BaseState/OFF/ON[6 0 R]"
	}
	return written(
		"<</Type/Catalog/Pages 2 0 R/OCProperties<</OCGs[6 0 R 7 0 R 8 0 R 9 0 R]/D<<"+config+"/Order[6 0 R 7 0 R]/AS[<</Event/Print/Category[/Print]/OCGs[7 0 R]>>]>>>>>>",
		"<</Type/Pages/Count 1/Kids[3 0 R]/MediaBox[0 0 200 200]/Resources<</Properties<</A 6 0 R/B 7 0 R/D 10 0 R>>/XObject<</X 5 0 R>>>>>>",
		"<</Type/Page/Parent 2 0 R/Contents 4 0 R>>",
		stream("", "/OC /A BDC "+square(10)+"EMC /OC /B BDC "+square(50)+"EMC /X Do /OC /D BDC "+square(130)+"EMC"),
		stream("/Type/XObject/Subtype/Form/BBox[0 0 200 200]/Resources<</Properties<</C 8 0 R>>>>", "/OC /C BDC "+square(90)+"EMC"),
		"<</Type/OCG/Name(Shown)>>", "<</Type/OCG/Name(Hidden)/Usage<</Print<</PrintState/OFF>>>>>>", "<</Type/OCG/Name(Nested)>>", "<</Type/OCG/Name(Member)>>",
		"<</Type/OCMD/OCGs[9 0 R]/P/AllOn>>",
	)
}

func TestHiddenLayersOfInsertedPagesStayHidden(t *testing.T) {
	for name, test := range map[string]struct{ into, from []byte }{
		"no layers before":        {pdftest.Text(1), layered("")},
		"layers before":           {layered(""), layered("OFF")},
		"hidden unless mentioned": {layered("OFF"), layered("")},
		"named like other entries": {pdftest.Text(1), []byte(strings.NewReplacer(
			"/A 6 0 R/B 7 0 R", "/S 6 0 R/A 7 0 R", "/OC /A BDC", "/OC /S BDC", "/OC /B BDC", "/OC /A BDC",
			"/X 5 0 R", "/P 5 0 R", "/X Do", "/P Do",
		).Replace(string(layered(""))))},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, test.into, "")
			other := filepath.Join(t.TempDir(), "layers.pdf")
			require.NoError(t, os.WriteFile(other, test.from, 0o600))
			edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+other+`"}}`)
			path := save(t, s, SaveOptions{}).Path
			require.NotZero(t, inked(t, other, 0, 0, 100, 40, 100))
			require.Zero(t, inked(t, other, 0, 40, 100, 160, 100))
			assert.NotZero(t, inked(t, path, 1, 0, 100, 40, 100))
			assert.Zero(t, inked(t, path, 1, 40, 100, 160, 100))
			into, from, result := openedSource(t, test.into, ""), openedSource(t, test.from, ""), openedSource(t, contents(t, path), "")
			for _, src := range []*engine.Source{into, from, result} {
				defer st.Engine.Forget(src)
			}
			assert.Equal(t, pictureOf(t, st, into, 0, 0), pictureOf(t, st, result, 0, 0))
			assert.Equal(t, pictureOf(t, st, from, 0, 0), pictureOf(t, st, result, 1, 0))
			assert.Regexp(t, `/Event ?/Print`, string(contents(t, path)))
		})
	}
}

func TestADamagedLayerListKeepsNoDocumentFromBeingSaved(t *testing.T) {
	const off = "/OFF[7 0 R 8 0 R 9 0 R]"
	const uses = "/AS[<</Event/Print/Category[/Print]/OCGs[7 0 R]>>]"
	st := saveStore(t)
	insert := func(t *testing.T, into, from []byte) string {
		s := openEditing(t, st, into, "")
		other := filepath.Join(t.TempDir(), "layers.pdf")
		require.NoError(t, os.WriteFile(other, from, 0o600))
		edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+other+`"}}`)
		return save(t, s, SaveOptions{}).Path
	}
	for name, test := range map[string]struct {
		old, damaged string
		hidden       bool // what is sound still counts
	}{
		"hidden ones":             {off, "/OFF 7", false},
		"shown ones":              {off, off + "/ON(x)", true},
		"an entry":                {off, "/OFF[7 (x) 7 0 R 8 0 R 9 0 R 99 0 R]", true},
		"uses":                    {uses, "/AS/None", true},
		"a use":                   {uses, "/AS[7 null]", true},
		"the layers of a use":     {uses, "/AS[<</Event/Print/Category[/Print]/OCGs 7>>]", true},
		"the categories of a use": {uses, "/AS[<</Event/Print/Category 7/OCGs[7 0 R]>>]", true},
		"the order":               {"/Order[6 0 R 7 0 R]", "/Order 7", true},
		"the settings":            {"/D<<", "/D 7/Old<<", false},
		"everything":              {"/OCProperties<<", "/OCProperties 7/Old<<", false},
	} {
		t.Run(name, func(t *testing.T) {
			logFile := filepath.Join(t.TempDir(), "log")
			require.NoError(t, log.SetLogFile(logFile))
			defer func() { _ = log.SetLogFile("") }()
			sound := layered("")
			objects := make([]string, 10)
			for i := range objects {
				objects[i] = object(sound, i+1)
			}
			require.Contains(t, objects[0], test.old)
			objects[0] = strings.Replace(objects[0], test.old, test.damaged, 1)
			damaged := written(objects...)
			path := insert(t, pdftest.Text(1), damaged)
			assert.NotZero(t, inked(t, path, 1, 0, 100, 40, 100))
			assert.Equal(t, test.hidden, inked(t, path, 1, 40, 100, 160, 100) == 0)

			path = insert(t, damaged, sound)
			assert.NotZero(t, inked(t, path, 1, 0, 100, 40, 100))
			assert.Zero(t, inked(t, path, 1, 40, 100, 160, 100))
			warned := strings.Count(string(contents(t, logFile)), "damaged layer settings")
			assert.Contains(t, []int{1, 2}, warned, "at most once for each of the two saves")
		})
	}
}

func insertedPatches(t *testing.T, st *Store) *Session {
	t.Helper()
	other := filepath.Join(t.TempDir(), "patches.pdf")
	require.NoError(t, os.WriteFile(other, pdftest.Patches(), 0o600))
	s := openEditing(t, st, pdftest.Text(1), "")
	edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+other+`","range":"2"}}`)
	return openEditing(t, st, contents(t, save(t, s, SaveOptions{}).Path), "")
}

func TestAnnotationsOfAnInsertedPageStillBelongTogether(t *testing.T) {
	st := saveStore(t)
	source := openedSource(t, pdftest.Patches(), "")
	defer st.Engine.Forget(source)
	expected := annotsOf(t, st, source, 1)
	s := insertedPatches(t, st)
	assert.Equal(t, expected, annotsOf(t, st, s.Source(s.Snapshot().State.Pages[0].Source), 1))

	page := s.Snapshot().State.Pages[1].ID
	var others []string
	popups := 0
	for i, annot := range expected {
		belongs := annot.Subtype == "Popup" || slices.ContainsFunc(expected, func(a engine.RawAnnot) bool { return a.Subtype == "Popup" && a.Parent == i })
		if !belongs {
			others = append(others, fmt.Sprintf(`"%sa%d"`, page, i))
		} else if annot.Subtype == "Popup" {
			popups++
		}
	}
	edit(t, s, `{"type":"annot.delete","ids":[`+strings.Join(others, ",")+`]}`)
	save(t, s, SaveOptions{})
	saved := openedSource(t, contents(t, s.Snapshot().Path), "")
	defer st.Engine.Forget(saved)
	left := annotsOf(t, st, saved, 1)
	assert.Len(t, left, 2*popups)
	for _, annot := range left {
		assert.Equal(t, annot.Subtype == "Popup", annot.Parent >= 0)
	}
}

func TestReferencesOfInsertedAnnotationsLeadNowhereElse(t *testing.T) {
	st := saveStore(t)
	other := filepath.Join(t.TempDir(), "other.pdf")
	require.NoError(t, os.WriteFile(other, written(
		"<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[11 0 R]>>/OCProperties<</OCGs[10 0 R]/D<<>>>>>>",
		"<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]/MediaBox[0 0 200 200]>>",
		"<</Type/Page/Parent 2 0 R/Annots[99 0 R 6 0 R 5 0 R 7 0 R 8 0 R<</Type/Annot/Subtype/Popup/Rect[0 0 9 9]/Parent 5 0 R>>]>>",
		"<</Type/Page/Parent 2 0 R>>",
		"<</Type/Annot/Subtype/Square/Rect[0 0 9 9]/P 3 0 R/Popup 6 0 R/AP<</N 9 0 R>>/OC 10 0 R>>",
		"<</Type/Annot/Subtype/Popup/Rect[0 0 9 9]/Parent 5 0 R/P 3 0 R>>",
		"<</Type/Annot/Subtype/Link/Rect[0 0 9 9]/Popup 12 0 R/Dest[3 0 R/Fit]/A<</S/GoTo/D[4 0 R/Fit]>>>>",
		"<</Type/Annot/Subtype/Widget/Rect[0 0 9 9]/Parent 11 0 R/P 3 0 R>>",
		stream("/Type/XObject/Subtype/Form/BBox[0 0 9 9]", "0 0 9 9 re f"),
		"<</Type/OCG/Name(l)>>", "<</FT/Tx/T(field)/Kids[8 0 R]>>",
		"<</Type/Annot/Subtype/Popup/Rect[0 0 9 9]/Parent 7 0 R>>",
	), 0o600))
	s := openEditing(t, st, pdftest.Text(2), "")
	edit(t, s, addHighlight)
	edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+other+`","range":"1"}}`)
	data := contents(t, save(t, s, SaveOptions{}).Path)

	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	require.NoError(t, err)
	ctx, err := api.ReadContext(t.Context(), bytes.NewReader(data), conf)
	require.NoError(t, err)
	require.NoError(t, ctx.EnsurePageCount())
	page, ref, _, err := ctx.PageDict(t.Context(), 2, false)
	require.NoError(t, err)
	list, err := ctx.DereferenceArray(page["Annots"])
	require.NoError(t, err)
	require.Len(t, list, 5, "without the one that was missing")
	annots := make([]types.Dict, len(list))
	for i := range list {
		annots[i], err = ctx.DereferenceDict(list[i])
		require.NoError(t, err)
	}
	popup, square, link, widget, direct := annots[0], annots[1], annots[2], annots[3], annots[4]
	assert.Equal(t, list[1], popup["Parent"])
	assert.Equal(t, list[1], direct["Parent"])
	assert.Equal(t, list[0], square["Popup"])
	unlisted, err := ctx.DereferenceDict(link["Popup"])
	require.NoError(t, err)
	assert.Equal(t, list[2], unlisted["Parent"])
	for _, annot := range []types.Dict{popup, square, widget} {
		assert.Equal(t, *ref, annot["P"])
	}
	assert.Equal(t, *ref, link["Dest"].(types.Array)[0])
	assert.NotContains(t, link, "A", "its page wasn't inserted")
	field, err := ctx.DereferenceDict(widget["Parent"])
	require.NoError(t, err)
	assert.Equal(t, types.StringLiteral("field"), field["T"], "the fields of a page come along")
	for o, kind := range map[types.Object]string{square["OC"]: "OCG", square["AP"].(types.Dict)["N"]: "XObject"} {
		found, err := ctx.Dereference(o)
		require.NoError(t, err)
		if stream, ok := found.(types.StreamDict); ok {
			found = stream.Dict
		}
		assert.Equal(t, kind, *found.(types.Dict).Type())
	}
}

func TestALinkToAPageThatWasNotInsertedLeavesNoInvalidAction(t *testing.T) {
	st := saveStore(t)
	other := filepath.Join(t.TempDir(), "other.pdf")
	require.NoError(t, os.WriteFile(other, written(
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 3/Kids[3 0 R 4 0 R 5 0 R]/MediaBox[0 0 200 200]>>",
		"<</Type/Page/Parent 2 0 R/Annots[6 0 R 7 0 R<</Type/Annot/Subtype/Link/Rect[0 40 9 49]/A 8 0 R>>]>>",
		"<</Type/Page/Parent 2 0 R>>", "<</Type/Page/Parent 2 0 R>>",
		"<</Type/Annot/Subtype/Link/Rect[0 0 9 9]/A<</S/GoTo/D[4 0 R/Fit]>>>>",
		"<</Type/Annot/Subtype/Link/Rect[0 20 9 29]/A 8 0 R>>",
		"<</S/GoTo/D[5 0 R/FitR 0 0 9 9]>>",
	), 0o600))
	s := openEditing(t, st, pdftest.Text(1), "")
	edit(t, s, `{"type":"pages.insert","after":null,"from":{"kind":"file","path":"`+other+`","range":"1-2"}}`)
	saved := save(t, s, SaveOptions{}).Path

	assert.NotContains(t, poppler(t, "pdftotext", saved, "-"), "Warning")
	again, _, err := st.Open(t.Context(), saved, "")
	require.NoError(t, err)
	pages := again.Snapshot().State.Pages
	info, err := again.PageInfo(t.Context(), pages[0].ID)
	require.NoError(t, err)
	require.Len(t, info.Links, 1)
	assert.Equal(t, pages[1].ID, info.Links[0].Page)
	assert.Len(t, annotsOf(t, st, again.Source(pages[0].Source), 0), 3)
}

func TestAnInsertedPageWithBrokenAnnotationsIsSaved(t *testing.T) {
	t.Run("entries that are no annotation", func(t *testing.T) {
		// PDFium lets such pages through, and nothing about them keeps a document from being saved.
		for name, entry := range map[string]string{
			"integer": "7", "string": "(x)", "list": "[5 0 R]", "name": "/A", "stream": "6 0 R", "reference to an integer": "7 0 R",
			"null": "null", "missing": "99 0 R", "page": "3 0 R", "odd popup": "<</Type/Annot/Subtype/Square/Rect[0 0 9 9]/Popup 3 0 R/Parent 7>>",
		} {
			t.Run(name, func(t *testing.T) {
				st := saveStore(t)
				s := openEditing(t, st, pdftest.Text(1), "")
				other := filepath.Join(t.TempDir(), "other.pdf")
				require.NoError(t, os.WriteFile(other, written(
					"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1/MediaBox[0 0 200 200]>>",
					"<</Type/Page/Parent 2 0 R/Annots[4 0 R 5 0 R "+entry+"]>>",
					"<</Type/Annot/Subtype/Square/Rect[0 0 9 9]>>", "<</Type/Annot/Subtype/Popup/Rect[0 0 9 9]/Parent 4 0 R>>", stream("", "a"), "7",
				), 0o600))
				edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+other+`"}}`)
				saved := openedSource(t, contents(t, save(t, s, SaveOptions{}).Path), "")
				defer st.Engine.Forget(saved)
				annots := annotsOf(t, st, saved, 1)
				require.GreaterOrEqual(t, len(annots), 2)
				assert.Equal(t, 0, annots[1].Parent)
			})
		}
	})
	t.Run("missing ones, and changes afterwards", func(t *testing.T) {
		note := "<</Type/Annot/Subtype/Highlight/Rect[50 50 70 70]/QuadPoints[50 70 70 70 50 50 70 50]/C[1 0 0]/Contents(NOTE)>>"
		for name, list := range map[string]string{"missing": "[99 0 R 4 0 R 98 0 R]", "null": "[null 4 0 R]", "null object": "[5 0 R 4 0 R]", "empty": "[<<>> 4 0 R]"} {
			t.Run(name, func(t *testing.T) {
				st := saveStore(t)
				data := written("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]/MediaBox[0 0 200 200]>>",
					"<</Type/Page/Parent 2 0 R/Annots"+list+">>", note, "null")
				other := filepath.Join(t.TempDir(), "other.pdf")
				require.NoError(t, os.WriteFile(other, data, 0o600))
				for form, into := range map[string][]byte{"other": pdftest.Text(1), "itself": data} {
					s := openEditing(t, st, into, "")
					edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+other+`"}}`)
					path := save(t, s, SaveOptions{}).Path
					info, err := s.PageInfo(t.Context(), s.Snapshot().State.Pages[1].ID)
					require.NoError(t, err)
					require.Len(t, info.Annots, 1)
					edit(t, s, `{"type":"annot.update","id":"`+info.Annots[0].ID+`","text":"CHANGED"}`)
					edit(t, s, strings.Replace(addHighlight, "P0", "P1", 1))
					save(t, s, SaveOptions{})
					src := openedSource(t, contents(t, path), "")
					annots := annotsOf(t, st, src, 1)
					st.Engine.Forget(src)
					require.Len(t, annots, 2, form)
					assert.Equal(t, "CHANGED", annots[0].Text, form)
					assert.Equal(t, "why?", annots[1].Text, form)
					if form == "other" {
						assert.NotContains(t, poppler(t, "pdfinfo", path), "Error")
					}
				}
			})
		}
	})
}

func TestAPageAtTwoPlacesInTheFileCanBeEdited(t *testing.T) {
	st := saveStore(t)
	data := bytes.Replace(tagged(), []byte("/Kids[3 0 R 4 0 R]"), []byte("/Kids[3 0 R 3 0 R]"), 1)
	s := openEditing(t, st, data, "")
	edit(t, s, addHighlight)
	save(t, s, SaveOptions{})
	edit(t, s, rotateFirst)
	path := save(t, s, SaveOptions{}).Path
	assert.Regexp(t, `Pages: +2`, poppler(t, "pdfinfo", path))
	assert.NotZero(t, inked(t, path, 0, 0, 0, 200, 200))
}

func TestAFileCanBeInsertedIntoItselfAndTwice(t *testing.T) {
	for name, data := range map[string][]byte{"annotations": pdftest.Annotations(), "layers": layered(""), "form": tagged()} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			twin := copyOf(t, s.Snapshot().Path)
			other := filepath.Join(t.TempDir(), "other.pdf")
			require.NoError(t, os.WriteFile(other, pdftest.Mixed(), 0o600))
			for _, path := range []string{twin, other, other} {
				edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+path+`","range":"1"}}`)
			}
			edit(t, s, `{"type":"pages.delete","pages":["P0"]}`)
			edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+twin+`"}}`)
			awaitForms(t, s)
			result := openedSource(t, contents(t, save(t, s, SaveOptions{}).Path), "")
			defer st.Engine.Forget(result)
			for i, page := range s.Snapshot().State.Pages {
				before := pictureOf(t, st, s.Source(page.Source), page.Index, 0)
				if name == "form" {
					before = shownPage(t, st, s, i).pixels // with the values that the file has no look for
				}
				assert.Zero(t, differentColors(before, pictureOf(t, st, result, i, 0)), "page %d", i+1)
			}
		})
	}
}

func TestAnnotationsOfOtherAppsSurviveANewFile(t *testing.T) {
	for version, data := range map[string][]byte{
		"1.7": pdftest.Annotations(),
		"2.0": bytes.Replace(pdftest.Annotations(), []byte("%PDF-1.7"), []byte("%PDF-2.0"), 1),
		"1.3": bytes.Replace(pdftest.Annotations(), []byte("%PDF-1.7"), []byte("%PDF-1.3"), 1),
	} {
		t.Run(version, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			before := annotsOf(t, st, s.Source(s.Snapshot().State.Pages[0].Source), 0)
			edit(t, s, addHighlight)
			save(t, s, SaveOptions{})
			edit(t, s, `{"type":"pages.move","pages":["P1"],"before":"P0"}`)
			path := save(t, s, SaveOptions{}).Path
			written := openedSource(t, contents(t, path), "")
			defer st.Engine.Forget(written)
			after := annotsOf(t, st, written, 1)
			require.Len(t, after, 7)
			assert.Equal(t, before, after[:6])
			assert.NotContains(t, poppler(t, "pdfinfo", path), "Error")
			assert.Contains(t, string(contents(t, path)[:9]), "%PDF-1.7")
		})
	}
}

func TestADamagedFileIsWrittenAnew(t *testing.T) {
	for name, data := range map[string][]byte{"table": pdftest.BadXref(), "junk in front": append([]byte("junk\n"), pdftest.Text(3)...)} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			edit(t, s, addHighlight)
			path := save(t, s, SaveOptions{}).Path
			assert.Regexp(t, `Title: +Test document`, poppler(t, "pdfinfo", path))
			written := openedSource(t, contents(t, path), "")
			defer st.Engine.Forget(written)
			info, err := describe(t, st, written)
			require.NoError(t, err)
			assert.False(t, info.Rebuilt)
			assert.Len(t, annotsOf(t, st, written, 0), 1)
		})
	}
}

func TestSavingAfterUndoWritesTheOlderState(t *testing.T) {
	st := saveStore(t)
	data := pdftest.Text(3)
	s := openEditing(t, st, data, "")
	edit(t, s, addHighlight)
	path := save(t, s, SaveOptions{}).Path
	assert.True(t, bytes.HasPrefix(contents(t, path), data))
	first := contents(t, path)
	save(t, s, SaveOptions{})
	assert.Equal(t, first, contents(t, path), "nothing to save, so nothing is written")
	edit(t, s, rotateFirst)
	save(t, s, SaveOptions{})
	for range 2 {
		_, err := s.Undo(s.Snapshot().Rev)
		require.NoError(t, err)
	}
	assert.True(t, s.Document()["dirty"].(bool))
	save(t, s, SaveOptions{})
	assert.Equal(t, data, contents(t, path))
}

func TestAnEncryptedFileStaysEncrypted(t *testing.T) {
	st := saveStore(t)
	for _, op := range []string{addHighlight, rotateFirst} {
		s := openEditing(t, st, pdftest.Password(), pdftest.UserPassword)
		edit(t, s, op)
		data := contents(t, save(t, s, SaveOptions{}).Path)
		_, err := describe(t, st, openedSource(t, data, ""))
		assert.Equal(t, engine.CodePassword, code(err))
		for _, password := range []string{pdftest.UserPassword, pdftest.OwnerPassword} {
			src := openedSource(t, data, password)
			info, err := describe(t, st, src)
			require.NoError(t, err, "%s with %s", op, password)
			assert.True(t, info.Encrypted)
			st.Engine.Forget(src)
		}
	}
}

// described has XMP metadata for itself, its page and a picture on it, of which only the last is packed.
func described(secret string) []byte {
	packet := func(what string) string {
		return `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:source>` +
			secret + what + `</dc:source></rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end="w"?>`
	}
	return written(
		"<</Type/Catalog/Pages 2 0 R/Metadata 5 0 R>>",
		"<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]/MediaBox[0 0 200 200]>>",
		"<</Type/Page/Parent 2 0 R/Metadata 6 0 R/Contents 9 0 R/Resources<</XObject<</X 7 0 R>>>>>>",
		"<</Type/Page/Parent 2 0 R>>",
		stream("/Type/Metadata/Subtype/XML", packet("-file")),
		stream("/Type/Metadata/Subtype/XML", packet("-page")),
		stream("/Type/XObject/Subtype/Image/Width 1/Height 1/BitsPerComponent 8/ColorSpace/DeviceGray/Metadata 8 0 R", "x"),
		stream("/Type/Metadata/Subtype/XML", packet("-image")),
		stream("", "q 50 0 0 50 9 9 cm /X Do Q"),
	)
}

func TestAnEncryptedDescriptionStaysEncrypted(t *testing.T) {
	t.Run("after every change", func(t *testing.T) {
		inserted := filepath.Join(t.TempDir(), "inserted.pdf")
		require.NoError(t, os.WriteFile(inserted, described("INSERTED"), 0o600))
		for name, c := range ciphers {
			for change, op := range map[string]string{
				"rotation": rotateFirst, "deletion": `{"type":"pages.delete","pages":["P1"]}`, "highlight": addHighlight,
				"insertion": `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"` + inserted + `"}}`,
			} {
				t.Run(name+", "+change, func(t *testing.T) {
					st := saveStore(t)
					s := openEditing(t, st, encrypted(t, described("SECRET"), c, "open", model.PermissionsAll), "open")
					edit(t, s, op)
					path := save(t, s, SaveOptions{}).Path
					assert.NotRegexp(t, "SECRET|INSERTED|xmpmeta", string(contents(t, path)))
					assert.Contains(t, poppler(t, "pdfinfo", "-upw", "open", "-meta", path), "SECRET-file")
					f := decrypted(t, contents(t, path), "open")
					assert.Contains(t, f, "SECRET-page")
					assert.Contains(t, f, "SECRET-image")
					edit(t, s, `{"type":"meta.set","title":"New title"}`)
					save(t, s, SaveOptions{})
					assert.NotRegexp(t, "SECRET|xmpmeta", string(contents(t, path)))
					assert.Contains(t, poppler(t, "pdfinfo", "-upw", "open", "-meta", path), "New title")
				})
			}
		}
	})
	t.Run("the file showed its own before", func(t *testing.T) {
		st := saveStore(t)
		other := filepath.Join(t.TempDir(), "other.pdf")
		require.NoError(t, os.WriteFile(other, described("INSERTED"), 0o600))
		data := encrypted(t, described("SECRET"), ciphers["RC4"], "open", model.PermissionsAll)
		plain := described("SECRET")
		// Ghostscript leaves the metadata of an encrypted file as it is.
		from, to := bytes.Index(plain, []byte("<?xpacket")), bytes.Index(plain, []byte("<?xpacket end"))
		at := regexp.MustCompile(`(?s)5 0 obj.*?stream\r?\n`).FindIndex(data)
		require.NotNil(t, at)
		copy(data[at[1]:], plain[from:to])
		s := openEditing(t, st, data, "open")
		edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+other+`"}}`)
		assert.NotContains(t, string(contents(t, save(t, s, SaveOptions{}).Path)), "INSERTED")
	})
	t.Run("a result in plain text is noticed", func(t *testing.T) {
		st := saveStore(t)
		for name, c := range ciphers {
			src := openedSource(t, encrypted(t, described("SECRET"), c, "open", model.PermissionsAll), "open")
			var out bytes.Buffer
			require.NoError(t, st.Engine.Assemble(t.Context(), engine.Assembly{Base: src, Pages: []engine.AssemblyPage{{Source: src}}}, &out))
			require.Contains(t, out.String(), "SECRET", "what PDFium does on its own")
			before, err := pdfwrite.Inspect(t.Context(), src.Reader(), "open")
			require.NoError(t, err)
			after, err := pdfwrite.Inspect(t.Context(), bytes.NewReader(out.Bytes()), "open")
			require.NoError(t, err)
			assert.True(t, pdfwrite.Reveals([]pdfwrite.Report{before}, after), name)
			assert.False(t, pdfwrite.Reveals([]pdfwrite.Report{before}, before), name)
			st.Engine.Forget(src)
		}
	})
}

func decrypted(t *testing.T, data []byte, password string) string {
	t.Helper()
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	require.NoError(t, err)
	conf.UserPW, conf.OwnerPW = password, password
	conf.WriteObjectStream = false
	var plain bytes.Buffer
	require.NoError(t, api.Decrypt(t.Context(), bytes.NewReader(data), &plain, conf))
	return plain.String()
}

func TestADescriptionThatIsReadableOnPurposeStaysReadable(t *testing.T) {
	for _, name := range []string{"readable-metadata.pdf", "crypt-filter.pdf"} {
		for change, op := range map[string]string{"highlight": addHighlight, "rotation": rotateFirst, "properties": `{"type":"meta.set","title":"New title"}`} {
			t.Run(name+", "+change, func(t *testing.T) {
				st := saveStore(t)
				data := contents(t, "testdata/"+name)
				require.Contains(t, string(data), "<x:xmpmeta")
				s := openEditing(t, st, data, "open")
				edit(t, s, op)
				path := save(t, s, SaveOptions{}).Path
				if change != "rotation" {
					data = contents(t, path)[len(data):]
				} else {
					data = contents(t, path)
				}
				assert.Contains(t, string(data), "<x:xmpmeta")
				assert.Contains(t, poppler(t, "pdfinfo", "-upw", "open", "-meta", path), "xmpmeta")
				if change == "properties" {
					assert.Contains(t, string(data), "New title")
				}
			})
		}
	}
}

func TestAPageChangeWithoutAnIdentifierIsRefused(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, contents(t, "testdata/no-identifier.pdf"), "open")
	edit(t, s, addHighlight)
	save(t, s, SaveOptions{})
	before := contents(t, s.Snapshot().Path)
	edit(t, s, rotateFirst)
	_, err := s.Save(t.Context(), SaveOptions{})
	assert.Equal(t, CodeUnbuilt, code(err))
	assert.ErrorContains(t, err, "no identifier")
	assert.Equal(t, before, contents(t, s.Snapshot().Path))
}

type cipher struct {
	aes  bool
	bits int
}

var ciphers = map[string]cipher{"AES-256": {true, 256}, "AES-128": {true, 128}, "RC4": {false, 128}}

// The owner's password is "owner".
func encrypted(t *testing.T, data []byte, c cipher, password string, allowed model.PermissionFlags) []byte {
	t.Helper()
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	require.NoError(t, err)
	conf.UserPW, conf.OwnerPW = password, "owner"
	conf.EncryptUsingAES, conf.EncryptKeyLength, conf.Permissions = c.aes, c.bits, allowed
	var out bytes.Buffer
	require.NoError(t, api.Encrypt(t.Context(), bytes.NewReader(data), &out, conf))
	return out.Bytes()
}

// inTrailer puts the encryption dictionary of a file from encrypted into its trailer.
func inTrailer(t *testing.T, data []byte) []byte {
	t.Helper()
	ref := regexp.MustCompile(`/Encrypt (\d+) 0 R`).FindSubmatchIndex(data)
	require.NotNil(t, ref)
	object := regexp.MustCompile(`(?s)\n` + string(data[ref[2]:ref[3]]) + ` 0 obj\s*(<<.*?>>)\s*endobj`).FindSubmatch(data)
	require.NotNil(t, object)
	return slices.Concat(data[:ref[0]], []byte("/Encrypt "), object[1], data[ref[1]:])
}

// streamed has a cross-reference stream instead of a table.
func streamed(t *testing.T, data []byte) []byte {
	t.Helper()
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	require.NoError(t, err)
	var out bytes.Buffer
	require.NoError(t, api.Optimize(t.Context(), bytes.NewReader(data), &out, conf, nil))
	return out.Bytes()
}

func TestAnEncryptionDictionaryInTheTrailerIsKept(t *testing.T) {
	const password = "open"
	for name, c := range ciphers {
		for form, data := range map[string][]byte{"table": pdftest.Annotations(), "stream": streamed(t, pdftest.Annotations())} {
			for change, op := range map[string]string{
				"properties": `{"type":"meta.set","title":"New"}`, "highlight": addHighlight, "rotation": rotateFirst, "unlock": "",
			} {
				t.Run(name+", "+form+", "+change, func(t *testing.T) {
					st := saveStore(t)
					allowed := model.PermissionsAll
					if change == "unlock" {
						allowed = model.PermissionsPrint
					}
					file := inTrailer(t, encrypted(t, data, c, password, allowed))
					require.NotRegexp(t, `/Encrypt \d+ 0 R`, string(file))
					path := filepath.Join(t.TempDir(), "test.pdf")
					require.NoError(t, os.WriteFile(path, file, 0o600))
					before := poppler(t, "pdftotext", "-upw", password, path, "-")
					require.Contains(t, before, "Reviewed page")
					s, _, err := st.Open(t.Context(), path, password)
					require.NoError(t, err)
					if change == "unlock" {
						s, _, err = st.Unlock(t.Context(), s.ID, UnlockOptions{})
						require.NoError(t, err)
						edit(t, s, addHighlight)
					} else {
						require.NoError(t, s.SetMode(Edit))
						edit(t, s, op)
					}
					save(t, s, SaveOptions{})
					if written := contents(t, path); !bytes.HasPrefix(written, file) {
						assertNoneAdded(t, written)
					}
					assert.Equal(t, before, poppler(t, "pdftotext", "-upw", password, path, "-"))
					assert.Contains(t, poppler(t, "pdfinfo", "-upw", password, path), "Encrypted:       yes")
					_, _, err = st.Open(t.Context(), copyOf(t, path), "")
					assert.Equal(t, engine.CodePassword, code(err))
					again, _, err := st.Open(t.Context(), copyOf(t, path), password)
					require.NoError(t, err)
					assert.Equal(t, s.Snapshot().State.Meta.Title, again.Snapshot().State.Meta.Title)
					info, err := again.PageInfo(t.Context(), again.Snapshot().State.Pages[0].ID)
					require.NoError(t, err)
					assert.Equal(t, "Check this line", info.Annots[0].Text)
				})
			}
		}
	}
}

func signedFile(t *testing.T) []byte { return contents(t, "../pdfwrite/testdata/signed.pdf") }

// pdfsig signed them. In one the signature's field lies below another one.
func signedFiles(t *testing.T) map[string][]byte {
	return map[string][]byte{"plain": signedFile(t), "nested field": contents(t, "../pdfwrite/testdata/signed-nested.pdf")}
}

// It fails for a broken signature.
func signature(t *testing.T, path string) string {
	t.Helper()
	out, _ := exec.CommandContext(t.Context(), pdftest.Program(t, "pdfsig"), "-nocert", path).CombinedOutput()
	require.Contains(t, string(out), "Signature #1")
	return string(out)
}

const valid = "Signature is Valid."

func isSigned(t *testing.T, s *Session) bool {
	t.Helper()
	facts, err := s.Properties(t.Context())
	require.NoError(t, err)
	return facts["file"].(map[string]any)["signed"].(bool)
}

func TestASignatureIsKeptOrAskedAbout(t *testing.T) {
	for name, data := range signedFiles(t) {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			path := s.Snapshot().Path
			require.Contains(t, signature(t, path), valid)
			edit(t, s, addHighlight)
			save(t, s, SaveOptions{})
			assert.True(t, bytes.HasPrefix(contents(t, path), data))
			assert.Contains(t, signature(t, path), valid)
			edit(t, s, `{"type":"meta.set","title":"New"}`)
			save(t, s, SaveOptions{})
			assert.Contains(t, signature(t, path), valid)

			assert.Equal(t, CodeSigned, code(tryEdit(t.Context(), s, rotateFirst, false)))
			require.NoError(t, tryEdit(t.Context(), s, rotateFirst, true))
			assert.True(t, isSigned(t, s), "the file still is")
			save(t, s, SaveOptions{})
			assert.NotContains(t, signature(t, path), valid)
			assert.False(t, isSigned(t, s))
			_, err := s.Undo(s.Snapshot().Rev)
			require.NoError(t, err)
			save(t, s, SaveOptions{})
			assert.Contains(t, signature(t, path), valid)
			assert.True(t, isSigned(t, s))
		})
	}
}

func TestAFileWhoseSignatureWasBrokenAsksNothing(t *testing.T) {
	files := signedFiles(t)
	files["certified"] = signed(1, "3080")
	for name, data := range files {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			require.Equal(t, CodeSigned, code(tryEdit(t.Context(), s, rotateFirst, false)))
			require.NoError(t, tryEdit(t.Context(), s, rotateFirst, true))
			path := save(t, s, SaveOptions{}).Path
			require.Contains(t, string(contents(t, path)), "/ByteRange", "the broken signature is still in the file")

			again := openEditing(t, st, contents(t, path), "")
			assert.False(t, isSigned(t, again))
			edit(t, again, `{"type":"meta.set","title":"New"}`)
			edit(t, again, rotateFirst)
			save(t, again, SaveOptions{})
		})
	}
}

// inMemory lets only files up to this size be read into memory.
func inMemory(t *testing.T, size int64) {
	t.Helper()
	before := engine.MaxInMemory
	engine.MaxInMemory = size
	t.Cleanup(func() { engine.MaxInMemory = before })
}

func TestALargeSignedFileOpensBeforeItIsRead(t *testing.T) {
	inMemory(t, 1000)
	nested := signedFiles(t)["nested field"] // PDFium alone misses its signature
	st := saveStore(t)
	s := openEditing(t, st, nested, "")
	require.True(t, s.Source(s.base).OnDisk())
	assert.Equal(t, CodeSigned, code(tryEdit(t.Context(), s, rotateFirst, false)))
	assert.True(t, isSigned(t, s))
	edit(t, s, addHighlight)
	path := save(t, s, SaveOptions{}).Path
	assert.Contains(t, signature(t, path), valid)

	t.Run("and what needs its signatures waits", func(t *testing.T) {
		s := openEditing(t, st, nested, "")
		require.NoError(t, s.awaitSignatures(t.Context()))
		s.signaturesRead = make(chan struct{}) // as if the file was still being read
		assert.NotEmpty(t, s.Document()["pages"])
		for name, do := range map[string]func(ctx context.Context) error{
			"edit": func(ctx context.Context) error { return tryEdit(ctx, s, rotateFirst, true) },
			"properties": func(ctx context.Context) error {
				_, err := s.Properties(ctx)
				return err
			},
			"save": func(ctx context.Context) error {
				_, err := s.Save(ctx, SaveOptions{Path: filepath.Join(t.TempDir(), "copy.pdf")})
				return err
			},
		} {
			ctx, cancel := context.WithCancel(t.Context())
			ended := make(chan error, 1)
			go func() { ended <- do(ctx) }()
			await.Until(t, func() bool { return len(ended) > 0 || goroutine("(*Session).awaitSignatures(", "[select") }, name)
			require.Empty(t, ended, "%s didn't wait", name)
			cancel()
			require.ErrorIs(t, await.Next(t, ended, name), context.Canceled, name)
		}
		waiting := make(chan error, 1)
		go func() { waiting <- tryEdit(context.WithoutCancel(t.Context()), s, rotateFirst, true) }()
		require.NoError(t, st.Close(s.ID, true))
		assert.Equal(t, CodeNoDocument, code(await.Next(t, waiting, "the edit to end with its document")))
	})
}

// Another program writes into the opened file, which keeps its inode.
func TestAChangeInTheMiddleOfALargeFileIsNoticed(t *testing.T) {
	inMemory(t, 1000)
	data := pdftest.Text(300)
	require.Greater(t, len(data), 200_000)
	for name, test := range map[string]struct {
		at   int64
		text string
		code string
	}{
		"other content": {int64(len(data) / 2), "other", CodeReopen},
		"only its date": {0, "%PDF", ""},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			edit(t, s, addHighlight)
			path := s.Snapshot().Path
			_, err := s.Source(s.base).Checksum(t.Context())
			require.NoError(t, err)
			file, err := os.OpenFile(path, os.O_WRONLY, 0)
			require.NoError(t, err)
			_, err = file.WriteAt([]byte(test.text), test.at)
			require.NoError(t, err)
			require.NoError(t, file.Close())
			later := time.Now().Add(time.Hour)
			require.NoError(t, os.Chtimes(path, later, later))
			before := contents(t, path)
			for _, o := range []SaveOptions{{Path: filepath.Join(t.TempDir(), "copy.pdf")}, {Overwrite: true}} {
				_, err = s.Save(t.Context(), o)
				if test.code == "" {
					require.NoError(t, err)
					continue
				}
				require.Equal(t, test.code, code(err))
				assert.Equal(t, before, contents(t, path))
			}
		})
	}
}

func TestAnUnsignedCopyDoesNotAskAgain(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, bytes.Replace(signedFile(t), []byte("%PDF-1.7"), []byte("%PDF-1.3"), 1), "")
	original := s.Snapshot().Path
	edit(t, s, addHighlight)
	path := filepath.Join(t.TempDir(), "copy.pdf")
	_, err := s.Save(t.Context(), SaveOptions{Path: path})
	require.Equal(t, CodeSigned, code(err))
	save(t, s, SaveOptions{Path: path, ConfirmSigned: true})
	assert.False(t, isSigned(t, s))
	require.NoError(t, tryEdit(t.Context(), s, rotateFirst, false))
	save(t, s, SaveOptions{})
	assert.Contains(t, string(contents(t, original)), "%PDF-1.3")
}

func TestAFileThatHasToBeWrittenAnewAsksForItsSignature(t *testing.T) {
	for name, data := range signedFiles(t) {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, append([]byte("junk\n"), data...), "")
			path := s.Snapshot().Path
			before := contents(t, path)
			edit(t, s, addHighlight)
			for effect, o := range map[Effect]SaveOptions{EffectFile: {}, EffectCopy: {Path: filepath.Join(t.TempDir(), "other.pdf")}} {
				_, err := s.Save(t.Context(), o)
				var refused *Error
				require.ErrorAs(t, err, &refused)
				assert.Equal(t, CodeSigned, refused.Code())
				assert.Equal(t, effect, refused.Effect)
				assert.Equal(t, before, contents(t, path))
				if o.Path != "" {
					assert.NoFileExists(t, o.Path)
				}
			}
			save(t, s, SaveOptions{ConfirmSigned: true})
		})
	}
}

func TestAFileChangedByAnotherProgramIsNotOverwritten(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(3), "")
	path := s.Snapshot().Path
	edit(t, s, addHighlight)
	other := []byte("somebody else's work")
	require.NoError(t, os.WriteFile(path, other, 0o600))
	_, err := s.Save(t.Context(), SaveOptions{})
	assert.Equal(t, CodeChanged, code(err))
	assert.Equal(t, other, contents(t, path))
	assert.True(t, s.Document()["dirty"].(bool))
	save(t, s, SaveOptions{Overwrite: true})
	assert.True(t, bytes.HasPrefix(contents(t, path), []byte("%PDF")))

	edit(t, s, addHighlight)
	require.NoError(t, os.Remove(path))
	save(t, s, SaveOptions{})
	assert.FileExists(t, path)
}

func TestLinksAndPermissionsOfTheFileStay(t *testing.T) {
	st := saveStore(t)
	dir := t.TempDir()
	real, link, twin := filepath.Join(dir, "real.pdf"), filepath.Join(dir, "link.pdf"), filepath.Join(dir, "twin.pdf")
	require.NoError(t, os.WriteFile(real, pdftest.Text(3), 0o600))
	require.NoError(t, os.Chmod(real, 0o604))
	require.NoError(t, os.Symlink("real.pdf", link))
	require.NoError(t, os.Link(real, twin))
	s, _, err := st.Open(t.Context(), link, "")
	require.NoError(t, err)
	require.NoError(t, s.SetMode(Edit))
	edit(t, s, rotateFirst)
	save(t, s, SaveOptions{})
	info, err := os.Lstat(link)
	require.NoError(t, err)
	assert.Equal(t, os.ModeSymlink, info.Mode()&os.ModeSymlink)
	info, err = os.Stat(real)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o604), info.Mode())
	assert.Equal(t, contents(t, real), contents(t, twin))
	entries, err := os.ReadDir(filepath.Join(os.Getenv("XDG_STATE_HOME"), "dpdf", "backup"))
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestSaveAsMovesTheDocumentAndStaysOffOpenFiles(t *testing.T) {
	st := saveStore(t)
	data := pdftest.Text(3)
	s := openEditing(t, st, data, "")
	other := openEditing(t, st, pdftest.Links(), "")
	old := s.Snapshot().Path
	edit(t, s, addHighlight)
	before := contents(t, other.Snapshot().Path)
	for _, path := range []string{other.Snapshot().Path, "relative.pdf"} {
		_, err := s.Save(t.Context(), SaveOptions{Path: path})
		assert.Equal(t, CodeInvalid, code(err), path)
	}
	assert.Equal(t, before, contents(t, other.Snapshot().Path))

	moved := filepath.Join(t.TempDir(), "moved.pdf")
	save(t, s, SaveOptions{Path: moved})
	assert.Equal(t, data, contents(t, old))
	assert.Equal(t, s, st.At(moved))
	assert.Nil(t, st.At(old))
	_, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	save(t, s, SaveOptions{})
	assert.Equal(t, data, contents(t, moved))
}

func TestChangesMadeDuringASaveStayUnsaved(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	st, sent := testStore(t)
	s := openEditing(t, st, pdftest.Text(3), "")
	edit(t, s, rotateFirst)
	real := st.Engine
	st.Engine = replacedEngine{Engine: real, assemble: func(ctx context.Context, plan engine.Assembly, w io.Writer) error {
		edit(t, s, rotateFirst)
		return real.Assemble(ctx, plan, w)
	}}
	result, err := s.Save(t.Context(), SaveOptions{})
	require.NoError(t, err)
	assert.Equal(t, 2, result.SavedRev)
	assert.True(t, s.Document()["dirty"].(bool))
	all := sent.all()
	last := all[len(all)-1]
	assert.Equal(t, 2, last["savedRev"])
	assert.Equal(t, true, last["dirty"], "the change made during the save is not in the file")
	st.Engine = real
	_, err = s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	assert.Equal(t, false, s.Document()["dirty"])
	_, err = s.Redo(s.Snapshot().Rev)
	require.NoError(t, err)
	moved := save(t, s, SaveOptions{Path: filepath.Join(t.TempDir(), "new.pdf")})
	all = sent.all()
	assert.Equal(t, filepath.Base(moved.Path), all[len(all)-1]["title"], "the event names the new file")
}

func TestSavesOfOneDocumentWaitForEachOther(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(3), "")
	var group sync.WaitGroup
	for range 4 {
		edit(t, s, rotateFirst)
		group.Go(func() {
			_, err := s.Save(t.Context(), SaveOptions{})
			assert.NoError(t, err)
		})
	}
	group.Wait()
	save(t, s, SaveOptions{})
}

type replacedEngine struct {
	engine.Engine
	assemble func(context.Context, engine.Assembly, io.Writer) error
}

func (e replacedEngine) Assemble(ctx context.Context, plan engine.Assembly, w io.Writer) error {
	return e.assemble(ctx, plan, w)
}

func TestASaveThatFailsBeforeWritingLeavesTheFile(t *testing.T) {
	gives := func(data []byte) func(context.Context, engine.Assembly, io.Writer) error {
		return func(_ context.Context, _ engine.Assembly, w io.Writer) error { _, err := w.Write(data); return err }
	}
	turned := bytes.ReplaceAll(pdftest.Annotations(), []byte("/MediaBox[0 0 595 842]"), []byte("/MediaBox[0 0 842 595]"))
	for name, test := range map[string]struct {
		assemble func(context.Context, engine.Assembly, io.Writer) error
		op       string
	}{
		"assembling fails":      {func(context.Context, engine.Assembly, io.Writer) error { return errors.New("no memory") }, rotateFirst},
		"assembling gives junk": {gives([]byte("%PDF-1.7 junk")), rotateFirst},
		"wrong page count":      {gives(pdftest.Text(3)), rotateFirst},
		"wrong page size":       {gives(pdftest.Annotations()), rotateFirst},
		"annotations missing":   {gives(regexp.MustCompile(`/Annots \d+ 0 R`).ReplaceAll(turned, nil)), `{"type":"pages.rotate","pages":["P0","P1"],"by":90}`},
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			data := pdftest.Annotations()
			s := openEditing(t, st, data, "")
			edit(t, s, test.op)
			real := st.Engine
			st.Engine = replacedEngine{Engine: real, assemble: test.assemble}
			_, err := s.Save(t.Context(), SaveOptions{})
			t.Log(err)
			require.Error(t, err)
			path := s.Snapshot().Path
			assert.Equal(t, data, contents(t, path))
			assert.Empty(t, leftovers(t, path))
			assert.True(t, s.Document()["dirty"].(bool))
			st.Engine = real
			save(t, s, SaveOptions{})
			assert.NotEqual(t, data, contents(t, path))
		})
	}
}

// Only PDFium can read a file with this page entry.
func onlyPDFium(data []byte) []byte {
	return regexp.MustCompile(`/Annots (\d+) 0 R`).ReplaceAll(data, []byte(`/Annots $1    `))
}

func TestAResultOnlyPDFiumCanReadIsNotWritten(t *testing.T) {
	st := saveStore(t)
	real := st.Engine
	spoil := func(change func([]byte) []byte) {
		st.Engine = replacedEngine{Engine: real, assemble: func(ctx context.Context, plan engine.Assembly, w io.Writer) error {
			var out bytes.Buffer
			if err := real.Assemble(ctx, plan, &out); err != nil {
				return err
			}
			_, err := w.Write(change(out.Bytes()))
			return err
		}}
	}
	fails := func(s *Session, want string) {
		t.Helper()
		before := contents(t, s.Snapshot().Path)
		edit(t, s, rotateFirst)
		_, err := s.Save(t.Context(), SaveOptions{})
		assert.Equal(t, CodeUnbuilt, code(err))
		assert.ErrorContains(t, err, want)
		assert.Equal(t, before, contents(t, s.Snapshot().Path))
	}
	sound := pdftest.Annotations()
	spoil(onlyPDFium)
	fails(openEditing(t, st, sound, ""), "can't be read by others")
	spoil(func(data []byte) []byte { return inTrailer(t, data) })
	fails(openEditing(t, st, encrypted(t, sound, ciphers["AES-256"], "open", model.PermissionsAll), "open"), "encrypted")

	// The opened file is already like that, so only its pictures tell whether the new one is right.
	odd := onlyPDFium(sound)
	st.Engine = real
	s := openEditing(t, st, odd, "")
	edit(t, s, rotateFirst)
	save(t, s, SaveOptions{})
	spoil(func(data []byte) []byte {
		return bytes.ReplaceAll(data, []byte("/BaseFont/Helvetica-Bold"), []byte("/BaseFont/Courier-Oblique"))
	})
	fails(openEditing(t, st, odd, ""), "looks different")
}

// allocated is the memory that do takes, garbage included, so it doesn't depend on when that is collected. In MB.
func allocated(do func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	do()
	runtime.ReadMemStats(&after)
	return (after.TotalAlloc - before.TotalAlloc) >> 20
}

func TestASmallFileThatUnfoldsInMemoryIsNotSaved(t *testing.T) {
	for name, data := range map[string][]byte{
		"objects": pdftest.Unfolding(900_000), "streams": pdftest.UnfoldingStreams(2_000, 50_000),
	} {
		for _, op := range []string{addHighlight, rotateFirst} {
			t.Run(name+op[:20], func(t *testing.T) {
				st := saveStore(t)
				s := openEditing(t, st, data, "")
				edit(t, s, op)
				var err error
				made := allocated(func() { _, err = s.Save(t.Context(), SaveOptions{}) })
				assert.Less(t, made, uint64(100), "MB allocated for %d KB: it is refused before it unfolds", len(data)>>10)
				assert.Equal(t, engine.CodeTooLarge, code(err))
				assert.Equal(t, data, contents(t, s.Snapshot().Path))
				assert.Empty(t, leftovers(t, s.Snapshot().Path))
			})
		}
	}
}

func TestAFileWithManyObjectsIsSaved(t *testing.T) {
	// Saving is as concurrent with few objects, and many make it minutes slower under the race detector.
	count := 200_000
	if pdftest.RaceDetector {
		count = 20_000
	}
	for name, data := range map[string][]byte{"plain": pdftest.ManyObjects(count, false), "packed": pdftest.ManyObjects(count, true)} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			for _, op := range []string{addHighlight, rotateFirst} {
				edit(t, s, op)
				save(t, s, SaveOptions{})
			}
			assert.Regexp(t, `Pages: +1`, poppler(t, "pdfinfo", s.Snapshot().Path))
		})
	}
}

func TestPicturesMayDifferByRounding(t *testing.T) {
	picture := []byte{0, 255, 120, 9}
	assert.True(t, alike(picture, []byte{40, 215, 130, 9}))
	assert.False(t, alike(picture, []byte{0, 255, 220, 9}))
	assert.False(t, alike(picture, picture[:3]))
}

func TestAFileThatMayNotBeWrittenIsRefused(t *testing.T) {
	t.Run("write protected", func(t *testing.T) {
		st := saveStore(t)
		target := filepath.Join(t.TempDir(), "target.pdf")
		require.NoError(t, os.WriteFile(target, pdftest.Text(1), 0o444))
		s := openEditing(t, st, pdftest.Text(3), "")
		edit(t, s, addHighlight)
		path := s.Snapshot().Path
		require.NoError(t, os.Chmod(path, 0o444))
		restricted := openLocked(t, st, "")
		require.NoError(t, os.Chmod(restricted.Snapshot().Path, 0o444))
		for name, try := range map[string]struct {
			path string
			do   func() error
		}{
			"Save":    {path, func() error { _, err := s.Save(t.Context(), SaveOptions{}); return err }},
			"Save as": {target, func() error { _, err := s.Save(t.Context(), SaveOptions{Path: target}); return err }},
			"Unlock": {restricted.Snapshot().Path, func() error {
				_, _, err := st.Unlock(t.Context(), restricted.ID, UnlockOptions{})
				return err
			}},
		} {
			before := contents(t, try.path)
			assert.Equal(t, CodeAccess, code(try.do()), name)
			assert.Equal(t, before, contents(t, try.path), name)
			assert.Empty(t, leftovers(t, try.path), name)
		}
		unlocked, _, err := st.Unlock(t.Context(), restricted.ID, UnlockOptions{Copy: true})
		require.NoError(t, err, "a copy next to it")
		edit(t, unlocked, addHighlight)
		save(t, unlocked, SaveOptions{})
	})
	t.Run("folder without permission", func(t *testing.T) {
		st := saveStore(t)
		s := openEditing(t, st, pdftest.Text(3), "")
		edit(t, s, addHighlight)
		path := s.Snapshot().Path
		require.NoError(t, os.Chmod(path, 0o400))
		require.NoError(t, os.Chmod(filepath.Dir(path), 0o500))
		t.Cleanup(func() { os.Chmod(filepath.Dir(path), 0o700) })
		before := contents(t, path)
		_, err := s.Save(t.Context(), SaveOptions{})
		assert.Equal(t, CodeAccess, code(err))
		assert.Equal(t, before, contents(t, path))
		assert.True(t, s.Document()["dirty"].(bool))
	})
	t.Run("no file at all", func(t *testing.T) {
		st := saveStore(t)
		s := openEditing(t, st, pdftest.Text(3), "")
		pipe := filepath.Join(t.TempDir(), "pipe.pdf")
		require.NoError(t, syscall.Mkfifo(pipe, 0o600))
		for _, path := range []string{pipe, t.TempDir()} {
			failed := make(chan error, 1)
			go func() {
				_, err := s.Save(context.WithoutCancel(t.Context()), SaveOptions{Path: path})
				failed <- err
			}()
			assert.Equal(t, CodeInvalid, code(await.Next(t, failed, "a save that doesn't wait for a reader of the pipe")))
		}
	})
}

func TestAChangeJustBeforeTheMoveIsNoticed(t *testing.T) {
	for name, prepare := range map[string]func(path string) error{
		"replaced":                func(string) error { return nil },
		"deleted, then a new one": os.Remove,
	} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, pdftest.Text(3), "")
			edit(t, s, addHighlight)
			path, other := s.Snapshot().Path, []byte("another program was here")
			require.NoError(t, prepare(path))
			identityOf = func(name string) (string, error) {
				if len(leftovers(t, path)) > 0 { // the new file is ready
					require.NoError(t, os.WriteFile(path, other, 0o600))
				}
				return atomicfile.Stat(name)
			}
			t.Cleanup(func() { identityOf = atomicfile.Stat })
			_, err := s.Save(t.Context(), SaveOptions{})
			assert.Equal(t, CodeChanged, code(err))
			assert.Equal(t, other, contents(t, path))
			assert.Empty(t, leftovers(t, path))
			save(t, s, SaveOptions{Overwrite: true})
			assert.NotEqual(t, other, contents(t, path))
		})
	}
}

func TestANewFileIsNoMoreOpenThanTheOriginalAndTheUsersMaskAllow(t *testing.T) {
	t.Run("as private as the original", func(t *testing.T) {
		st := saveStore(t)
		for _, mode := range []os.FileMode{0o600, 0o640} {
			restricted := openLocked(t, st, "")
			require.NoError(t, os.Chmod(restricted.Snapshot().Path, mode))
			copied, _, err := st.Unlock(t.Context(), restricted.ID, UnlockOptions{Copy: true, Path: filepath.Join(t.TempDir(), "copy.pdf")})
			require.NoError(t, err)
			saved := save(t, copied, SaveOptions{Path: filepath.Join(t.TempDir(), "new.pdf")})
			for _, path := range []string{copied.Snapshot().Path, saved.Path} {
				info, err := os.Stat(path)
				require.NoError(t, err)
				assert.Equal(t, mode, info.Mode().Perm(), path)
			}
		}
	})
	t.Run("follows the user's mask", func(t *testing.T) {
		old := syscall.Umask(0o027)
		defer syscall.Umask(old)
		st := saveStore(t)
		for original, want := range map[os.FileMode]os.FileMode{0o777: 0o640, 0o666: 0o640, 0o444: 0o640, 0o600: 0o600} {
			s := openEditing(t, st, pdftest.Text(1), "")
			require.NoError(t, os.Chmod(s.Snapshot().Path, original))
			info, err := os.Stat(save(t, s, SaveOptions{Path: filepath.Join(t.TempDir(), "new.pdf")}).Path)
			require.NoError(t, err)
			assert.Equal(t, want, info.Mode().Perm(), "%o", original)
		}
	})
}

func TestAReplacedFileKeepsItsAttributesAndIsSynced(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.Text(1), "")
	path := s.Snapshot().Path
	require.NoError(t, os.Chmod(path, 0o640))
	// An access list: version 2, the owner, user 1 may read, the group, the mask, others.
	list := binary.LittleEndian.AppendUint32(nil, 2)
	for _, entry := range [][3]uint32{{1, 6, 1<<32 - 1}, {2, 4, 1}, {4, 4, 1<<32 - 1}, {0x10, 4, 1<<32 - 1}, {0x20, 0, 1<<32 - 1}} {
		list = binary.LittleEndian.AppendUint16(list, uint16(entry[0]))
		list = binary.LittleEndian.AppendUint16(list, uint16(entry[1]))
		list = binary.LittleEndian.AppendUint32(list, entry[2])
	}
	kept := map[string]string{"user.origin": "mail", "system.posix_acl_access": string(list)}
	for name, value := range kept {
		if err := unix.Setxattr(path, name, []byte(value), 0); errors.Is(err, unix.ENOTSUP) {
			t.Skip("the file system has no", name)
		} else {
			require.NoError(t, err)
		}
	}
	var synced []string
	syncFile = func(file *os.File) error {
		synced = append(synced, file.Name())
		return file.Sync()
	}
	t.Cleanup(func() { syncFile = (*os.File).Sync })
	before, err := os.Stat(path)
	require.NoError(t, err)
	edit(t, s, addHighlight)
	save(t, s, SaveOptions{})
	after, err := os.Stat(path)
	require.NoError(t, err)
	require.False(t, os.SameFile(before, after))
	assert.Equal(t, before.Mode(), after.Mode())
	for name, value := range kept {
		found := make([]byte, 1<<10)
		size, err := unix.Getxattr(path, name, found)
		require.NoError(t, err)
		assert.Equal(t, value, string(found[:size]), name)
	}
	require.Len(t, synced, 2)
	assert.NotEqual(t, path, synced[0], "the new file, before it takes the place")
	assert.Equal(t, filepath.Dir(path), synced[1], "the folder afterwards")
}

// The child process of TestASaveThatFailsOnDiskLeavesTheFile has its own mounts. path is in a small file system of its
// own.
var diskFaults = map[string]struct {
	fault func(t *testing.T, path string)
	want  string
}{
	"disk full": {fillDisk, CodeSpace},
	"disk full, written in place": {func(t *testing.T, path string) {
		require.NoError(t, os.Link(path, path+".twin"))
		fillDisk(t, path)
	}, CodeSpace},
	"rename": {func(t *testing.T, path string) {
		require.NoError(t, syscall.Mount(path, path, "", syscall.MS_BIND, ""))
	}, CodeIO},
	"sync": {func(t *testing.T, _ string) { failSync(t) }, CodeIO},
	"sync, written in place": {func(t *testing.T, path string) {
		require.NoError(t, os.Link(path, path+".twin"))
		failSync(t)
	}, CodeIO},
	"read-only": {func(t *testing.T, path string) {
		require.NoError(t, syscall.Mount("", filepath.Dir(path), "", syscall.MS_REMOUNT|syscall.MS_RDONLY, ""))
	}, CodeAccess},
}

func fillDisk(t *testing.T, path string) {
	filler, err := os.Create(filepath.Join(filepath.Dir(path), "filler"))
	require.NoError(t, err)
	defer filler.Close()
	_, err = io.Copy(filler, io.LimitReader(zeros{}, 1<<30))
	require.ErrorIs(t, err, syscall.ENOSPC)
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// Every fsync of this process fails with EIO.
func failSync(t *testing.T) {
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0}, // the number of the system call
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_FSYNC, Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EIO)},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	require.NoError(t, unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0))
	_, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&program)))
	require.Zero(t, errno)
}

const (
	faultVariable  = "DPDF_TEST_FAULT"
	engineVariable = "DPDF_TEST_ENGINE"
)

func child(t *testing.T, test, fault string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+test+"$", "-test.v", "-test.timeout=60s")
	cmd.Env = append(os.Environ(), faultVariable+"="+fault, engineVariable+"="+compiled, "XDG_STATE_HOME="+t.TempDir())
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
	return cmd
}

func childStore(t *testing.T) *Store {
	e := engine.New(os.Getenv(engineVariable))
	st := NewStore(Config{Engine: e, Publish: func(string, any) {}})
	t.Cleanup(func() { st.Shutdown(); e.Close() })
	return st
}

func TestASaveThatFailsOnDiskLeavesTheFile(t *testing.T) {
	if name := os.Getenv(faultVariable); name != "" {
		failOnDisk(t, name)
		return
	}
	// The children share the compiled engine.
	st, _ := testStore(t)
	openData(t, st, pdftest.Text(1))
	for name := range diskFaults {
		t.Run(name, func(t *testing.T) {
			out, err := child(t, "TestASaveThatFailsOnDiskLeavesTheFile", name).CombinedOutput()
			if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOSPC) {
				t.Skip("user namespaces aren't allowed here")
			}
			require.NoError(t, err, string(out))
			require.Contains(t, string(out), "--- PASS")
		})
	}
}

func failOnDisk(t *testing.T, name string) {
	test := diskFaults[name]
	dir := t.TempDir()
	require.NoError(t, syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""))
	require.NoError(t, syscall.Mount("tmpfs", dir, "tmpfs", 0, "size=1m"))
	t.Cleanup(func() { syscall.Unmount(dir, syscall.MNT_DETACH) })
	path := filepath.Join(dir, "test.pdf")
	data := pdftest.Text(20)
	require.NoError(t, os.WriteFile(path, data, 0o640))
	st := childStore(t)
	s, _, err := st.Open(t.Context(), path, "")
	require.NoError(t, err)
	require.NoError(t, s.SetMode(Edit))
	edit(t, s, addHighlight)

	test.fault(t, path)
	before := leftovers(t, path)
	_, err = s.Save(t.Context(), SaveOptions{})
	t.Log(err)
	assert.Equal(t, test.want, code(err))
	assert.Equal(t, data, contents(t, path))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o640), info.Mode())
	assert.Equal(t, before, leftovers(t, path))
	assert.True(t, s.Document()["dirty"].(bool))
}

// A killed app must leave one of the versions it was writing, never a part of one.
func TestAKilledSaveLeavesAWholeFile(t *testing.T) {
	const variable = "DPDF_TEST_KILLED"
	if path := os.Getenv(variable); path != "" {
		st := childStore(t)
		s, _, err := st.Open(t.Context(), path, "")
		require.NoError(t, err)
		require.NoError(t, s.SetMode(Edit))
		for {
			edit(t, s, addHighlight)
			save(t, s, SaveOptions{})
			fmt.Fprintln(os.Stderr, "saved")
		}
	}
	st := saveStore(t)
	data := pdftest.Text(200)
	path := filepath.Join(t.TempDir(), "test.pdf")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	for round := range 5 {
		cmd := child(t, "TestAKilledSaveLeavesAWholeFile", "")
		cmd.SysProcAttr = nil
		cmd.Env = append(cmd.Env, variable+"="+path)
		output, err := cmd.StderrPipe()
		require.NoError(t, err)
		require.NoError(t, cmd.Start())
		_, err = io.ReadFull(output, make([]byte, len("saved")))
		require.NoError(t, err)
		time.Sleep(time.Duration(round) * 7 * time.Millisecond) //nolint:forbidigo // picks a moment to kill, and each is right
		require.NoError(t, cmd.Process.Kill())
		_ = cmd.Wait()
		written := contents(t, path)
		require.True(t, bytes.HasPrefix(written, data))
		src := openedSource(t, written, "")
		info, err := describe(t, st, src)
		require.NoError(t, err)
		assert.False(t, info.Rebuilt)
		assert.NotEmpty(t, annotsOf(t, st, src, 0))
		st.Engine.Forget(src)
	}
}

// A source reads from disk when the file is too large for memory.
func readFromDisk(t *testing.T, s *Session, source, path string) *os.File {
	t.Helper()
	file, err := os.Open(path)
	require.NoError(t, err)
	info, err := file.Stat()
	require.NoError(t, err)
	onDisk, err := engine.NewSource(file, info.Size(), "")
	require.NoError(t, err)
	_, err = onDisk.Checksum(t.Context())
	require.NoError(t, err)
	s.sources[source].file = onDisk
	return file
}

func TestALargeFileReadFromDiskIsNotPulledOutFromUnderItsPages(t *testing.T) {
	t.Run("of another document", func(t *testing.T) {
		st := saveStore(t)
		path := filepath.Join(t.TempDir(), "large.pdf")
		require.NoError(t, os.WriteFile(path, pdftest.Links(), 0o600))
		require.NoError(t, os.Link(path, path+".twin"))
		reader := openEditing(t, st, pdftest.Text(2), "")
		edit(t, reader, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+path+`"}}`)
		readFromDisk(t, reader, reader.Snapshot().State.Pages[1].Source, path)

		writer := openEditing(t, st, pdftest.Text(3), "")
		before := contents(t, path)
		_, err := writer.Save(t.Context(), SaveOptions{Path: path})
		assert.Equal(t, CodeAccess, code(err))
		assert.Equal(t, before, contents(t, path))
		save(t, reader, SaveOptions{})
	})
	t.Run("with a new date", func(t *testing.T) {
		st := saveStore(t)
		s := openEditing(t, st, pdftest.Text(3), "")
		path := s.Snapshot().Path
		readFromDisk(t, s, s.Snapshot().State.Pages[0].Source, path)
		edit(t, s, addHighlight)
		later := time.Now().Add(time.Hour)
		require.NoError(t, os.Chtimes(path, later, later))
		save(t, s, SaveOptions{})
		save(t, s, SaveOptions{Path: filepath.Join(t.TempDir(), "other.pdf")})
	})
	t.Run("linked, then overwritten", func(t *testing.T) {
		st := saveStore(t)
		s := openEditing(t, st, pdftest.Text(3), "")
		path := s.Snapshot().Path
		edit(t, s, addHighlight)
		file := readFromDisk(t, s, s.Snapshot().State.Pages[0].Source, path)

		require.NoError(t, os.Link(path, path+".twin"))
		before := contents(t, path)
		_, err := s.Save(t.Context(), SaveOptions{})
		assert.Equal(t, CodeAccess, code(err), "it would be written in place, under the pages being read")
		assert.Equal(t, before, contents(t, path))
		require.NoError(t, os.Remove(path+".twin"))
		save(t, s, SaveOptions{})
		edit(t, s, addHighlight)
		save(t, s, SaveOptions{})

		overwritten, err := os.OpenFile("/proc/self/fd/"+strconv.Itoa(int(file.Fd())), os.O_WRONLY, 0)
		require.NoError(t, err)
		_, err = overwritten.WriteAt([]byte("other"), 100)
		require.NoError(t, err)
		require.NoError(t, overwritten.Close())
		edit(t, s, addHighlight)
		_, err = s.Save(t.Context(), SaveOptions{})
		assert.Equal(t, CodeReopen, code(err))
	})
}

func TestATextBoxInAnyScriptComesBackAndChanges(t *testing.T) {
	st := saveStore(t)
	const text = "中文字符测试\nمرحبا بالعالم"
	s := openEditing(t, st, pdftest.Text(1), "")
	op, err := json.Marshal(map[string]any{"type": "annot.add", "annots": []any{map[string]any{
		"page": "P0", "kind": "textbox", "color": "#e5484d", "fontSize": 20, "text": text, "rect": []int{100, 5, 300, 50},
	}}})
	require.NoError(t, err)
	if err := tryEdit(t.Context(), s, string(op), false); code(err) == "UNENCODABLE" {
		pdftest.Missing(t, "a font for "+text)
	} else {
		require.NoError(t, err)
	}
	box := s.Snapshot().State.Pages[0].Added[0].Rect
	path := save(t, s, SaveOptions{}).Path
	assert.Greater(t, inked(t, path, 0, 100, 5, 300, 25), 100)
	assert.Greater(t, inked(t, path, 0, 100, 30, 300, 25), 100)

	again, _, err := st.Open(t.Context(), copyOf(t, path), "")
	require.NoError(t, err)
	require.NoError(t, again.SetMode(Edit))
	edit(t, again, `{"type":"annot.update","id":"P0a0","color":"#0b9a2c"}`)
	other := save(t, again, SaveOptions{}).Path
	src := openedSource(t, contents(t, other), "")
	defer st.Engine.Forget(src)
	annots := annotsOf(t, st, src, 0)
	require.Len(t, annots, 1)
	assert.Equal(t, text, annots[0].Text)
	assert.Equal(t, "#0b9a2c", annots[0].Color)
	assert.InDelta(t, 20, annots[0].FontSize, 0.001)
	assert.InDeltaSlice(t, box[:], annots[0].Rect[:], 0.01, "the box doesn't grow with what sticks out of it")
	before, after := openedSource(t, contents(t, path), ""), src
	defer st.Engine.Forget(before)
	assert.NotEqual(t, pictureOf(t, st, before, 0, 0), pictureOf(t, st, after, 0, 0))
}

// locked forbids changes and needs password to be opened.
func locked(t *testing.T, password string) []byte {
	t.Helper()
	return encrypted(t, pdftest.Annotations(), ciphers["AES-256"], password, model.PermissionsPrint)
}

func openLocked(t *testing.T, st *Store, password string) *Session {
	t.Helper()
	path := filepath.Join(t.TempDir(), "locked.pdf")
	require.NoError(t, os.WriteFile(path, locked(t, password), 0o640))
	s, _, err := st.Open(t.Context(), path, password)
	require.NoError(t, err)
	require.Equal(t, CodeNotAllowed, code(s.SetMode(Edit)))
	return s
}

func TestRestrictionsAreRemovedAndAPasswordStays(t *testing.T) {
	for _, password := range []string{"", "geheim ü"} {
		for _, copied := range []bool{true, false} {
			t.Run(fmt.Sprintf("password %q, copy %v", password, copied), func(t *testing.T) {
				st := saveStore(t)
				s := openLocked(t, st, password)
				path := s.Snapshot().Path
				before := contents(t, path)
				pictures := pictureOf(t, st, s.Source(s.Snapshot().State.Pages[0].Source), 0, 0)
				unlocked, replaces, err := st.Unlock(t.Context(), s.ID, UnlockOptions{Copy: copied})
				require.NoError(t, err)
				now := unlocked.Snapshot().Path
				if copied {
					assert.Empty(t, replaces)
					assert.Equal(t, filepath.Join(filepath.Dir(path), "locked (copy).pdf"), now)
					assert.Equal(t, before, contents(t, path))
					second, _, err := st.Unlock(t.Context(), s.ID, UnlockOptions{Copy: true})
					require.NoError(t, err)
					assert.Equal(t, "locked (copy 2).pdf", second.Document()["title"])
				} else {
					assert.Equal(t, s.ID, replaces)
					assert.Equal(t, path, now)
					_, err := st.Get(s.ID)
					assert.Equal(t, CodeNoDocument, code(err))
				}
				info, err := os.Stat(now)
				require.NoError(t, err)
				assert.Equal(t, os.FileMode(0o640), info.Mode())
				assert.Equal(t, unlocked, st.At(now))
				assert.Equal(t, Edit, unlocked.Document()["mode"])
				assert.Equal(t, pictures, pictureOf(t, st, unlocked.Source(unlocked.Snapshot().State.Pages[0].Source), 0, 0))
				_, err = describe(t, st, openedSource(t, contents(t, now), ""))
				if password == "" {
					assert.NoError(t, err)
				} else {
					assert.Equal(t, engine.CodePassword, code(err))
				}
				edit(t, unlocked, addHighlight)
				save(t, unlocked, SaveOptions{})
				edit(t, unlocked, rotateFirst)
				save(t, unlocked, SaveOptions{})
			})
		}
	}
}

func TestAnUnlockThatFailsChangesNothing(t *testing.T) {
	st := saveStore(t)
	s := openLocked(t, st, "")
	path := s.Snapshot().Path
	before := contents(t, path)
	unchanged := func() {
		t.Helper()
		assert.Equal(t, before, contents(t, path))
		assert.Empty(t, leftovers(t, path))
		still, err := st.Get(s.ID)
		require.NoError(t, err)
		assert.Equal(t, s, still)
		assert.Len(t, st.open, 1)
	}
	real := st.Engine
	st.Engine = replacedEngine{Engine: real, assemble: func(_ context.Context, _ engine.Assembly, w io.Writer) error {
		_, err := w.Write(before) // still restricted
		return err
	}}
	for _, copied := range []bool{true, false} {
		_, _, err := st.Unlock(t.Context(), s.ID, UnlockOptions{Copy: copied})
		assert.Error(t, err)
		unchanged()
	}
	st.Engine = real

	require.NoError(t, os.Chmod(filepath.Dir(path), 0o500))
	_, _, err := st.Unlock(t.Context(), s.ID, UnlockOptions{Copy: true})
	assert.Equal(t, CodeAccess, code(err))
	unchanged()
	elsewhere := filepath.Join(t.TempDir(), "chosen.pdf")
	unlocked, _, err := st.Unlock(t.Context(), s.ID, UnlockOptions{Copy: true, Path: elsewhere})
	require.NoError(t, err)
	require.NoError(t, st.Close(unlocked.ID, false))
	require.NoError(t, os.Chmod(filepath.Dir(path), 0o700))
	unchanged()

	_, _, err = st.Unlock(t.Context(), s.ID, UnlockOptions{Copy: true, Path: path})
	assert.Equal(t, CodeInvalid, code(err))
	before = append(before, '\n')
	require.NoError(t, os.WriteFile(path, before, 0o600))
	_, _, err = st.Unlock(t.Context(), s.ID, UnlockOptions{})
	assert.Equal(t, CodeChanged, code(err))
	unchanged()
	plain := openEditing(t, st, pdftest.Text(1), "")
	_, _, err = st.Unlock(t.Context(), plain.ID, UnlockOptions{Copy: true})
	assert.Equal(t, CodeInvalid, code(err))
}

// refitted has the signature leave out its /Contents again after the file was written anew.
func refitted(t *testing.T, file []byte) []byte {
	t.Helper()
	contents := regexp.MustCompile(`/Contents\s*(<[0-9a-fA-F]{1000,}>)`).FindSubmatchIndex(file)
	numbers := regexp.MustCompile(`/ByteRange\s*\[0 (\d+) (\d+)`).FindSubmatchIndex(file)
	require.NotNil(t, contents)
	require.NotNil(t, numbers)
	file = bytes.Clone(file)
	for i := 2; i < 6; i += 2 {
		width := numbers[i+1] - numbers[i]
		place := fmt.Sprintf("%0*d", width, contents[i/2+1])
		require.Len(t, place, width)
		copy(file[numbers[i]:], place)
	}
	return file
}

func TestUnlockingASignedDocumentAsks(t *testing.T) {
	for name, data := range signedFiles(t) {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			// pdfsig can't sign a file and then restrict it. Encrypting it afterwards keeps the signature's field.
			data = refitted(t, encrypted(t, data, ciphers["AES-256"], "", model.PermissionsPrint))
			s := openData(t, st, data)
			for effect, copied := range map[Effect]bool{EffectFile: false, EffectCopy: true} {
				_, _, err := st.Unlock(t.Context(), s.ID, UnlockOptions{Copy: copied})
				var refused *Error
				require.ErrorAs(t, err, &refused)
				assert.Equal(t, effect, refused.Effect)
			}
			_, _, err := st.Unlock(t.Context(), s.ID, UnlockOptions{Copy: true, ConfirmSigned: true})
			require.NoError(t, err)
			// Agreeing to an unsigned copy says nothing about the original.
			_, _, err = st.Unlock(t.Context(), s.ID, UnlockOptions{})
			assert.Equal(t, CodeSigned, code(err))
			assert.Equal(t, data, contents(t, s.Snapshot().Path))
		})
	}
}
