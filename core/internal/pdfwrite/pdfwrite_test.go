package pdfwrite

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/typeset"
)

var now = time.Date(2026, 4, 5, 6, 7, 8, 0, time.UTC)

func section(data []byte) *io.SectionReader {
	return io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data)))
}

func samples() []doc.Annot {
	common := func(a doc.Annot) doc.Annot {
		a.NM, a.Author, a.Created, a.Modified = doc.NamePrefix+string(a.Kind), "Zoë", now, now
		return a
	}
	return []doc.Annot{
		common(doc.Annot{Kind: doc.Highlight, Color: "#ffd54a", Text: "Größe (1)\n2", Quads: [][8]float64{{60, 520, 200, 520, 60, 500, 200, 500}}, Rect: [4]float64{60, 500, 200, 520}}),
		common(doc.Annot{Kind: doc.Note, Color: "#4c8dff", Text: "a \\ b", Rect: [4]float64{300, 500, 320, 520}}),
		common(doc.Annot{Kind: doc.Ink, Color: "#0b1223", Width: 2.5, Strokes: [][]float64{{60, 400, 100.12345, 420, 140, 400}}, Rect: [4]float64{58, 398, 142, 422}}),
		common(doc.Annot{Kind: doc.TextBox, Color: "#e5484d", FontSize: 14, Text: "Ärger für 5 €", Rect: [4]float64{60, 300, 260, 320}}),
	}
}

func pagesOf(count int, first Page) []Page {
	pages := []Page{first}
	for len(pages) < count {
		pages = append(pages, Page{Page: &doc.Page{}})
	}
	return pages
}

func appended(t *testing.T, data []byte, password string, changes Changes) []byte {
	t.Helper()
	changes.Encrypted = password != ""
	out, _, err := Append(t.Context(), section(data), password, changes)
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(out, data), "the file's own bytes stay")
	return out
}

// opened reads a file with pdfcpu alone, the way another app would.
func opened(t *testing.T, data []byte, password string) (*model.Context, error) {
	t.Helper()
	ctx, err := pdfcpu.Read(t.Context(), bytes.NewReader(data), settings(t, model.LISTINFO, password))
	if err != nil {
		return nil, err
	}
	return ctx, ctx.EnsurePageCount()
}

func parsed(t *testing.T, data []byte, password string) *model.Context {
	t.Helper()
	f, err := opened(t, data, password)
	require.NoError(t, err)
	return f
}

func settings(t *testing.T, cmd model.CommandMode, password string) *model.Configuration {
	t.Helper()
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	require.NoError(t, err)
	conf.Cmd, conf.UserPW, conf.OwnerPW = cmd, password, password
	return conf
}

func pageRef(t *testing.T, f *model.Context, page int) types.IndirectRef {
	t.Helper()
	ref, err := f.PageDictIndRef(t.Context(), page+1)
	require.NoError(t, err)
	return *ref
}

func annotList(t *testing.T, f *model.Context, page int) types.Array {
	t.Helper()
	d, err := f.DereferenceDict(pageRef(t, f, page))
	require.NoError(t, err)
	list, err := f.DereferenceArray(d["Annots"])
	require.NoError(t, err)
	return list
}

func annotDicts(t *testing.T, f *model.Context, page int) []types.Dict {
	t.Helper()
	list := annotList(t, f, page)
	dicts := make([]types.Dict, len(list))
	for i, o := range list {
		var err error
		dicts[i], err = f.DereferenceDict(o)
		require.NoError(t, err)
	}
	return dicts
}

func value(t *testing.T, f *model.Context, o types.Object) string {
	t.Helper()
	s, err := f.DereferenceText(o)
	require.NoError(t, err)
	return s
}

func repacked(t *testing.T, data []byte) []byte {
	t.Helper()
	conf := settings(t, model.OPTIMIZE, "")
	var out bytes.Buffer
	require.NoError(t, api.Optimize(context.Background(), bytes.NewReader(data), &out, conf, nil))
	require.NotContains(t, out.String(), "\nxref\n")
	return out.Bytes()
}

