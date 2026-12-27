package pdfwrite

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/enginetest"
)

var compiled string

func TestMain(m *testing.M) {
	own, _ := os.MkdirTemp("", "dpdf-write")
	compiled = pdftest.CompileCache(own)
	engine.Unhurried()
	parseLimit = time.Hour
	engine.MaxPicture = 1_200_000 // just enough for a page
	code := m.Run()
	os.RemoveAll(own)
	os.Exit(code)
}

type redacted struct {
	t        *testing.T
	engine   engine.Engine
	original *engine.Source
	password string
	areas    [][4]float64
	traced   []Traced // of the result
	prepared *io.SectionReader
	made     []byte // before it was cleaned
	result   []byte
	wrote    Wrote // when it was cleaned last
}

func opening(t *testing.T, data []byte, password string) *engine.Source {
	t.Helper()
	src, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), password)
	require.NoError(t, err)
	return src
}

// redact takes the way of a save: the picture, the changed file, and that written anew by PDFium.
func redact(t *testing.T, data []byte, password string, areas [][4]float64, annots []int) *redacted {
	t.Helper()
	r := &redacted{t: t, engine: enginetest.Start(t, compiled), original: opening(t, data, password), password: password, areas: areas}
	picture, err := engine.Raster(t.Context(), r.engine, r.original, 0, areas)
	require.NoError(t, err)
	redaction := Redaction{Picture: &picture, Annots: annots}
	r.prepared, _, err = Prepare(t.Context(), r.original.Reader(), password, Preparation{
		Encrypted: password != "", TakeMetadata: password != "", Redactions: map[int]Redaction{0: redaction},
	})
	require.NoError(t, err)
	require.NotNil(t, r.prepared)
	src, err := engine.NewSource(r.prepared, r.prepared.Size(), password)
	require.NoError(t, err)
	r.made = r.writtenAnew(src)
	r.result = r.cleaned(r.made)
	pages := 0
	require.NoError(t, r.engine.With(t.Context(), src, engine.Interactive, func(d engine.Doc) error {
		boxes, err := d.Pages()
		pages = len(boxes)
		return err
	}))
	for page := range pages {
		r.traced = append(r.traced, Traced{Index: page})
	}
	r.traced[0].Redaction = &redaction
	return r
}

func (r *redacted) cleaned(made []byte) []byte {
	r.t.Helper()
	cleaned, err := Clean(r.t.Context(), section(made), r.password, r.password != "")
	require.NoError(r.t, err)
	r.wrote = cleaned.Wrote
	src, err := engine.NewSource(cleaned.File, cleaned.File.Size(), r.password)
	require.NoError(r.t, err)
	return r.writtenAnew(src)
}

func (r *redacted) writtenAnew(src *engine.Source) []byte {
	r.t.Helper()
	plan := engine.Assembly{Base: src}
	require.NoError(r.t, r.engine.With(r.t.Context(), src, engine.Interactive, func(d engine.Doc) error {
		boxes, err := d.Pages()
		for page := range boxes {
			plan.Pages = append(plan.Pages, engine.AssemblyPage{Source: src, Index: page})
		}
		return err
	}))
	var out bytes.Buffer
	require.NoError(r.t, r.engine.Assemble(r.t.Context(), plan, &out))
	return out.Bytes()
}

func (r *redacted) leftovers(result []byte) error {
	return Leftovers(r.t.Context(), []Original{{File: r.original.Reader(), Password: r.password}}, section(r.made), section(result), r.wrote, r.password, r.traced)
}

func (r *redacted) text(data []byte, page int) string {
	r.t.Helper()
	var text engine.PageText
	require.NoError(r.t, r.engine.With(r.t.Context(), opening(r.t, data, r.password), engine.Interactive, func(d engine.Doc) (err error) {
		text, err = d.Text(page)
		return err
	}))
	return string(text.Runes)
}

func pdfStreamOf(entries, content string) string {
	return fmt.Sprintf("<<%s/Length %d>>\nstream\n%s\nendstream", entries, len(content), content)
}

