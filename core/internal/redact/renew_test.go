package redact

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// document is a file with one page as Renew takes it.
func (o *opened) document() Document {
	return Document{
		Size: 1 << 20, Object: o.object,
		Pages: []Showing{{Contents: fromFile(o.page["Contents"]), Resources: fromFile(o.page["Resources"])}},
	}
}

// after is what a document is once the new objects are in it.
func (r Renewed) after(before Document) Document {
	after := before
	after.Object = func(ref Ref) (any, error) {
		if value, ok := r.Objects[ref]; ok {
			return value, nil
		}
		return before.Object(ref)
	}
	after.Pages = slices.Clone(before.Pages)
	for i, page := range r.Pages {
		after.Pages[i].Resources = page.Resources
		if page.Content != nil {
			after.Pages[i].Contents = &Stream{Dict{}, page.Content}
		}
	}
	return after
}

func (o *opened) renewed(t *testing.T, r Renewed) []byte {
	t.Helper()
	written := map[*Stream]types.Object{}
	put := func(stream *Stream) types.Object {
		return o.add(t, o.toFile(t, stream.Dict, written).(types.Dict), stream.Data)
	}
	for _, stream := range r.New {
		written[stream] = put(stream)
	}
	for ref, value := range r.Objects {
		if stream, ok := value.(*Stream); ok {
			found, err := o.Dereference(put(stream))
			require.NoError(t, err)
			o.Table[ref.Number].Object = found
			continue
		}
		o.Table[ref.Number].Object = o.toFile(t, value, written)
	}
	o.page["Resources"] = o.toFile(t, r.Pages[0].Resources, written)
	if r.Pages[0].Content != nil {
		o.page["Contents"] = o.add(t, types.NewDict(), r.Pages[0].Content)
	}
	var out bytes.Buffer
	require.NoError(t, api.WriteContext(t.Context(), o.Context, &out))
	return out.Bytes()
}

// twoShapes is a font of drawings whose order and names tell a word.
func twoShapes() sheet {
	shape := func(width int) string { return object("", fmt.Sprintf("60 0 0 0 60 60 d1 0 0 %d 50 re f", width)) }
	return sheet{"/Font<</F 10 0 R>>", []string{"BT /F 40 Tf 95 200 Td (ab) Tj ET"}, []string{
		"<</Type/Font/Subtype/Type3/FontBBox[0 0 60 60]/FontMatrix[.01 0 0 .01 0 0]/FirstChar 97/LastChar 99/Widths[60 60 60]" +
			"/Encoding<</Differences[97/Zoe/Adam/Eve]>>/CharProcs<</Zoe 11 0 R/Adam 12 0 R/Eve 13 0 R>>/Resources<<>>/ToUnicode 14 0 R>>",
		shape(50), shape(30), shape(10), meaning("3 beginbfchar <61> <005A> <62> <0041> <63> <0045> endbfchar"),
	}}
}

func ofPrograms(t *testing.T) map[string][]byte {
	t.Helper()
	files := map[string][]byte{
		"drawings":     twoShapes().file(),
		"a whole font": sheet{"/Font<</F 11 0 R>>", []string{"BT /F 40 Tf 95 200 Td (Wave) Tj ET"}, []string{goFile, goFont(600)}}.file(),
	}
	for _, name := range []string{"latex", "typst", "office", "ghostscript", "matplotlib", "cairo"} {
		file, err := os.ReadFile("testdata/" + name + ".pdf")
		require.NoError(t, err)
		files[name] = file
	}
	return files
}