func poppler(t *testing.T, name string, data []byte, args ...string) string {
	t.Helper()
	name = pdftest.Program(t, name)
	path := filepath.Join(t.TempDir(), "file.pdf")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, append(args, path)...).CombinedOutput()
	require.NoError(t, err, string(out))
	return string(out)
}

func blending(t *testing.T, f *model.Context, annot types.Dict) types.Dict {
	t.Helper()
	looks, err := f.DereferenceDict(annot["AP"])
	require.NoError(t, err)
	look, _, err := f.DereferenceStreamDict(looks["N"])
	require.NoError(t, err)
	found := look.Dict
	for _, key := range []string{"Resources", "ExtGState", "Multiply"} {
		found, err = f.DereferenceDict(found[key])
		require.NoError(t, err)
	}
	return found
}

func TestNewAnnotationsAreAddedBehindTheFile(t *testing.T) {
	plain := pdftest.Annotations()
	version2 := bytes.Replace(plain, []byte("%PDF-1.7"), []byte("%PDF-2.0"), 1)
	for name, data := range map[string][]byte{
		"table":                             plain,
		"no line end":                       bytes.TrimRight(plain, "\n"),
		"stream":                            repacked(t, plain),
		"2.0, others without an appearance": version2,
	} {
		t.Run(name, func(t *testing.T) {
			before := parsed(t, data, "")
			out := appended(t, data, "", Changes{Pages: pagesOf(2, Page{Page: &doc.Page{Added: samples()}})})
			f := parsed(t, out, "")
			dicts := annotDicts(t, f, 0)
			require.Len(t, dicts, 10)
			for i, d := range annotDicts(t, before, 0) {
				assert.Equal(t, d, dicts[i])
			}
			for i, a := range samples() {
				d := dicts[6+i]
				assert.Equal(t, a.Text, value(t, f, d["Contents"]))
				assert.Equal(t, "Zoë", value(t, f, d["T"]))
				assert.Equal(t, a.NM, value(t, f, d["NM"]))
				assert.NotNil(t, d["AP"])
				assert.Equal(t, pageRef(t, f, 0), d["P"])
			}
			assert.Equal(t, types.StringLiteral("0.89804 0.28236 0.30197 rg /Helv 14 Tf"), dicts[9]["DA"])
			assert.Equal(t, types.Dict{"Type": types.Name("ExtGState"), "BM": types.Name("Multiply"), "ca": types.Float(0.6)}, blending(t, f, dicts[6]))
			info := poppler(t, "pdfinfo", out)
			assert.Contains(t, info, "Pages:           2")
			assert.NotContains(t, info, "Error")
		})
	}
}

func TestEmojiOfTextBoxesAreSavedAsPicturesAndStoredOnce(t *testing.T) {
	const emoji = "\U0001f600"
	if laidOut, err := typeset.Layout(emoji, 20, 100); err != nil || len(laidOut.Pictures) != 1 {
		pdftest.Missing(t, "a color emoji font")
	}
	box := doc.Annot{Kind: doc.TextBox, Color: "#000000", FontSize: 20, Text: emoji, Rect: [4]float64{60, 300, 260, 330}}
	out := appended(t, pdftest.Text(1), "", Changes{Pages: []Page{{Page: &doc.Page{Added: []doc.Annot{box, box}}}}})
	var spaces []string
	for _, entry := range parsed(t, out, "").Table {
		if entry == nil {
			continue
		}
		if stream, ok := entry.Object.(types.StreamDict); ok && stream.Subtype() != nil && *stream.Subtype() == "Image" {
			spaces = append(spaces, *stream.NameEntry("ColorSpace"))
		}
	}
	assert.ElementsMatch(t, []string{"DeviceRGB", "DeviceGray"}, spaces, "the picture and its transparency, once")
	assert.NotContains(t, poppler(t, "pdftoppm", out, "-png", "-r", "20"), "Error")
}