func pdfOf(objects ...string) []byte {
	var out, table bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	for i, object := range objects {
		fmt.Fprintf(&table, "%010d 00000 n \n", out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n%strailer\n<</Size %[1]d/Root 1 0 R>>\nstartxref\n%[3]d\n%%%%EOF\n", len(objects)+1, table.String(), start)
	return out.Bytes()
}

// mentions looks for a word in everything a file holds: its bytes, unpacked streams, names and strings, in every encoding.
func mentions(t *testing.T, data []byte, password, word string) (places []string) {
	t.Helper()
	var wide []byte
	for _, unit := range utf16.Encode([]rune(word)) {
		wide = append(wide, byte(unit>>8), byte(unit))
	}
	var forms [][]byte
	for _, form := range [][]byte{[]byte(word), wide} {
		digits := hex.EncodeToString(form)
		forms = append(forms, form, []byte(digits), []byte(strings.ToUpper(digits)))
	}
	look := func(place string, found []byte) {
		if slices.ContainsFunc(forms, func(form []byte) bool { return bytes.Contains(found, form) }) {
			places = append(places, place)
		}
	}
	look("bytes", data)
	f, err := read(t.Context(), section(data), password, model.LISTINFO)
	require.NoError(t, err)
	var walk func(place string, o types.Object)
	walk = func(place string, o types.Object) {
		switch o := o.(type) {
		case types.StreamDict:
			look(place, o.Raw)
			if o.DecodeWithLimit(unpackedStream) == nil {
				look(place, o.Content)
			}
			walk(place, o.Dict)
		case types.Dict:
			for key, value := range o {
				look(place, []byte(key))
				walk(place+"/"+key, value)
			}
		case types.Array:
			for _, entry := range o {
				walk(place, entry)
			}
		case types.StringLiteral, types.HexLiteral:
			raw, ok := unescaped(o)
			require.True(t, ok)
			look(place, []byte(raw))
		case types.Name:
			look(place, []byte(o))
		}
	}
	for number := range f.Table {
		o, err := f.Dereference(*types.NewIndirectRef(number, 0))
		require.NoError(t, err)
		walk(fmt.Sprint(number), o)
	}
	return places
}

func TestNothingOfARedactedPageIsLeftInTheFile(t *testing.T) {
	encrypted, err := Encrypt(t.Context(), pdftest.Secrets(""), pdftest.UserPassword)
	require.NoError(t, err)
	for name, test := range map[string]struct {
		data     []byte
		password string
	}{
		"plain":              {pdftest.Secrets(""), ""},
		"turned":             {pdftest.Secrets("/Rotate 90"), ""},
		"turned and cropped": {pdftest.Secrets("/CropBox[20 30 590 840]/Rotate 270"), ""},
		"protected":          {encrypted, pdftest.UserPassword},
	} {
		t.Run(name, func(t *testing.T) {
			require.NotEmpty(t, mentions(t, test.data, test.password, pdftest.SecretWord))
			r := redact(t, test.data, test.password, [][4]float64{pdftest.SecretArea}, pdftest.SecretAnnots)
			for _, part := range []string{pdftest.SecretWord, pdftest.SecretWord[:6], pdftest.SecretWord[6:]} {
				assert.Empty(t, mentions(t, r.result, test.password, part), part)
			}
			assert.NoError(t, r.leftovers(r.result))
			assert.NoError(t, engine.CheckRedaction(t.Context(), r.engine, r.original, 0, opening(t, r.result, r.password), 0, r.areas))

			assert.ElementsMatch(t, []string{"This line stays readable.", "So does the next one.", pdftest.SharedWord},
				strings.Split(strings.TrimRight(r.text(r.result, 0), "\r\n"), "\r\n"))
			assert.Equal(t, r.text(test.data, 1), r.text(r.result, 1), "the other page has its text")
			assert.NoError(t, engine.CheckRedaction(t.Context(), r.engine, r.original, 1, opening(t, r.result, r.password), 1, [][4]float64{{0, 0, 0.1, 0.1}}),
				"and its look")
			require.NoError(t, r.engine.With(t.Context(), opening(t, r.result, r.password), engine.Interactive, func(d engine.Doc) error {
				links, err := d.Links(0)
				require.Len(t, links, 1)
				assert.Equal(t, 1, links[0].Dest.Page)
				return err
			}))
		})
	}
}

var corner = [][4]float64{{0, 0, 5, 5}}

func readByPoppler(t *testing.T, data []byte) string {
	t.Helper()
	name := pdftest.Program(t, "pdftotext")
	path := filepath.Join(t.TempDir(), "file.pdf")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	out, err := exec.CommandContext(t.Context(), name, "-enc", "UTF-8", path, "-").Output()
	require.NoError(t, err)
	// How many empty lines it puts between two depends on a hair.
	return regexp.MustCompile(`\n+`).ReplaceAllString(string(out), "\n")
}

func TestTheRestOfARedactedPageIsReadAsBefore(t *testing.T) {
	for name, data := range map[string][]byte{"book": pdftest.Text(1), "difficult": pdftest.Readable()} {
		t.Run(name, func(t *testing.T) {
			r := redact(t, data, "", corner, nil)
			assert.Equal(t, r.text(data, 0), r.text(r.result, 0))
			assert.NoError(t, r.leftovers(r.result))
			read := readByPoppler(t, r.result)
			if name == "book" {
				assert.Equal(t, readByPoppler(t, data), read)
				return
			}
			for _, line := range []string{"Heading", "Words apart", "office", "漢漢", "E = mc2 bold", "upwards text"} {
				assert.Contains(t, read, line)
			}
		})
	}
}

func TestOnlyLettersOutsideOfAnAreaAreLeftOfAWord(t *testing.T) {
	data := pdftest.Text(1)
	// Line 10 starts with "Here is a phrase that", and the area over "ph" just touches the "r".
	const line, left = 736 - 10*14.2, 56
	r := redact(t, data, "", [][4]float64{{left + 47, line, left + 60.6, line + 7}}, nil)
	before, after := strings.Split(r.text(data, 0), "\r\n"), strings.Split(r.text(r.result, 0), "\r\n")
	at := slices.IndexFunc(before, func(line string) bool { return strings.HasPrefix(line, "Here is a phrase that") })
	require.Positive(t, at)
	before[at] = strings.Replace(before[at], "phrase", "ase", 1)
	assert.Equal(t, before, after)
	assert.Contains(t, readByPoppler(t, r.result), "Here is a ase that runs over\n")
}

func TestATextThatStandsForPiecesInAnAreaIsLeftOut(t *testing.T) {
	second := [][4]float64{{290, 690, 400, 720}} // only the other piece
	r := redact(t, pdftest.Replaced(), "", second, nil)
	require.Contains(t, r.text(pdftest.Replaced(), 0), pdftest.SecretWord+" Smith")
	assert.Equal(t, "Between\r\nKept words", r.text(r.result, 0))
	assert.Empty(t, mentions(t, r.result, "", pdftest.SecretWord))
	assert.NoError(t, r.leftovers(r.result))
}

func TestAPhotoBecomesAJPEGThatIsBlackInTheAreas(t *testing.T) {
	r := redact(t, pdftest.PhotoPage(), "", [][4]float64{{100, 100, 171, 163}}, nil)
	picture := r.traced[0].Redaction.Picture
	assert.True(t, picture.JPEG)
	assert.Empty(t, picture.Text)
	assert.NoError(t, r.leftovers(r.result))
	assert.NoError(t, engine.CheckRedaction(t.Context(), r.engine, r.original, 0, opening(t, r.result, ""), 0, r.areas))
}

// restorer puts something of the original back into the result.
type restorer struct {
	t      *testing.T
	now    *writer
	before *file
	known  map[int]types.IndirectRef // what is there already, pages first
}

func (r *restorer) dict(f *file, o types.Object) types.Dict {
	r.t.Helper()
	d, err := f.DereferenceDict(o)
	require.NoError(r.t, err)
	require.NotNil(r.t, d)
	return d
}

func (r *restorer) catalogs() (now, before types.Dict) {
	return r.dict(r.now.file, *r.now.Root), r.dict(r.before, *r.before.Root)
}

func (r *restorer) page(page int) types.Dict {
	r.now.rewrite(r.now.pages[page])
	return r.dict(r.now.file, r.now.pages[page])
}

func (r *restorer) original() types.Dict { return r.dict(r.before, r.before.pages[0]) }

// copied brings an object along with all it refers to.
func (r *restorer) copied(o types.Object) types.Object {
	switch o := o.(type) {
	case types.IndirectRef:
		number := o.ObjectNumber.Value()
		if ref, ok := r.known[number]; ok {
			return ref
		}
		found, err := r.before.Dereference(o)
		require.NoError(r.t, err)
		ref, err := r.now.add(types.Dict{})
		require.NoError(r.t, err)
		r.known[number] = ref
		r.now.Table[ref.ObjectNumber.Value()].Object = r.copied(found)
		return ref
	case types.Dict:
		d := types.Dict{}
		for key, value := range o {
			d[key] = r.copied(value)
		}
		return d
	case types.Array:
		list := make(types.Array, len(o))
		for i, value := range o {
			list[i] = r.copied(value)
		}
		return list
	case types.StreamDict:
		o.Dict = r.copied(o.Dict).(types.Dict)
		return o
	}
	return o
}

func (r *redacted) changed(put func(r *restorer)) []byte {
	r.t.Helper()
	tail, err := alone(r.t.Context(), func(ctx context.Context) (*io.SectionReader, error) {
		before, err := read(ctx, r.original.Reader(), r.password, model.LISTINFO)
		require.NoError(r.t, err)
		now, err := open(ctx, section(r.result), r.password, r.password != "")
		require.NoError(r.t, err)
		change := &restorer{r.t, now, before, map[int]types.IndirectRef{}}
		for i, ref := range before.pages {
			change.known[ref.ObjectNumber.Value()] = now.pages[i]
		}
		now.rewrite(*now.Root)
		put(change)
		tail, err := now.tail(ctx, section(r.result))
		return joined(section(r.result), tail), err
	})
	require.NoError(r.t, err)
	src, err := engine.NewSource(tail, tail.Size(), r.password)
	require.NoError(r.t, err)
	return r.writtenAnew(src)
}

func TestEachLeftoverIsFound(t *testing.T) {
	r := redact(t, pdftest.Secrets(""), "", [][4]float64{pdftest.SecretArea}, pdftest.SecretAnnots)
	require.NoError(t, r.leftovers(r.result))
	require.NoError(t, r.leftovers(r.changed(func(*restorer) {})), "a file that was only written once more")

	ofPage := func(key string) func(*restorer) {
		return func(r *restorer) { r.page(0)[key] = r.copied(r.original()[key]) }
	}
	ofCatalog := func(keys ...string) func(*restorer) {
		return func(r *restorer) {
			now, before := r.catalogs()
			for _, key := range keys[:len(keys)-1] {
				if now[key] == nil {
					now[key] = types.Dict{}
				}
				holder := now[key]
				now, before = r.dict(r.now.file, now[key]), r.dict(r.before, before[key])
				if ref, ok := holder.(types.IndirectRef); ok {
					r.now.rewrite(ref)
				}
			}
			last := keys[len(keys)-1]
			require.NotNil(r.t, before[last])
			now[last] = r.copied(before[last])
		}
	}
	// The second page lists it, but doesn't draw it.
	listed := func(kind, name string) func(*restorer) {
		return func(r *restorer) {
			secret := r.dict(r.before, r.dict(r.before, r.original()["Resources"])[kind])[name]
			require.NotNil(r.t, secret)
			page := r.page(1)
			resources := r.dict(r.now.file, page["Resources"]).Clone().(types.Dict)
			resources[kind] = types.Dict{name: r.copied(secret)}
			page["Resources"] = resources
		}
	}
	annot := func(at int) func(*restorer) {
		return func(r *restorer) {
			list, err := r.before.DereferenceArray(r.original()["Annots"])
			require.NoError(r.t, err)
			page := r.page(0)
			now, err := r.now.DereferenceArray(page["Annots"])
			require.NoError(r.t, err)
			page["Annots"] = append(slices.Clone(now), r.copied(list[at]))
		}
	}
	element := func(change func(r *restorer, now, before types.Dict)) func(*restorer) {
		return func(r *restorer) {
			now, before := r.catalogs()
			first := func(f *file, catalog types.Dict) (types.IndirectRef, types.Dict) {
				part := r.dict(f, r.dict(f, catalog["StructTreeRoot"])["K"])
				kids, err := f.DereferenceArray(part["K"])
				require.NoError(r.t, err)
				return kids[0].(types.IndirectRef), r.dict(f, kids[0])
			}
			_, told := first(r.before, before)
			above := r.dict(r.now.file, r.dict(r.now.file, now["StructTreeRoot"])["K"])
			kids, err := r.now.DereferenceArray(above["K"])
			require.NoError(r.t, err)
			span := types.Dict{"S": types.Name("Span"), "Pg": r.now.pages[0]}
			change(r, span, told)
			ref, err := r.now.add(span)
			require.NoError(r.t, err)
			above["K"] = append(slices.Clone(kids), ref)
			r.now.rewrite(r.dict(r.now.file, now["StructTreeRoot"])["K"].(types.IndirectRef))
		}
	}
	ofElement := func(key string) func(*restorer) {
		return element(func(r *restorer, now, before types.Dict) { now[key] = r.copied(before[key]) })
	}

	for name, put := range map[string]func(*restorer){
		"content": ofPage("Contents"),
		"content that another page shows too": func(r *restorer) {
			contents, err := r.before.DereferenceArray(r.original()["Contents"])
			require.NoError(r.t, err)
			page := r.page(0)
			page["Contents"] = types.Array{page["Contents"], r.copied(contents[0])}
		},
		"resources":          ofPage("Resources"),
		"preview":            ofPage("Thumb"),
		"data of an app":     ofPage("PieceInfo"),
		"description":        ofPage("Metadata"),
		"form of a page":     listed("XObject", "Fm1"),
		"mask":               listed("ExtGState", "Gs1"),
		"pattern":            listed("Pattern", "P"),
		"drawn letters":      listed("Font", "F3"),
		"link":               annot(0),
		"comment":            annot(1),
		"answer":             annot(2),
		"field":              annot(4),
		"value":              ofCatalog("AcroForm", "Fields"),
		"old form":           ofCatalog("AcroForm", "XFA"),
		"file description":   ofCatalog("Metadata"),
		"data for the file":  ofCatalog("PieceInfo"),
		"entry of a program": ofCatalog("OwnData"),
		"template":           ofCatalog("Names", "Templates"),
		"text of an element": ofElement("ActualText"),
		"its description":    ofElement("Alt"),
		"its long form":      ofElement("E"),
		"its name":           ofElement("ID"),
		"its attributes":     ofElement("A"),
		"its content":        ofElement("K"),
		"an entry that no page needs": func(r *restorer) {
			catalog, _ := r.catalogs()
			catalog["MarkInfo"] = types.Dict{"Marked": types.Boolean(true), "Note": types.Name("Word")}
		},
		"its text at an element of another page": element(func(r *restorer, now, before types.Dict) {
			now["Pg"], now["ActualText"] = r.now.pages[1], r.copied(before["ActualText"])
		}),
		"a font that no page uses": func(r *restorer) {
			resources := r.dict(r.now.file, r.page(1)["Resources"])
			fonts := r.dict(r.now.file, resources["Font"]).Clone().(types.Dict)
			fonts["Spare"] = types.Dict{"Type": types.Name("Font"), "Subtype": types.Name("Type1"), "BaseFont": types.Name("Courier")}
			resources = resources.Clone().(types.Dict)
			resources["Font"] = fonts
			r.page(1)["Resources"] = resources
		},
		"popup": func(r *restorer) {
			list, err := r.before.DereferenceArray(r.original()["Annots"])
			require.NoError(r.t, err)
			r.page(1)["Annots"] = types.Array{r.copied(r.dict(r.before, list[1])["Popup"])}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r.t = t
			left := r.changed(put)
			require.NotEmpty(t, append(mentions(t, left, "", pdftest.SecretWord), mentions(t, left, "", pdftest.SharedWord)...))
			assert.ErrorIs(t, r.leftovers(left), ErrLeftover)
		})
	}

	r.t = t
	unfinished := make([]byte, r.prepared.Size())
	_, err := r.prepared.ReadAt(unfinished, 0)
	require.NoError(t, err)
	assert.ErrorIs(t, r.leftovers(unfinished), ErrLeftover, "what stood in the file before the addition")

	start := bytes.LastIndex(r.result, []byte("startxref"))
	var at int
	_, err = fmt.Sscan(string(r.result[start+len("startxref"):]), &at)
	require.NoError(t, err)
	with := func(object string) []byte {
		return slices.Concat(r.result[:at], []byte(object), r.result[at:start], fmt.Appendf(nil, "startxref\n%d\n%%%%EOF\n", at+len(object)))
	}
	require.NoError(t, r.leftovers(with("")))
	assert.ErrorIs(t, r.leftovers(with("999 0 obj\n("+pdftest.SecretWord+")\nendobj\n")), ErrLeftover, "an object that no table lists")

	// The same with one that the table lists.
	size := regexp.MustCompile(`/Size (\d+)`).FindSubmatch(r.result[at:start])
	require.NotNil(t, size)
	number, err := strconv.Atoi(string(size[1]))
	require.NoError(t, err)
	table := bytes.Replace(r.result[at:start], size[0], fmt.Appendf(nil, "/Size %d", number+1), 1)
	table = bytes.Replace(table, []byte("trailer"), fmt.Appendf(nil, "%d 1\r\n%010d 00000 n\r\ntrailer", number, at), 1)
	object := fmt.Appendf(nil, "%d 0 obj\n<</Kind/Note>>\nendobj\n", number)
	unused := slices.Concat(r.result[:at], object, table, fmt.Appendf(nil, "startxref\n%d\n%%%%EOF\n", at+len(object)))
	assert.ErrorIs(t, r.leftovers(unused), ErrLeftover, "an object that nothing leads to")

	hybrid := bytes.Replace(r.result, []byte("/AdditionalStreams null"), []byte("/AdditionalStreams[/text 1 0 R]"), 1)
	require.NotEqual(t, r.result, hybrid)
	assert.ErrorIs(t, r.leftovers(hybrid), ErrLeftover, "the document in the format of an office program")
}

func TestARedactedPageThatIsListedTwiceStaysAtTheOtherPlace(t *testing.T) {
	data := pdftest.Text(2)
	twice := regexp.MustCompile(`/Count 2/Kids\[(\d+ 0 R) (\d+ 0 R)\]`)
	require.Regexp(t, twice, string(data))
	// Of the same length, so that all offsets stay right.
	data = twice.ReplaceAll(data, []byte("/Count 2/Kids[$1 $1]"))
	r := redact(t, data, "", [][4]float64{{0, 45, 595, 842}}, nil)
	assert.Equal(t, "Page 1 of 2", r.text(r.result, 0))
	assert.Equal(t, r.text(data, 1), r.text(r.result, 1))
	assert.NoError(t, r.leftovers(r.result))
}

// inherited has two pages that take their resources from the page tree. Only the first draws the form with the word.
func inherited() []byte {
	form := pdfStreamOf("/Type/XObject/Subtype/Form/BBox[0 0 200 50]/Resources<</Font<</F 7 0 R>>>>", "BT /F 12 Tf 5 5 Td ("+pdftest.SecretWord+") Tj ET")
	return pdfOf(
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]/Resources<</Font<</F 7 0 R>>/XObject<</Secret 8 0 R>>>>/MediaBox[0 0 300 300]>>",
		"<</Type/Page/Parent 2 0 R/Contents 5 0 R>>", "<</Type/Page/Parent 2 0 R/Contents 6 0 R>>",
		pdfStreamOf("", "q 1 0 0 1 50 200 cm /Secret Do Q"), pdfStreamOf("", "BT /F 12 Tf 50 100 Td (Other page) Tj ET"),
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>", form,
	)
}