// The files have fonts of the kinds Type 1, CFF, TrueType, Type 3 and CID.
func TestFontsWithNewNumbersShowTheSame(t *testing.T) {
	shareEngine(t)
	for name, file := range ofPrograms(t) {
		t.Run(name, func(t *testing.T) {
			o := openFile(t, file, 1)
			before := o.document()
			_, err := See(t.Context(), before, true)
			require.ErrorIs(t, err, ErrTells, "the file of the program")
			shown, err := See(t.Context(), before, false)
			require.NoError(t, err)
			require.Empty(t, shown.Odd)

			made, err := Renew(t.Context(), before)
			require.NoError(t, err)
			require.Empty(t, made.Stuck)
			after, err := See(t.Context(), made.after(before), true)
			require.NoError(t, err)
			assert.Equal(t, shown, after)

			out := o.renewed(t, made)
			assert.Zero(t, largestDifference(drawn(t, file, 2), drawn(t, out, 2), 2, 0))
			// Characters without a meaning can be read as any other one without a meaning.
			real := func(r rune) rune {
				if r < 0x80 && r > ' ' {
					return r
				}
				return -1
			}
			if name != "latex" && name != "ghostscript" {
				assert.Equal(t, strings.Map(real, read(t, file)), strings.Map(real, read(t, out)))
			}
			again, err := Renew(t.Context(), made.after(before))
			require.NoError(t, err)
			twice, err := See(t.Context(), again.after(made.after(before)), true)
			require.NoError(t, err)
			assert.Equal(t, shown, twice)
		})
	}
}

func fontsIn(d Document) (fonts []Dict) {
	r := &run{ctx: nil, object: d.Object, work: maxWork}
	resources := r.dict(d.Pages[0].Resources)
	list := r.dict(resources["Font"])
	for _, name := range sortedKeys(list) {
		fonts = append(fonts, r.dict(list[name]))
	}
	return fonts
}

// sameAs is a value in a form that can be compared.
func (r *run) sameAs(value any) any {
	switch v := r.get(value).(type) {
	case *Stream:
		data, _ := r.decode(v.Dict, v.Data, maxOther)
		return String(data)
	case Array:
		list := Array{}
		for _, entry := range v {
			list = append(list, r.sameAs(entry))
		}
		return list
	case Dict:
		d := Dict{}
		for key, entry := range v {
			d[key] = r.sameAs(entry)
		}
		return d
	default:
		return v
	}
}

// The check has to notice every part of a font that is still the one from before.
func TestAnyOldPartOfAFontIsNoticed(t *testing.T) {
	for name, file := range ofPrograms(t) {
		t.Run(name, func(t *testing.T) {
			o := openFile(t, file, 1)
			before := o.document()
			made, err := Renew(t.Context(), before)
			require.NoError(t, err)
			after := made.after(before)
			shown, err := See(t.Context(), after, true)
			require.NoError(t, err)

			old := fontsIn(before)
			r := &run{ctx: t.Context(), object: after.Object, work: maxWork}
			count := 0
			for i, font := range fontsIn(after) {
				parts := [][2]Dict{{font, old[i]}}
				inner := func(font Dict) Dict {
					if below, _ := get[Array](r, font["DescendantFonts"]); len(below) == 1 {
						return r.dict(below[0])
					}
					return font
				}
				if a, b := inner(font), inner(old[i]); font["DescendantFonts"] != nil {
					parts = append(parts, [2]Dict{a, b})
				}
				descriptor := r.dict(inner(font)["FontDescriptor"])
				parts = append(parts, [2]Dict{descriptor, r.dict(inner(old[i])["FontDescriptor"])})
				// More than there is to say.
				for _, key := range []Name{"FontFile", "FontFile2", "FontFile3", "ToUnicode", "FontBBox"} {
					owner := descriptor
					if key == "ToUnicode" {
						owner = font
					}
					mine := owner[key]
					switch value := r.get(mine).(type) {
					case *Stream:
						data, _ := r.decode(value.Dict, value.Data, maxOther)
						owner[key] = &Stream{Dict{"Subtype": value.Dict["Subtype"]}, append(slices.Clone(data), "%x\n"...)}
					case Array:
						owner[key] = Array{value[0], value[1], value[2].(float64) + 1, value[3]}
					default:
						continue
					}
					_, err := See(t.Context(), after, true)
					assert.ErrorIs(t, err, ErrTells, "%s of font %d", key, i)
					owner[key] = mine
				}
				for _, part := range parts {
					now, then := part[0], part[1]
					for _, key := range []Name{"ToUnicode", "Widths", "W", "Encoding", "CharProcs", "FontFile", "FontFile2", "FontFile3"} {
						if then[key] == nil || now[key] == nil {
							continue
						}
						if _, isName := then[key].(Name); isName {
							continue
						}
						mine := now[key]
						if fmt.Sprint(r.sameAs(then[key])) == fmt.Sprint(r.sameAs(mine)) {
							continue
						}
						now[key] = then[key]
						again, err := See(t.Context(), after, true)
						if err == nil && len(again.Odd) == 0 {
							assert.False(t, slices.Equal(shown.Pages, again.Pages), "%s of font %d", key, i)
						}
						now[key] = mine
						count++
					}
				}
			}
			assert.Positive(t, count)
			_, err = See(t.Context(), after, true)
			require.NoError(t, err)
		})
	}
}

