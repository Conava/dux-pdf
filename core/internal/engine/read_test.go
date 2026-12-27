package engine

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

func readDoc(t *testing.T, data []byte, password string, read func(Doc) error) {
	t.Helper()
	e := startEngine(t)
	src, err := NewSource(bytes.NewReader(data), int64(len(data)), password)
	require.NoError(t, err)
	require.NoError(t, e.With(context.Background(), src, Interactive, read))
}

func TestAnnotationsAreReadWithTheirColorsPlacesAndParents(t *testing.T) {
	for name, drawFirst := range map[string]bool{"at once": false, "after drawing": true} {
		t.Run(name, func(t *testing.T) {
			readDoc(t, pdftest.Annotations(), "", func(d Doc) error {
				if drawFirst {
					pixels := make([]byte, 60*85*4)
					require.NoError(t, d.Render(RenderRequest{W: 60, H: 85, Width: 60, Height: 85}, pixels))
				}
				annots, err := d.Annots(0)
				require.NoError(t, err)
				require.Len(t, annots, 6)

				highlight := annots[0]
				assert.Equal(t, "Highlight", highlight.Subtype)
				assert.Equal(t, [][8]float64{{58, 714, 310, 714, 58, 696, 310, 696}}, highlight.Quads)
				assert.Equal(t, "#ffd833", highlight.Color)
				assert.Equal(t, "Check this line", highlight.Text)
				assert.Equal(t, "Another Reader", highlight.Author)
				assert.Equal(t, "highlight-1", highlight.Name)
				assert.Equal(t, time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC), highlight.Modified)
				assert.Equal(t, -1, highlight.Parent)

				assert.Equal(t, "Text", annots[1].Subtype)
				assert.Equal(t, "#ffcc00", annots[1].Color)
				assert.Equal(t, [4]float64{400, 690, 420, 710}, annots[1].Rect)
				assert.Equal(t, "Popup", annots[2].Subtype)
				assert.Equal(t, 1, annots[2].Parent)
				assert.Equal(t, "Stamp", annots[3].Subtype)
				assert.Equal(t, "#cc1a1a", annots[3].Color)
				assert.Equal(t, "Square", annots[4].Subtype)
				assert.Equal(t, 0, annots[5].Parent, "a reply belongs to the highlight")

				none, err := d.Annots(1)
				require.NoError(t, err)
				assert.Empty(t, none)
				return nil
			})
		})
	}
}

// Entries that are no annotation, ones without an appearance, and markups with their corners in either order.
func TestOddAnnotationsKeepTheirNumberAndLook(t *testing.T) {
	file := pdf("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Annots[null 99 0 R 7 <<>> 4 0 R 5 0 R 6 0 R 7 0 R 8 0 R 9 0 R]>>",
		"<</Subtype/Text/Contents(note)/Rect[0 0 9 9]>>", "<</Subtype/Hologram/Contents(new)/Rect[0 0 9 9]>>",
		"<</Subtype/Ink/InkList[[10 10 50 50]]/C[1 0 0]/BS<</W 5>>/Rect[0 0 60 60]>>",
		"<</Subtype/Text/C[1 0.8 0]/Rect[90 90 99 99]>>",
		"<</Subtype/Highlight/QuadPoints[0 10 50 10 0 0 50 0]/Rect[0 0 50 10]>>",
		"<</Subtype/Highlight/QuadPoints[0 0 50 0 50 10 0 10]/Rect[0 0 50 10]>>")
	readDoc(t, file, "", func(d Doc) error {
		for range 2 { // reading draws the page, so the second time is different
			annots, err := d.Annots(0)
			require.NoError(t, err)
			var kinds []string
			for _, annot := range annots {
				kinds = append(kinds, annot.Subtype)
			}
			require.Equal(t, []string{"", "", "", "", "Text", "Unknown", "Ink", "Text", "Highlight", "Highlight"}, kinds)
			assert.Equal(t, 5.0, annots[6].Width)
			assert.Equal(t, "#ff0000", annots[6].Color)
			assert.Equal(t, "#ffcc00", annots[7].Color)
			corners := [][8]float64{{0, 10, 50, 10, 0, 0, 50, 0}}
			assert.Equal(t, corners, annots[8].Quads)
			assert.Equal(t, corners, annots[9].Quads, "corners going around")
		}
		return nil
	})
}