func TestChangingAndDeletingAnnotationsKeepsWhatDoesNotChange(t *testing.T) {
	data := pdftest.Annotations()
	marked := bytes.Replace(data, []byte("/Contents(Check this line)"), []byte("/Contents(Check this line)/RC(rich)/X_Private(keep)"), 1)
	data = repacked(t, marked)
	original := doc.Annot{
		Kind: doc.Highlight, Rect: [4]float64{58, 696, 310, 714}, Color: "#ffd833", Text: "Check this line",
		Quads: [][8]float64{{58, 714, 310, 714, 58, 696, 310, 696}},
	}
	originals := make([]doc.FileAnnot, 6)
	originals[0].Annot = original
	reworded, recolored := original, original
	reworded.Text, reworded.Modified = "", now
	recolored.Color, recolored.Modified = "#112233", now
	change := func(a doc.Annot, look bool) types.Dict {
		page := Page{Page: &doc.Page{Changed: []doc.Override{{Index: 0, Annot: a, Look: look}}}, Originals: originals}
		dicts := annotDicts(t, parsed(t, appended(t, data, "", Changes{Pages: pagesOf(2, page)}), ""), 0)
		require.Len(t, dicts, 6)
		if look {
			return dicts[5]
		}
		return dicts[0]
	}

	before := annotDicts(t, parsed(t, data, ""), 0)[0]
	d := change(reworded, false)
	assert.Equal(t, types.StringLiteral(""), d["Contents"])
	assert.NotContains(t, d, "RC")
	assert.NotContains(t, d, "AP")
	for _, key := range []string{"C", "QuadPoints", "Rect", "T", "NM", "CreationDate", "P", "X_Private"} {
		assert.Equal(t, before[key], d[key], key)
	}
	d = change(recolored, true)
	assert.Contains(t, d, "AP")
	assert.NotEqual(t, before["C"], d["C"])
	for _, key := range []string{"Contents", "RC", "QuadPoints", "T", "NM", "CreationDate", "P", "X_Private"} {
		assert.Equal(t, before[key], d[key], key)
	}

	all := annotDicts(t, parsed(t, data, ""), 0)
	out := appended(t, data, "", Changes{Pages: pagesOf(2, Page{Page: &doc.Page{Deleted: []int{0, 5}}})})
	assert.Equal(t, all[1:5], annotDicts(t, parsed(t, out, ""), 0), "the ones that are not deleted")
}

func TestAChangedLookGoesToTheTopAndKeepsWhatRefersToIt(t *testing.T) {
	data := pdftest.Annotations()
	highlight := doc.Annot{Kind: doc.Highlight, Color: "#112233", Quads: [][8]float64{{58, 714, 310, 714, 58, 696, 310, 696}}}
	note := doc.Annot{Kind: doc.Note, Color: "#112233", Text: "new", Rect: [4]float64{300, 600, 320, 620}}
	square := doc.Annot{Kind: doc.Other, Text: "only the comment"}
	page := Page{Originals: make([]doc.FileAnnot, 6), Page: &doc.Page{
		Changed: []doc.Override{{Index: 0, Annot: highlight, Look: true}, {Index: 1, Annot: note, Look: true}, {Index: 4, Annot: square}},
		Deleted: []int{3}, Added: samples()[:1],
	}}
	f := parsed(t, appended(t, data, "", Changes{Pages: pagesOf(2, page)}), "")
	list := annotList(t, f, 0)
	var names []string
	for _, d := range annotDicts(t, f, 0) {
		name := string(d["Subtype"].(types.Name))
		if d["NM"] != nil {
			name = value(t, f, d["NM"])
		}
		names = append(names, name)
	}
	require.Equal(t, []string{"Popup", "square-1", "reply-1", "highlight-1", "note-1", samples()[0].NM}, names)
	dicts := annotDicts(t, f, 0)
	assert.Equal(t, list[3], dicts[2]["IRT"])
	assert.Equal(t, list[4], dicts[0]["Parent"])
	assert.Equal(t, list[0], dicts[4]["Popup"])
}