func TestWhatPagesInheritDoesNotStayInThePageTree(t *testing.T) {
	r := redact(t, inherited(), "", [][4]float64{{40, 190, 260, 260}}, nil)
	assert.Empty(t, mentions(t, r.result, "", pdftest.SecretWord))
	assert.Equal(t, "Other page", r.text(r.result, 1))
	assert.NoError(t, r.leftovers(r.result))
}

func TestWhatOtherPagesHaveIsNoLeftover(t *testing.T) {
	note := samples()[1]
	data := appended(t, pdftest.Text(2), "", Changes{Pages: pagesOf(2, Page{Page: &doc.Page{Added: []doc.Annot{note}}})})
	r := redact(t, data, "", [][4]float64{{290, 490, 330, 530}}, []int{0})
	require.NoError(t, r.leftovers(r.result))
	// A new note at the same place looks the same as the one that is gone.
	again := note
	again.NM = "another"
	r.made = appended(t, r.made, "", Changes{Pages: pagesOf(2, Page{Page: &doc.Page{Added: []doc.Annot{again}}})})
	r.result = r.cleaned(r.made)
	assert.NoError(t, r.leftovers(r.result))
}

func TestRedactingPagesOfAFileThatLosesOthers(t *testing.T) {
	r := &redacted{t: t, engine: enginetest.Start(t, compiled), original: opening(t, pdftest.Secrets(""), "")}
	picture, err := engine.Raster(t.Context(), r.engine, r.original, 0, [][4]float64{pdftest.SecretArea})
	require.NoError(t, err)
	redaction := Redaction{Picture: &picture, Annots: pdftest.SecretAnnots}
	data, _, err := Prepare(t.Context(), r.original.Reader(), "", Preparation{Kept: []bool{true, false}, Redactions: map[int]Redaction{0: redaction}})
	require.NoError(t, err)
	src, err := engine.NewSource(data, data.Size(), "")
	require.NoError(t, err)
	var out bytes.Buffer
	require.NoError(t, r.engine.Assemble(t.Context(), engine.Assembly{Base: src, Pages: []engine.AssemblyPage{{Source: src}}}, &out))
	r.made = out.Bytes()
	r.result = r.cleaned(r.made)
	assert.Empty(t, mentions(t, r.result, "", pdftest.SecretWord))
	r.traced = []Traced{{Redaction: &redaction}}
	assert.NoError(t, r.leftovers(r.result))
}

func TestARedactionThatCanNotBeDoneIsRefused(t *testing.T) {
	picture := &engine.Picture{Width: 1, Height: 1, Gray: true, Data: []byte{0}, Crop: [4]float64{0, 0, 1, 1}}
	for name, redactions := range map[string]map[int]Redaction{
		"no such page":       {7: {Picture: picture}},
		"no picture":         {0: {}},
		"no such annotation": {0: {Picture: picture, Annots: []int{99}}},
	} {
		data, _, err := Prepare(t.Context(), section(pdftest.Secrets("")), "", Preparation{Redactions: redactions})
		assert.Error(t, err, name)
		assert.Nil(t, data, name)
	}
}