func TestTextBoxColorAndSizeComeFromTheDefaultAppearance(t *testing.T) {
	lines := []struct {
		line, color string
		size        float64
	}{
		{"0 0 1 rg /Helv 12.5 Tf", "#0000ff", 12.5},
		{"/Helv 0 Tf 0.5 g", "#808080", 12},
		{"/F1 9 Tf 0 1 1 0 k", "#ff0000", 9},
		{"rg Tf", "#000000", 12},
		{"", "#000000", 12},
	}
	refs, objects := "", []string{}
	for i, line := range lines {
		refs += fmt.Sprintf("%d 0 R ", 4+i)
		objects = append(objects, fmt.Sprintf("<</Subtype/FreeText/DA(%s)/Rect[0 0 100 50]>>", line.line))
	}
	readDoc(t, signable("", "/Annots["+refs+"]", objects...), "", func(d Doc) error {
		annots, err := d.Annots(0)
		require.NoError(t, err)
		require.Len(t, annots, len(lines))
		for i, line := range lines {
			assert.Equal(t, line.color, annots[i].Color, line.line)
			assert.Equal(t, line.size, annots[i].FontSize, line.line)
		}
		return nil
	})
}

func TestOutlineAndLinksKeepTheirTargets(t *testing.T) {
	readDoc(t, pdftest.Links(), "", func(d Doc) error {
		items, err := d.Outline()
		require.NoError(t, err)
		var got []string
		for _, item := range items {
			got = append(got, strings.Repeat(" ", item.Level)+item.Title)
			require.NotNil(t, item.Dest.At)
			assert.Equal(t, 780.0, item.Dest.At[1])
		}
		assert.Equal(t, []string{"Section 1", " Section 2", "Section 3", "Section 4"}, got, "the loop is not cut")
		assert.Equal(t, 3, items[3].Dest.Page)

		links, err := d.Links(0)
		require.NoError(t, err)
		require.Len(t, links, 4)
		assert.Equal(t, [4]float64{56, 696, 180, 714}, links[0].Rect)
		assert.Equal(t, 2, links[0].Dest.Page)
		assert.Equal(t, "https://example.org/page", links[1].URI)
		assert.Equal(t, -1, links[1].Dest.Page)
		assert.Equal(t, -1, links[3].Dest.Page)
		assert.Empty(t, links[3].URI, "a program is no address")
		return nil
	})
}

func TestInfoSaysWhatTheFileAllows(t *testing.T) {
	readDoc(t, pdftest.Text(1), "", func(d Doc) error {
		info, err := d.Info()
		require.NoError(t, err)
		assert.Equal(t, "Test document", info.Title)
		assert.Equal(t, "1.7", info.Version)
		assert.Equal(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), info.Created)
		assert.False(t, info.Encrypted)
		assert.False(t, info.Restricted())
		assert.False(t, info.Rebuilt)
		return nil
	})
	readDoc(t, pdftest.Locked(), "", func(d Doc) error {
		info, err := d.Info()
		require.NoError(t, err)
		assert.True(t, info.Encrypted)
		assert.True(t, info.Restricted())
		return nil
	})
	readDoc(t, pdftest.Locked(), pdftest.OwnerPassword, func(d Doc) error {
		info, err := d.Info()
		require.NoError(t, err)
		assert.False(t, info.Restricted(), "the owner may do everything")
		return nil
	})
	readDoc(t, pdftest.BadXref(), "", func(d Doc) error {
		info, err := d.Info()
		require.NoError(t, err)
		assert.True(t, info.Rebuilt)
		return nil
	})
}

// The first object is the catalog.
func pdf(objects ...string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	var offsets []int
	for i, object := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, start)
	return b.Bytes()
}

// The further objects are numbered from 4 on.
func signable(catalog, page string, more ...string) []byte {
	return pdftest.Fitted(pdf(append([]string{
		"<</Type/Catalog/Pages 2 0 R" + catalog + ">>",
		"<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]" + page + ">>",
	}, more...)...))
}