func TestAHighlightKeepsItsColorHoweverOftenItIsSaved(t *testing.T) {
	colors := []string{"#ffd54a", "#7bd88f", "#e5484d", "#4c8dff", "#ff9f43", "#ff7eb6"}
	pdfium := engine.New(pdftest.CompileCache(t.TempDir()))
	t.Cleanup(func() { assert.NoError(t, pdfium.Close()) })
	page := Page{Page: &doc.Page{}}
	for i, color := range colors {
		y := float64(100 + 40*i)
		page.Added = append(page.Added, doc.Annot{Kind: doc.Highlight, Color: color, Quads: [][8]float64{{60, y + 20, 200, y + 20, 60, y, 200, y}}})
	}
	data := pdftest.Text(1)
	for round := range 3 {
		data = appended(t, data, "", Changes{Pages: []Page{page}})
		src, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), "")
		require.NoError(t, err)
		var annots []engine.RawAnnot
		require.NoError(t, pdfium.With(t.Context(), src, engine.Interactive, func(d engine.Doc) error {
			annots, err = d.Annots(0)
			return err
		}))
		require.Len(t, annots, len(colors))
		page = Page{Page: &doc.Page{}}
		for i, raw := range annots {
			assert.Equal(t, colors[i], raw.Color, "round %d", round+1)
			annot := doc.Annot{Kind: doc.Highlight, Color: raw.Color, Quads: raw.Quads}
			page.Originals = append(page.Originals, doc.FileAnnot{Annot: annot})
			page.Changed = append(page.Changed, doc.Override{Index: i, Annot: annot, Look: true})
		}
	}
}

func TestAFileThatCanNotBeAddedToIsRefused(t *testing.T) {
	added := Page{Page: &doc.Page{Added: samples()}}
	for name, test := range map[string]struct {
		data      []byte
		pages     int
		encrypted bool // as another reader found it
		want      string
	}{
		"cut off":                               {pdftest.CutOff(), 3, false, ""},
		"wrong table":                           {pdftest.BadXref(), 3, false, ""},
		"junk before the file":                  {append([]byte("junk\n"), pdftest.Text(3)...), 3, false, ""},
		"encrypted, but it looks like it isn't": {pdftest.Annotations(), 2, true, "encrypted"},
	} {
		_, _, err := Append(t.Context(), section(test.data), "", Changes{Pages: pagesOf(test.pages, added), Encrypted: test.encrypted})
		assert.ErrorContains(t, err, test.want, name)
	}

	box := doc.Annot{Kind: doc.TextBox, FontSize: 12, Text: "\U0010fffd", Rect: [4]float64{60, 300, 260, 320}}
	_, _, err := Append(t.Context(), section(pdftest.Text(1)), "", Changes{Pages: []Page{{Page: &doc.Page{Added: []doc.Annot{box}}}}})
	assert.ErrorIs(t, err, ErrDraw, "what can't be drawn is not the file's fault")
}

// withXMP is a one page file with this description, a title and an author.
func withXMP(packet string) []byte {
	return written("/Info 5 0 R", "<</Type/Catalog/Pages 2 0 R/Metadata 4 0 R>>", onePage, page,
		fmt.Sprintf("<</Type/Metadata/Subtype/XML/Length %d>>\nstream\n%s\nendstream", len(packet), packet),
		"<</Title(Test document)/Author(Test Author)/Producer(pdftest)>>")
}

const packetStart = `<?xpacket begin="` + "\ufeff" + `" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">`
const packetEnd = `</rdf:RDF></x:xmpmeta>` + "\n    \n" + `<?xpacket end="w"?>`