func TestWhatNothingShowsIsNoticed(t *testing.T) {
	made := func(change func(font, resources Dict)) error {
		before := openFile(t, twoShapes().file(), 1).document()
		renewed, err := Renew(t.Context(), before)
		require.NoError(t, err)
		after := renewed.after(before)
		change(fontsIn(after)[0], after.Pages[0].Resources.(Dict))
		_, err = See(t.Context(), after, true)
		return err
	}
	require.NoError(t, made(func(_, _ Dict) {}))
	for name, change := range map[string]func(font, resources Dict){
		"another font":     func(font, all Dict) { all["Font"].(Dict)["Other"] = font },
		"a graphics state": func(_, all Dict) { all["ExtGState"] = Dict{"G": Dict{"ca": 1.0}} },
		"another drawing":  func(font, _ Dict) { font["CharProcs"].(Dict)["Eve"] = &Stream{Dict{}, []byte("f")} },
		"another name": func(font, _ Dict) {
			font["Encoding"] = Dict{"Differences": append(Array{40.0, Name("Eve")}, font["Encoding"].(Dict)["Differences"].(Array)...)}
		},
		"a word as a name": func(font, _ Dict) {
			procs := font["CharProcs"].(Dict)
			names := font["Encoding"].(Dict)["Differences"].(Array)
			procs["Quavondrel"] = procs[names[1].(Name)]
			delete(procs, names[1].(Name))
			names[1] = Name("Quavondrel")
		},
		"another width":     func(font, _ Dict) { font["Widths"] = append(slices.Clone(font["Widths"].(Array)), 60.0) },
		"a mark of its own": func(font, _ Dict) { font["BaseFont"] = Name("QXYEPS+Shapes") },
	} {
		assert.ErrorIs(t, made(change), ErrTells, name)
	}
}

func TestTheOrderOfCharactersIsNoticed(t *testing.T) {
	font := func(first, second string) sheet {
		s := twoShapes()
		s.contents = []string{"BT /F 40 Tf 95 200 Td (\001\002) Tj ET"}
		s.objects[0] = "<</Type/Font/Subtype/Type3/FontBBox[0 0 60 60]/FontMatrix[.01 0 0 .01 0 0]/FirstChar 1/LastChar 2/Widths[60 60]" +
			"/Encoding<</Differences[1/" + first + "/" + second + "]>>/CharProcs<</" + first + " 11 0 R/" + second + " 12 0 R>>/Resources<<>>/ToUnicode 14 0 R>>"
		s.objects[4] = object("", string(meaningTable(map[string]String{"\x01": meaningOf(first), "\x02": meaningOf(second)})))
		return s
	}
	_, err := See(t.Context(), openFile(t, font("A", "Z").file(), 1).document(), true)
	require.NoError(t, err)
	_, err = See(t.Context(), openFile(t, font("Z", "A").file(), 1).document(), true)
	require.ErrorIs(t, err, ErrTells)
}