func signaturesIn(t *testing.T, file []byte) (count, certification int) {
	t.Helper()
	readDoc(t, file, "", func(d Doc) error {
		info, err := d.Info()
		require.NoError(t, err)
		src, err := NewSource(bytes.NewReader(file), int64(len(file)), "")
		require.NoError(t, err)
		info = WithSignatures(t.Context(), src, info)
		count, certification = info.Signatures, info.Certification
		return nil
	})
	return count, certification
}

func TestSignaturesAreFoundWhereverTheyAre(t *testing.T) {
	const (
		signature = "<</Type/Sig/Filter/Adobe.PPKLite/ByteRange" + pdftest.Unfitted + "/Contents<3080>>>"
		empty     = "<</Type/Sig/ByteRange[0 0 0 0]/Contents<>>>"
		form      = "/AcroForm<</Fields[4 0 R]>>"
		noFields  = "/AcroForm<</Fields[]>>"
		annot     = "/Annots[4 0 R]"
	)
	limited := func(method, params string) string {
		return "<</Type/Sig/ByteRange" + pdftest.Unfitted + "/Contents<3080>/Reference[<</TransformMethod/" + method + "/TransformParams<<" + params + ">>>>]>>"
	}
	deep := []string{}
	for i := range 100 {
		deep = append(deep, fmt.Sprintf("<</Kids[%d 0 R]>>", 5+i))
	}
	many := make([]string, maxFormObjects)
	for i := range many {
		many[i] = "null"
	}
	many[0], many[1] = "<</FT/Sig/V 5 0 R>>", signature
	for name, test := range map[string]struct {
		file                 []byte
		count, certification int
	}{
		"no form":                    {pdftest.Text(1), 0, 0},
		"no signature":               {signable(form, "", "<</FT/Tx/T(name)/V(Ada)>>"), 0, 0},
		"not signed yet":             {signable(form, "", "<</FT/Sig/V 5 0 R>>", empty), 0, 0},
		"below a parent":             {signable(form, "", "<</T(form)/Kids[5 0 R]>>", "<</FT/Sig/Parent 4 0 R/V 6 0 R>>", signature), 1, 0},
		"type on the parent":         {signable(form, "", "<</FT/Sig/T(form)/Kids[5 0 R]>>", "<</Parent 4 0 R/V 6 0 R>>", signature), 1, 0},
		"value on the parent":        {signable(form, "", "<</T(form)/V 6 0 R/Kids[5 0 R]>>", "<</FT/Sig/Parent 4 0 R>>", signature), 1, 0},
		"loop":                       {signable(form, "", "<</Kids[4 0 R 5 0 R]>>", "<</Kids[4 0 R]/V 6 0 R>>", signature), 1, 0},
		"on a page, form is empty":   {signable(noFields, annot, "<</FT/Sig/V 5 0 R>>", signature), 1, 0},
		"on a page, no form":         {signable("", annot, "<</FT/Sig/V 5 0 R>>", signature), 1, 0},
		"on a page, form has others": {signable("/AcroForm<</Fields[6 0 R]>>", annot, "<</FT/Sig/V 5 0 R>>", signature, "<</FT/Tx/V(x)>>"), 1, 0},
		"on a page, parent is signed": {
			signable(noFields, annot, "<</FT/Sig/Parent 6 0 R>>", signature, "<</V 5 0 R>>"), 1, 0,
		},
		"parent doesn't list it": {signable("/AcroForm<</Fields[6 0 R]>>", annot, "<</Parent 6 0 R/V 5 0 R>>", signature, "<</Kids[]>>"), 1, 0},
		"certified, no form":     {signable("/Perms<</DocMDP 4 0 R>>", "", limited("DocMDP", "/P 3")), 1, 3},
		"certified, no reference": {
			signable("/Perms<</DocMDP 4 0 R>>", "", signature), 1, 1,
		},
		"usage rights": {signable("/Perms<</UR3 4 0 R>>", "", limited("UR3", "/Annots[/Create]")), 1, 1},
		"field lock":   {signable(form, "", "<</FT/Sig/V 5 0 R/Lock<</Action/All/P 1>>>>", limited("FieldMDP", "/Action/All")), 1, 1},
		"field rules":  {signable(form, "", "<</FT/Sig/V 5 0 R>>", limited("FieldMDP", "/Action/All/P 2")), 1, 2},
		"strictest counts": {
			signable(form, "", "<</Kids[5 0 R 6 0 R 7 0 R]>>", "<</V 8 0 R>>", "<</V 9 0 R>>", "<</V 10 0 R>>",
				limited("DocMDP", "/P 3"), limited("DocMDP", ""), signature), 3, 2,
		},
		"escaped name":      {signable("", annot, "<</FT/Sig/V 5 0 R>>", strings.Replace(signature, "/ByteRange", "/#42yte#52ang#65", 1)), 1, 0},
		"too deep":          {signable(form, "", append(deep, signature)...), 1, 1},
		"one isn't reached": {signable(form, "", "<</FT/Sig/V 5 0 R>>", empty, signature, "<</Old 6 0 R>>"), 1, 1},
		"its limits are missing": {
			signable(form, "", "<</FT/Sig/V 5 0 R>>", "<</ByteRange"+pdftest.Unfitted+"/Contents<3080>/Reference 9 0 R>>"), 1, 1,
		},
		"can't be read":    {signable(form, "", "[1 2]", signature), 1, 1},
		"too many objects": {signable(form, "", many...), 1, 1},
		// Here the question isn't needed.
		"only written about": {signable("", "/Contents 4 0 R", "<</Length 27>>\nstream\nBT (see /ByteRange) Tj ET   \nendstream"), 1, 1},
	} {
		count, certification := signaturesIn(t, test.file)
		assert.Equal(t, test.count, count, name)
		assert.Equal(t, test.certification, certification, name)
	}
}