// packetOf is the XMP of a file.
func packetOf(t *testing.T, data []byte) string {
	t.Helper()
	f := parsed(t, data, "")
	catalog, err := f.Catalog()
	require.NoError(t, err)
	stream, _, err := f.DereferenceStreamDict(catalog["Metadata"])
	require.NoError(t, err)
	require.NoError(t, stream.DecodeWithLimit(maxXMP))
	return string(stream.Content)
}

// saved adds changed properties to a file and returns the result.
func saved(t *testing.T, data []byte, info Info) []byte {
	t.Helper()
	return appended(t, data, "", Changes{Pages: pagesOf(1, Page{Page: &doc.Page{}}), Info: info})
}

func TestEditedPropertiesAreInTheInformationAndInXMP(t *testing.T) {
	kept := `<pdfaid:part>2</pdfaid:part><dc:format>application/pdf</dc:format>`
	for name, test := range map[string]struct{ packet, kept string }{
		"elements": {
			`<rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/" xmlns:xmp="http://ns.adobe.com/xap/1.0/"><dc:title><rdf:Alt><rdf:li xml:lang="x-default">Old</rdf:li><rdf:li xml:lang="de">Alt</rdf:li></rdf:Alt></dc:title><xmp:ModifyDate>2001-01-01T00:00:00Z</xmp:ModifyDate>` + kept + `</rdf:Description>`,
			kept,
		},
		"attributes": {
			`<rdf:Description rdf:about="uuid:1" xmlns:pdf="http://ns.adobe.com/pdf/1.3/" xmlns:xmp="http://ns.adobe.com/xap/1.0/" pdf:Keywords="old, words" pdf:Producer="P" xmp:ModifyDate='2001-01-01T00:00:00Z' xmp:MetadataDate="2001-01-01T00:00:00Z"/>`,
			`pdf:Producer="P"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			data := withXMP(packetStart + test.packet + packetEnd)
			info := Info{
				Old:      doc.Meta{Title: "Test document", Author: "Test Author"},
				New:      doc.Meta{Title: "Über <a> & \"b\"", Keywords: "one, two"},
				Modified: now,
			}
			out := saved(t, data, info)
			f := parsed(t, out, "")
			d, err := f.DereferenceDict(*f.Info)
			require.NoError(t, err)
			assert.Equal(t, info.New.Title, value(t, f, d["Title"]))
			assert.Equal(t, info.New.Keywords, value(t, f, d["Keywords"]))
			assert.NotContains(t, d, "Author")
			assert.Equal(t, "pdftest", value(t, f, d["Producer"]))
			assert.Contains(t, string(d["ModDate"].(types.StringLiteral)), "D:20260405060708")

			packet := packetOf(t, out)
			assert.True(t, strings.HasPrefix(packet, packetStart))
			assert.True(t, strings.HasSuffix(packet, packetEnd))
			assert.Contains(t, packet, test.kept)
			assert.Contains(t, packet, "Über &lt;a&gt; &amp;")
			assert.Contains(t, packet, ">one, two</pdf:Keywords>")
			assert.NotContains(t, packet, "2001-01-01")
			assert.NotRegexp(t, regexp.MustCompile("Old|Alt</rdf:li>|old, words"), packet)
			assert.Equal(t, 1, strings.Count(packet, ">2026-04-05T06:07:08Z</xmp:ModifyDate>"))

			shown := poppler(t, "pdfinfo", out)
			assert.Contains(t, shown, "Über <a> & \"b\"")
			assert.Contains(t, poppler(t, "pdfinfo", out, "-meta"), "one, two")

			again := packetOf(t, saved(t, out, Info{Old: info.New, New: doc.Meta{Title: "Third"}, Modified: now}))
			assert.LessOrEqual(t, strings.Count(again, "<rdf:Description"), 2)
			assert.NotContains(t, again, "Über")
		})
	}
}

func TestOnlyTheFilesOwnPropertiesAreEdited(t *testing.T) {
	nested := `<xmpMM:DerivedFrom xmlns:xmpMM="http://ns.adobe.com/xap/1.0/mm/"><rdf:Description><dc:title>The original</dc:title></rdf:Description></xmpMM:DerivedFrom>`
	packet := packetStart + `<rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/">` + nested +
		`<dc:title><rdf:Description><dc:title>Old</dc:title></rdf:Description></dc:title></rdf:Description>` + packetEnd
	edited := packetOf(t, saved(t, withXMP(packet), Info{Old: doc.Meta{Title: "Old"}, New: doc.Meta{Title: "New"}}))
	assert.Contains(t, edited, nested, "properties of what a property describes")
	assert.NotContains(t, edited, "Old")
	assert.Contains(t, edited, ">New</rdf:li>")

	packet = packetStart + `<rdf:Description xmlns:xmp="` + nsXMP + `" xmlns:n="urn:n" n:text=" xmp:ModifyDate='1' > " xmp:ModifyDate = '2'/>` + packetEnd
	edited = packetOf(t, saved(t, withXMP(packet), Info{Modified: now}))
	assert.Contains(t, edited, `n:text=" xmp:ModifyDate='1' > "/>`, "what looks like a property inside of a value")

	for _, packet := range []string{"", "no XML", packetStart, packetStart[:40], `<rdf:RDF xmlns:rdf="` + nsRDF + `"/>`} {
		out := saved(t, withXMP(packet), Info{New: doc.Meta{Title: "x"}})
		assert.Equal(t, packet, packetOf(t, out), "XMP that can't be read is left alone")
		assert.Regexp(t, `Title: +x`, poppler(t, "pdfinfo", out))
	}
}

func TestAnInformationDictionaryInTheTrailerIsNotLost(t *testing.T) {
	data := pdftest.Text(1)
	data = regexp.MustCompile(`/Info \d+ 0 R`).ReplaceAll(data, []byte(`/Info<</Title(Direct)/Creator(App)>>`))
	out := appended(t, data, "", Changes{
		Pages: pagesOf(1, Page{Page: &doc.Page{Added: samples()}}),
		Info:  Info{Old: doc.Meta{Title: "Direct"}, New: doc.Meta{Title: "Direct"}, Creator: "App"},
	})
	shown := poppler(t, "pdfinfo", out)
	assert.Regexp(t, `Title: +Direct`, shown)
	assert.Regexp(t, `Creator: +App`, shown)
}

func TestAPasswordStaysAndCanBePutOn(t *testing.T) {
	data := pdftest.Password()
	changes := Changes{
		Pages: pagesOf(3, Page{Page: &doc.Page{Added: samples()}}),
		Info:  Info{Old: doc.Meta{Title: "Test document"}, New: doc.Meta{Title: "Neu ü"}, Modified: now},
	}
	for _, password := range []string{pdftest.UserPassword, pdftest.OwnerPassword} {
		out := appended(t, data, password, changes)
		for _, opens := range []string{pdftest.UserPassword, pdftest.OwnerPassword} {
			f := parsed(t, out, opens)
			assert.Equal(t, samples()[0].Text, value(t, f, annotDicts(t, f, 0)[0]["Contents"]))
		}
		assert.NotContains(t, string(out[len(data):]), "feff005a006f00eb")
		assert.Regexp(t, `Title: +Neu ü`, poppler(t, "pdfinfo", out, "-upw", pdftest.UserPassword))
	}

	locked, err := Encrypt(t.Context(), pdftest.Annotations(), "geheim ü")
	require.NoError(t, err)
	_, err = opened(t, locked, "")
	assert.Error(t, err)
	f := parsed(t, locked, "geheim ü")
	assert.Len(t, annotDicts(t, f, 0), 6)
	shown := poppler(t, "pdfinfo", locked, "-upw", "geheim ü")
	assert.Contains(t, shown, "print:yes copy:yes change:yes addNotes:yes algorithm:AES-256")
	assert.Regexp(t, `Producer: +pdftest`, shown)
}