// Damage must end in an error, in a font that stays as it is, or in a file that shows the same.
func TestDamagedFontsAreLeftAloneOrShowTheSame(t *testing.T) {
	for name, file := range ofPrograms(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := openFile(t, file, 1)
			for number, entry := range o.Table {
				if entry == nil {
					continue
				}
				stream, ok := entry.Object.(types.StreamDict)
				if !ok || stream.Dict["Subtype"] == types.Name("Image") || number == o.Root.ObjectNumber.Value() {
					continue
				}
				r := &run{ctx: t.Context(), object: o.object, work: maxWork}
				data, last := r.decode(fromFile(stream.Dict).(Dict), stream.Raw, maxOther)
				if last != nil || len(data) == 0 {
					continue
				}
				for step := range 6 {
					damaged := slices.Clone(data)
					at := step * 7919 % len(damaged)
					switch step % 3 {
					case 0:
						damaged[at] ^= 0xff
					case 1:
						damaged = damaged[:at]
					case 2:
						copy(damaged[at:], bytes.Repeat([]byte{0xff}, 4))
					}
					plain := types.Dict{}
					maps.Copy(plain, stream.Dict)
					delete(plain, "Filter")
					entry.Object = types.StreamDict{Dict: plain, Raw: damaged}
					renewedOrRefused(t, o.document())
				}
				entry.Object = stream
			}
		})
	}
}

func renewedOrRefused(t *testing.T, before Document) {
	t.Helper()
	shown, err := See(t.Context(), before, false)
	if err != nil {
		require.ErrorIs(t, err, ErrUnsure)
		require.NotContains(t, err.Error(), unexpected)
		return
	}
	made, err := Renew(t.Context(), before)
	if err != nil {
		require.ErrorIs(t, err, ErrUnsure)
		require.NotContains(t, err.Error(), unexpected)
		return
	}
	after, err := See(t.Context(), made.after(before), len(made.Stuck) == 0 && len(shown.Odd) == 0)
	require.NoError(t, err)
	require.Equal(t, shown.Pages, after.Pages)
}

// Names and notes in a font can say something, although all of its glyphs are still shown.
func TestTheTextOfAFontGoes(t *testing.T) {
	shareEngine(t)
	named := strings.ReplaceAll(string(twoShapes().file()), "/Zoe", "/Quavondrel")
	o := openFile(t, []byte(named), 1)
	made, err := Renew(t.Context(), o.document())
	require.NoError(t, err)
	assert.False(t, hides(t, o.renewed(t, made), "Quavondrel"))

	file, err := os.ReadFile("testdata/latex.pdf")
	require.NoError(t, err)
	o = openFile(t, file, 1)
	r := &run{ctx: t.Context(), object: o.object, work: maxWork}
	count := 0
	for _, entry := range o.Table {
		if font, ok := entry.Object.(types.Dict); ok && font["Subtype"] == types.Name("Type1") {
			font["BaseFont"] = types.Name("ABCDEF+Odd (name")
		}
		stream, ok := entry.Object.(types.StreamDict)
		if !ok || stream.Dict["Length1"] == nil {
			continue
		}
		data, _ := r.decode(fromFile(stream.Dict).(Dict), stream.Raw, maxOther)
		data = bytes.Replace(data, []byte("/Encoding"), []byte("/Quavondrel (Quavondrel) def\n/Encoding"), 1)
		private := bytes.Index(data, []byte("eexec")) + len("eexec\n")
		secret := append(make([]byte, 4), "/Quavondrel (Quavondrel) def\n"...)
		data = slices.Concat(data[:private], encrypted1(append(secret, decrypted(data[private:], 55665, 4)...), 55665))
		delete(stream.Dict, "Filter")
		entry.Object = types.StreamDict{Dict: stream.Dict, Raw: data}
		count++
	}
	require.Positive(t, count)
	made, err = Renew(t.Context(), o.document())
	require.NoError(t, err)
	require.Empty(t, made.Stuck)
	for _, stream := range made.New {
		data, _ := r.decode(stream.Dict, stream.Data, maxOther)
		assert.NotContains(t, string(data), "Quavondrel")
		if at := bytes.Index(data, []byte("eexec\n")); at >= 0 {
			assert.Contains(t, string(data[:at]), "+Oddname def", "in a program such a name would be more than a name")
			assert.NotContains(t, string(decrypted(data[at+len("eexec\n"):], 55665, 4)), "Quavondrel")
		}
	}
}