// added is file with objects added at its end, as other programs save changes. An empty object is freed.
func added(file []byte, objects map[int]string) []byte {
	b := bytes.NewBuffer(bytes.Clone(file))
	before := file[bytes.LastIndex(file, []byte("startxref\n"))+len("startxref\n"):]
	prev, _, _ := bytes.Cut(before, []byte("\n"))
	var table bytes.Buffer
	for _, number := range slices.Sorted(maps.Keys(objects)) {
		if objects[number] == "" {
			fmt.Fprintf(&table, "%d 1\n0000000000 00001 f \n", number)
			continue
		}
		fmt.Fprintf(&table, "%d 1\n%010d 00000 n \n", number, b.Len())
		fmt.Fprintf(b, "%d 0 obj\n%s\nendobj\n", number, objects[number])
	}
	start := b.Len()
	fmt.Fprintf(b, "xref\n%strailer\n<</Size 20/Root 1 0 R/Prev %s>>\nstartxref\n%d\n%%%%EOF\n", &table, prev, start)
	return b.Bytes()
}

func TestASignatureThatIsGoneOrBrokenDoesNotCount(t *testing.T) {
	const (
		form      = "/AcroForm<</Fields[4 0 R]>>"
		annot     = "/Annots[4 0 R]"
		field     = "<</FT/Sig/T(a)/V 5 0 R>>"
		signature = "<</Type/Sig/ByteRange" + pdftest.Unfitted + "/Contents<3080>>>"
		certified = "<</Type/Sig/ByteRange" + pdftest.Unfitted + "/Contents<3080>/Reference[<</TransformMethod/DocMDP/TransformParams<</P 1>>>>]>>"
		noForm    = "<</Type/Catalog/Pages 2 0 R>>"
	)
	moved := func(file []byte) []byte {
		return bytes.ReplaceAll(file, []byte("ByteRange[0 0"), []byte("ByteRange[0 1"))
	}
	plain := signable(form, "", field, signature)
	for name, test := range map[string]struct {
		file                 []byte
		count, certification int
	}{
		"broken":                       {moved(plain), 0, 0},
		"broken, on a page":            {moved(signable("", annot, field, signature)), 0, 0},
		"certified, broken":            {moved(signable(form+"/Perms<</DocMDP 5 0 R>>", "", field, certified)), 0, 0},
		"usage rights, broken":         {moved(signable("/Perms<</UR3 4 0 R>>", "", signature)), 0, 0},
		"broken, form can't be read":   {moved(signable(form, "", "[1 2]", signature)), 1, 1},
		"broken, next to a valid one":  {signable("/AcroForm<</Fields[4 0 R 6 0 R]>>", "", field, "<</ByteRange[0 9 12 9]/Contents<3080>>>", "<</V 7 0 R>>", signature), 1, 0},
		"cut off":                      {signable(form, "", field, "<</ByteRange[0 9 12 9999]/Contents<3080>>>"), 0, 0},
		"list can't be read":           {signable(form, "", field, "<</ByteRange[0 1.5 2 3]/Contents<3080>>>"), 1, 0},
		"brackets are covered":         {bracketsCovered(plain), 1, 0},
		"counted from the header":      {append([]byte("junk\n"), plain...), 1, 0},
		"removed, left behind":         {added(plain, map[int]string{1: noForm, 4: "<<>>"}), 0, 0},
		"removed, freed":               {added(plain, map[int]string{1: noForm, 4: "", 5: ""}), 0, 0},
		"freed, field still names it":  {added(plain, map[int]string{5: ""}), 1, 0},
		"removed, but still in use":    {added(plain, map[int]string{1: noForm}), 1, 1},
		"replaced by itself":           {added(plain, map[int]string{4: field}), 1, 0},
		"replaced, form can't be read": {added(plain, map[int]string{4: "[1 2]"}), 1, 1},
		"table doesn't know it": {
			bytes.Replace(signable("", "", "<</Old 5 0 R>>", signature), []byte("0 6\n"), []byte("0 5\n"), 1), 1, 1,
		},
		"table has it elsewhere": {added(signable("", "", "<<>>", signature), map[int]string{4: "<</Old 5 0 R>>"}), 1, 1},
		"another number in front of it": {
			added(signable("", "", "<</Old 5 0 R>>", "<</Reason(9 0 obj)/ByteRange"+pdftest.Unfitted+"/Contents<3080>>>"), map[int]string{9: ""}), 1, 1,
		},
		"in a list of objects": {signable("", "", objectStream("6 0 "+signature)), 1, 1},
	} {
		count, certification := signaturesIn(t, test.file)
		assert.Equal(t, test.count, count, name)
		assert.Equal(t, test.certification, certification, name)
	}
}

func TestAFileOnDiskIsKnownByItsContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.pdf")
	data := pdftest.Text(3)
	onDisk := func() *Source {
		require.NoError(t, os.WriteFile(path, data, 0o600))
		file, err := os.Open(path)
		require.NoError(t, err)
		src, err := NewSource(file, int64(len(data)), "")
		require.NoError(t, err)
		t.Cleanup(func() { src.Close() })
		return src
	}
	write := func(at int, text string, date time.Time) {
		file, err := os.OpenFile(path, os.O_WRONLY, 0)
		require.NoError(t, err)
		_, err = file.WriteAt([]byte(text), int64(at))
		require.NoError(t, err)
		require.NoError(t, file.Close())
		require.NoError(t, os.Chtimes(path, date, date))
	}
	later := time.Now().Add(time.Hour)
	intact := func(src *Source) bool {
		same, err := src.Intact(t.Context())
		require.NoError(t, err)
		return same
	}

	src := onDisk()
	sum, err := src.Checksum(t.Context())
	require.NoError(t, err)
	inMemory, err := openFixture(t, data).Checksum(t.Context())
	require.NoError(t, err)
	assert.Equal(t, inMemory, sum)
	write(0, "%PDF", later)
	assert.True(t, intact(src), "only the date is new")
	write(len(data)/2, "other", later.Add(time.Hour))
	assert.False(t, intact(src))
	write(0, string(data), later.Add(2*time.Hour))
	assert.True(t, intact(src), "and back again")

	src = onDisk()
	write(len(data)/2, "other", later)
	_, err = src.Checksum(t.Context())
	require.Error(t, err, "changed before anybody read it")
	assert.False(t, intact(src))
	assert.Equal(t, 1, WithSignatures(t.Context(), src, DocInfo{}).Signatures)

	src = onDisk()
	given, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = src.Checksum(given)
	require.ErrorIs(t, err, context.Canceled)
	again, err := src.Checksum(t.Context())
	require.NoError(t, err, "one that gives up doesn't spoil it for the others")
	assert.Equal(t, sum, again)
}

func objectStream(content string) string {
	return fmt.Sprintf("<</Type/ObjStm/N 1/First 4/Length %d>>\nstream\n%s\nendstream", len(content), content)
}

// bracketsCovered has the signature cover the brackets of its /Contents too, which some programs do.
func bracketsCovered(file []byte) []byte {
	at := bytes.Index(file, []byte("/ByteRange[")) + len("/ByteRange")
	var from, to, length int
	_, _ = fmt.Sscanf(string(file[at:]), "[0 %d %d %d]", &from, &to, &length)
	return bytes.Replace(file, file[at:at+len(pdftest.Unfitted)], fmt.Appendf(nil, "[0 %07d %07d %07d]", from+1, to-1, length+1), 1)
}

// Each of many cross-reference entries leads to the same object.
func unfolding(entries int) []byte {
	var file, table bytes.Buffer
	file.WriteString("%PDF-1.7\n")
	put := func(kind byte, at int) {
		table.WriteByte(kind)
		_ = binary.Write(&table, binary.BigEndian, uint32(at))
		table.Write([]byte{0, 0})
	}
	put(0, 0)
	for i, object := range []string{
		"<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[4 0 R]>>>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>", "<</FT/Sig/V<</ByteRange" + pdftest.Unfitted + "/Contents<3080>>>>>",
	} {
		put(1, file.Len())
		fmt.Fprintf(&file, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	start := file.Len()
	put(1, start)
	for range entries {
		put(1, 9)
	}
	var packed bytes.Buffer
	z := zlib.NewWriter(&packed)
	_, _ = z.Write(table.Bytes())
	_ = z.Close()
	fmt.Fprintf(&file, "5 0 obj\n<</Type/XRef/W[1 4 2]/Size %d/Root 1 0 R/Length %d/Filter/FlateDecode>>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n",
		entries+6, packed.Len(), packed.Bytes(), start)
	return pdftest.Fitted(file.Bytes())
}

// signedAt is a certified file whose only /ByteRange starts at the given byte.
func signedAt(at int, name string) []byte {
	build := func(padding int) []byte {
		return signable("/Perms<</DocMDP 5 0 R>>", "",
			pdfStream("", strings.Repeat("/", padding)),
			"<</Type/Sig"+name+pdftest.Unfitted+"/Contents<3080>/Reference[<</TransformMethod/DocMDP/TransformParams<</P 3>>>>]>>")
	}
	padding := at
	for range 3 { // the length of the padding is written in front of it
		padding += at - bytes.Index(build(padding), []byte(name))
	}
	return build(padding)
}

// The file is searched in blocks. Missed, the name would leave the file unsigned. Counted twice, what the signature
// allows would not be read.
func TestTheNameIsFoundAcrossBlocks(t *testing.T) {
	for _, name := range []string{"/ByteRange", "/#42#79#74#65#52#61#6E#67#65"} {
		for _, at := range []int{1000, searchBlock - 5, searchBlock - 1, searchBlock, searchBlock + 1, 2*searchBlock - 9, 2 * searchBlock} {
			file := signedAt(at, name)
			require.Equal(t, at, bytes.Index(file, []byte(name)))
			info := WithSignatures(t.Context(), openFixture(t, file), DocInfo{})
			assert.Equal(t, 1, info.Signatures, "%s at %d", name, at)
			assert.Equal(t, 3, info.Certification, "%s at %d", name, at)
		}
	}
	// A file cut off right after the name still counts.
	for _, name := range []string{"/ByteRange", "/#42#79#74#65#52#61#6E#67#65"} {
		for _, at := range []int{9, 10, searchBlock, 2 * searchBlock} {
			data := slices.Concat([]byte("%PDF-1.7\n"), bytes.Repeat([]byte{'/'}, at-9), []byte(name))
			info := WithSignatures(t.Context(), openFixture(t, data), DocInfo{})
			assert.Equal(t, 1, info.Signatures, "%s at %d ends the file", name, at)
		}
	}
	assert.Zero(t, WithSignatures(t.Context(), openFixture(t, pdftest.Text(500)), DocInfo{}).Signatures)
}

func TestASmallFileDoesNotUnfoldInMemory(t *testing.T) {
	file := unfolding(1_000_000)
	src, err := NewSource(bytes.NewReader(file), int64(len(file)), "")
	require.NoError(t, err)
	var before, after goruntime.MemStats
	goruntime.ReadMemStats(&before)
	info := WithSignatures(t.Context(), src, DocInfo{})
	goruntime.ReadMemStats(&after)
	assert.Equal(t, 1, info.Signatures)
	allocated := (after.TotalAlloc - before.TotalAlloc) >> 20
	t.Logf("%d KB, %d MB allocated", len(file)>>10, allocated)
	assert.Less(t, allocated, uint64(200))
}

// endsOnDemand is a request that says when somebody starts to watch for its end.
type endsOnDemand struct {
	context.Context
	once          sync.Once
	watched, done chan struct{}
}

func (c *endsOnDemand) Done() <-chan struct{} {
	c.once.Do(func() { close(c.watched) })
	return c.done
}

func (c *endsOnDemand) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func TestASearchForSignaturesEndsWithItsRequest(t *testing.T) {
	file := signable("", "", "<</ByteRange 1>>")
	src, err := NewSource(bytes.NewReader(file), int64(len(file)), "")
	require.NoError(t, err)
	parsing <- struct{}{} // another file is being read
	defer func() { <-parsing }()
	ctx := &endsOnDemand{Context: t.Context(), watched: make(chan struct{}), done: make(chan struct{})}
	info := make(chan DocInfo, 1)
	go func() { info <- WithSignatures(ctx, src, DocInfo{}) }()
	await.Next(t, ctx.watched, "it to wait for its turn")
	close(ctx.done)
	assert.Equal(t, noChanges, await.Next(t, info, "it to give up").Certification, "a guess that breaks nothing")
}

func TestAShortFileCanNotListMoreThanTheBudget(t *testing.T) {
	pdftest.TooSlowWithRace(t)
	long := strings.Repeat("A", 1<<20)
	many := func(ref string, n int) string { return strings.Repeat(ref+" ", n) }
	page := func(annots string, more ...string) []byte {
		return pdf(append([]string{
			"<</Type/Catalog/Pages 2 0 R/Outlines 5 0 R>>",
			"<</Type/Pages/Count 1/Kids[3 0 R]>>",
			"<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Annots[" + annots + "]>>",
		}, more...)...)
	}
	var titles []string
	for i := range 300 {
		titles = append(titles, fmt.Sprintf("<</Title 4 0 R/Parent 5 0 R/Next %d 0 R/Dest[3 0 R/XYZ 0 %d 0]>>", 7+i, i))
	}
	annots := func(d document) error { _, err := d.Annots(0, never); return err }
	for name, test := range map[string]struct {
		file []byte
		read func(document) error
	}{
		"comments": {page(many("5 0 R", 300), "("+long+")", "<</Subtype/Text/Contents 4 0 R/Rect[0 0 9 9]>>"), annots},
		"quads": {
			page(many("5 0 R", 1000), "["+many("0 9 9 9 0 0 9 0", 2000)+"]", "<</Subtype/Highlight/QuadPoints 4 0 R/Rect[0 0 9 9]>>"), annots,
		},
		"strokes": {
			page(many("6 0 R", 1000), "["+many("5", 20000)+"]", "[4 0 R]", "<</Subtype/Ink/InkList 5 0 R/Rect[0 0 9 9]>>"), annots,
		},
		"addresses": {
			page(many("5 0 R", 300), "<</S/URI/URI("+long+")>>", "<</Subtype/Link/A 4 0 R/Rect[0 0 9 9]>>"),
			func(d document) error { _, err := d.Links(0, never); return err },
		},
		"titles": {
			page("", append([]string{"(" + long + ")", "<</First 6 0 R/Last 6 0 R>>"}, titles...)...),
			func(d document) error { _, err := d.Outline(never); return err },
		},
	} {
		readDoc(t, test.file, "", func(d Doc) error {
			// Not through the guard, which has a time limit.
			assert.Equal(t, CodeTooLarge, CodeOf(test.read(must(d.(guarded).open()))), name)
			return nil
		})
	}
}

func TestReadingStopsWithItsTimeLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, rt, release := fakePool(nil)
		defer release()
		defer p.Close()
		ended := make(chan struct{})
		rt.listing = func(stop func() bool) {
			defer close(ended)
			for range 2 * renderLimit / time.Second {
				if stop() {
					return
				}
				takes(time.Second)
			}
		}
		start := time.Now()
		err := p.With(t.Context(), &Source{}, Interactive, func(d Doc) error {
			_, err := d.Annots(0)
			return err
		})
		assert.Equal(t, CodeTimeout, CodeOf(err))
		<-ended
		assert.LessOrEqual(t, virtualSince(start), renderLimit+time.Second, "the loop was not told to stop")
	})

	// Every loop over what a file lists asks whether to go on.
	stopped := func() bool { return true }
	readDoc(t, pdftest.Annotations(), "", func(d Doc) error {
		_, err := must(d.(guarded).open()).Annots(0, stopped)
		assert.Equal(t, CodeTimeout, CodeOf(err))
		return nil
	})
	readDoc(t, pdftest.Links(), "", func(d Doc) error {
		_, err := must(d.(guarded).open()).Links(0, stopped)
		assert.Equal(t, CodeTimeout, CodeOf(err))
		_, err = must(d.(guarded).open()).Outline(stopped)
		assert.Equal(t, CodeTimeout, CodeOf(err))
		return nil
	})
}