// Ghostscript works the measures of a font out from the letters in it, also from those that are removed later.
func TestTheMeasuresOfAFontDoNotDependOnOldLetters(t *testing.T) {
	for name, file := range ofPrograms(t) {
		t.Run(name, func(t *testing.T) {
			made := func(more float64) string {
				o := openFile(t, file, 1)
				for _, entry := range o.Table {
					d, _ := entry.Object.(types.Dict)
					if d["Type"] != types.Name("FontDescriptor") {
						continue
					}
					for _, key := range []string{"Ascent", "Descent", "CapHeight", "XHeight", "StemV", "StemH", "AvgWidth"} {
						d[key] = types.Float(100 + more)
					}
					d["Flags"] = types.Integer(4 + 2*int(more))
					d["FontBBox"] = types.Array{types.Float(0), types.Float(-more), types.Float(more), types.Float(900 + more)}
				}
				renewed, err := Renew(t.Context(), o.document())
				require.NoError(t, err)
				_, err = See(t.Context(), renewed.after(o.document()), true)
				require.NoError(t, err)
				numbers := map[*Stream]int{}
				var out bytes.Buffer
				for i, stream := range renewed.New {
					numbers[stream] = i
					out.Write(stream.Data)
				}
				for _, ref := range slices.SortedFunc(maps.Keys(renewed.Objects), func(a, b Ref) int { return a.Number - b.Number }) {
					if d, ok := renewed.Objects[ref].(Dict); ok {
						out.Write(appendValue(nil, withNumbers(d, numbers)))
						for _, inner := range fontsBelow(d) {
							assert.Equal(t, 1000.0, inner.(Dict)["DW"])
						}
					}
				}
				return out.String()
			}
			assert.Equal(t, made(1), made(9))
		})
	}
}

func FuzzRenew(f *testing.F) {
	const font = "\n@@\n<</Font<</F /R2>>>>\n@@\n"
	f.Add([]byte("BT /F 9 Tf (abc) Tj ET" + font + "<</Type/Font/Subtype/Type1/BaseFont/Helvetica/ToUnicode /R3>>\n@@\n<<>> 1 beginbfchar <61> <0041> endbfchar"))
	f.Add([]byte("BT /F 9 Tf (AB) Tj ET" + font + "<</Subtype/Type3/FontMatrix[.01 0 0 .01 0 0]/FirstChar 65/Widths[60 60]/Encoding<</Differences[65/a/b]>>" +
		"/CharProcs<</a /R3/b /R3>>/Resources<<>>>>\n@@\n<<>> 60 0 0 0 60 60 d1 0 0 60 60 re f"))
	f.Add([]byte("BT /F 9 Tf <00010002> Tj ET" + font + "<</Type/Font/Subtype/Type0/BaseFont/X/Encoding/Identity-H/DescendantFonts[<</Subtype/CIDFontType2" +
		"/W[1[500 600]]/CIDSystemInfo<</Ordering(Identity)>>/FontDescriptor<</FontFile2 /R3>>>>]>>\n@@\n<<>> \x00\x01\x00\x00"))
	// Two characters with one name that aren't the same.
	f.Add([]byte("BT /F 1 Tf (AB) Tj ET" + font + "<</Subtype/Type3/FirstChar 65/Widths[0 1]/Encoding<</Differences[65/a/a]>>/CharProcs<<>>>>"))
	// A drawing that can't be read, with an entry that a new font doesn't have.
	f.Add([]byte("BT /F 9 Tf (A) Tj ET" + font + "<</Subtype/Type3/Encoding<</Differences[65/a]>>/CharProcs<</a /R3>>>>\n@@\n<</Other 1>> 00A"))
	f.Fuzz(func(t *testing.T, file []byte) {
		parts := bytes.SplitN(file, []byte("\n@@\n"), 10)
		if len(parts) < 2 {
			return
		}
		renewedOrRefused(t, Document{
			Size: int64(len(file)), Pages: []Showing{{Contents: &Stream{Dict{}, parts[0]}, Resources: parsedObject(parts[1])}},
			Object: func(ref Ref) (any, error) {
				if ref.Number >= len(parts) {
					return nil, nil
				}
				return parsedObject(parts[ref.Number]), nil
			},
		})
	})
}

func fontsBelow(font Dict) Array {
	list, _ := font["DescendantFonts"].(Array)
	return list
}