// outlined has one bookmark for each title, in a row. After the last one comes the one at again, if that is not -1.
func outlined(titles []string, again int) []byte {
	objects := []string{
		"<</Type/Catalog/Pages 2 0 R/Outlines 4 0 R>>",
		"<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>",
		"<</First 5 0 R>>",
	}
	for i, title := range titles {
		next := ""
		switch {
		case i < len(titles)-1:
			next = fmt.Sprintf("/Next %d 0 R", 6+i)
		case again >= 0:
			next = fmt.Sprintf("/Next %d 0 R", 5+again)
		}
		objects = append(objects, fmt.Sprintf("<</Title(%s)/Parent 4 0 R%s>>", title, next))
	}
	return pdf(objects...)
}

func TestOutlineLoopsAreCutAndRepeatedTitlesAreNot(t *testing.T) {
	chapters := []string{"Questions", "Answers", "Questions", "Answers", "Appendix"}
	var long []string
	for i := range 200 {
		long = append(long, fmt.Sprint(i))
	}
	start := []string{"Cover", "Preface"}
	for name, test := range map[string]struct {
		titles []string
		again  int
	}{
		"repeated titles":     {chapters, -1},
		"a round of chapters": {slices.Concat(start, chapters), len(start)},
		"a long round":        {slices.Concat(start, long), len(start)},
		"a round of two":      {slices.Concat(start, []string{"a", "b"}), len(start)},
	} {
		readDoc(t, outlined(test.titles, test.again), "", func(d Doc) error {
			items, err := d.Outline()
			require.NoError(t, err)
			var got []string
			for _, item := range items {
				got = append(got, item.Title)
			}
			assert.Equal(t, test.titles, got, name)
			return nil
		})
	}
}

func TestDates(t *testing.T) {
	dates := [][2]string{
		{"D:20260203040506Z", "2026-02-03T04:05:06Z"},
		{"D:20260203040506+02'00'", "2026-02-03T02:05:06Z"},
		{"D:20260203040506-0530", "2026-02-03T09:35:06Z"},
		{"D:2026", "2026-01-01T00:00:00Z"},
		{"20260203", "2026-02-03T00:00:00Z"},
		{"D:20261399", "0001-01-01T00:00:00Z"},
		{"D:99991231235959-01'00'", "0001-01-01T00:00:00Z"},
		{"D:00010101000000+01'00'", "0001-01-01T00:00:00Z"},
		{"yesterday", "0001-01-01T00:00:00Z"},
		{"", "0001-01-01T00:00:00Z"},
	}
	refs, objects := "", []string{}
	for i, date := range dates {
		refs += fmt.Sprintf("%d 0 R ", 4+i)
		objects = append(objects, fmt.Sprintf("<</Subtype/Text/M(%s)/Rect[0 0 9 9]>>", date[0]))
	}
	readDoc(t, signable("", "/Annots["+refs+"]", objects...), "", func(d Doc) error {
		annots, err := d.Annots(0)
		require.NoError(t, err)
		require.Len(t, annots, len(dates))
		for i, date := range dates {
			assert.Equal(t, date[1], annots[i].Modified.UTC().Format(time.RFC3339), date[0])
		}
		return nil
	})
}

func must(d document, err error) document {
	if err != nil {
		panic(err)
	}
	return d
}
