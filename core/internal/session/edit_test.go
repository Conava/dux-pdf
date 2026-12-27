package session

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

func (s *Session) heldSources() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sources)
}

// meanwhile does something once, when the engine is first asked for anything.
type meanwhile struct {
	engine.Engine
	do func()
}

func (e *meanwhile) With(ctx context.Context, src *engine.Source, priority engine.Priority, use func(engine.Doc) error) error {
	if do := e.do; do != nil {
		e.do = nil
		do()
	}
	return e.Engine.With(ctx, src, priority, use)
}

func TestARefusedInsertKeepsNothingOfTheFile(t *testing.T) {
	st, _ := testStore(t)
	s := openData(t, st, pdftest.Text(2))
	require.NoError(t, s.SetMode(Edit))
	path := filepath.Join(t.TempDir(), "other.pdf")
	require.NoError(t, os.WriteFile(path, pdftest.Text(3), 0o600))
	locked := filepath.Join(t.TempDir(), "locked.pdf")
	require.NoError(t, os.WriteFile(locked, pdftest.Password(), 0o600))
	_, err := s.change(t.Context(), Mutation{BaseRev: 1}, func(env doc.Env) (doc.Operation, error) {
		op, err := doc.Decode([]byte(`{"type":"pages.insert","after":null,"from":{"kind":"file","path":"`+locked+`","password":"`+pdftest.UserPassword+`","range":"2"}}`), env)
		require.NoError(t, err)
		origin := op.(*doc.PagesInsert).Origin
		assert.Equal(t, locked, string(origin.Path))
		assert.Equal(t, "2", origin.Range)
		assert.Len(t, origin.SHA256, 64)
		return nil, context.Canceled
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, s.heldSources(), "nothing of a canceled insert stays")

	// Another change comes in between while the file is read.
	real := st.Engine
	st.Engine = &meanwhile{Engine: real, do: func() {
		_, err := s.Edit(t.Context(), Mutation{BaseRev: 1}, []byte(`{"type":"meta.set","title":"faster"}`))
		require.NoError(t, err)
	}}
	_, err = s.Edit(t.Context(), Mutation{BaseRev: 1}, []byte(`{"type":"pages.insert","after":null,"from":{"kind":"file","path":"`+path+`"}}`))
	st.Engine = real
	assert.Equal(t, CodeStale, code(err))
	assert.Equal(t, 1, s.heldSources())

	_, err = s.Edit(t.Context(), Mutation{BaseRev: 2}, []byte(`{"type":"pages.insert","after":null,"from":{"kind":"file","path":"`+path+`"}}`))
	require.NoError(t, err)
	assert.Equal(t, 2, s.heldSources())
	inserted := s.Snapshot().State.Pages[0]
	_, page, err := st.Resolve(s.ID, inserted.ID)
	require.NoError(t, err)
	assert.Equal(t, inserted.Source, page.Source)
}

func TestLayersStayWithinTheirLimitAndGoWithTheirDocument(t *testing.T) {
	var cache layerCache
	open, closeIt := context.WithCancel(t.Context())
	other := t.Context()
	layer := make([]byte, maxLayerBytes)
	first := cache.put(open, look{"p1", 1}, layer)
	assert.Same(t, &first[0], &cache.put(open, look{"p1", 1}, make([]byte, 10))[0], "one address for one look")
	cache.put(other, look{"p2", 1}, layer)
	cache.put(open, look{"p3", 1}, layer)
	cache.put(open, look{"p4", 1}, layer)
	require.NotNil(t, cache.get(look{"p1", 1}))
	cache.put(open, look{"p5", 1}, layer)
	assert.Nil(t, cache.get(look{"p2", 1}), "the one unused for longest goes")
	assert.NotNil(t, cache.get(look{"p1", 1}))
	cache.put(other, look{"p6", 1}, []byte{1})

	closeIt()
	await.Until(t, func() bool {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		return len(cache.list) == 1 && cache.size == 1
	}, "the layers of the closed document to go")
}

func TestAFileNoStepNeedsAnyMoreIsClosed(t *testing.T) {
	st, _ := testStore(t)
	s := openData(t, st, pdftest.Text(1))
	require.NoError(t, s.SetMode(Edit))
	edit := func(op string) Result {
		t.Helper()
		result, err := s.Edit(t.Context(), Mutation{BaseRev: s.Snapshot().Rev}, []byte(op))
		require.NoError(t, err)
		return result
	}
	const insert = `{"type":"pages.insert","after":null,"from":{"kind":"blank"}}`
	undo := func() {
		_, err := s.Undo(s.Snapshot().Rev)
		require.NoError(t, err)
	}
	title := func(n int) { edit(fmt.Sprintf(`{"type":"meta.set","title":"%d"}`, n)) }
	edit(`{"type":"pages.rotate","pages":["` + s.Snapshot().State.Pages[0].ID + `"],"by":90}`)
	edit(insert)
	undo()
	assert.Equal(t, 2, s.heldSources(), "redo needs it")
	real, saving := st.Engine, false
	st.Engine = replacedEngine{Engine: real, assemble: func(ctx context.Context, plan engine.Assembly, w io.Writer) error {
		saving = true
		title(-1)
		assert.Equal(t, 2, s.heldSources(), "a save may still read it")
		return real.Assemble(ctx, plan, w)
	}}
	_, err := s.Save(t.Context(), SaveOptions{})
	require.NoError(t, err)
	require.True(t, saving, "the change during the save was made")
	st.Engine = real
	title(-2)
	assert.Equal(t, 1, s.heldSources(), "the first change took redo away")

	page := edit(insert).Created[0]
	edit(`{"type":"pages.delete","pages":["` + page + `"]}`)
	for n := range 199 {
		title(n)
	}
	assert.Equal(t, 2, s.heldSources(), "undo can still bring the page back")
	title(199)
	assert.Equal(t, 1, s.heldSources(), "the deletion can't be undone any more")
	for s.Document()["canUndo"] == true {
		undo()
	}
	assert.Len(t, s.Snapshot().State.Pages, 1)
}

func TestAPageWithoutItsAnnotationsIsAnError(t *testing.T) {
	st, _ := testStore(t)
	s := openData(t, st, pdftest.Text(1))
	require.NoError(t, s.SetMode(Edit))
	id := s.Snapshot().State.Pages[0].ID
	// Edit refuses such a text, so the operation is made by hand.
	_, err := s.Mutate(t.Context(), Mutation{BaseRev: 1}, func(doc.Env) (doc.Operation, error) {
		box := doc.Annot{ID: "box", Kind: doc.TextBox, FontSize: 10, Color: "#000000", Rect: [4]float64{10, 10, 90, 90}, Text: "\U0010fffd"}
		return &doc.AnnotAdd{Annots: []doc.PageAnnot{{Page: id, Annot: box}}}, nil
	})
	require.NoError(t, err)
	page, ok := st.TilePage(s.ID, id)
	require.True(t, ok)
	err = st.Engine.With(t.Context(), page.Source, engine.Interactive, func(d engine.Doc) error {
		return d.Render(engine.RenderRequest{Hide: page.Hide, Layer: page.Layer, W: 60, H: 84, Width: 60, Height: 84}, make([]byte, 60*84*4))
	})
	assert.NotEmpty(t, engine.CodeOf(err))
}

func TestTheSameFileIsInMemoryOnce(t *testing.T) {
	st, _ := testStore(t)
	const size = 32 << 20
	padded := append(pdftest.Text(2), bytes.Repeat([]byte("\n"), size)...)
	s := openData(t, st, padded)
	require.NoError(t, s.SetMode(Edit))
	held := func() int {
		runtime.GC()
		var now runtime.MemStats
		runtime.ReadMemStats(&now)
		return int(now.HeapAlloc)
	}
	before := held()
	other := filepath.Join(t.TempDir(), "copy.pdf")
	require.NoError(t, os.WriteFile(other, padded, 0o600))
	for _, path := range []string{s.Snapshot().Path, other, other} {
		_, err := s.Edit(t.Context(), Mutation{BaseRev: s.Snapshot().Rev},
			[]byte(`{"type":"pages.insert","after":null,"from":{"kind":"file","path":"`+path+`"}}`))
		require.NoError(t, err)
	}
	assert.Less(t, held()-before, size)
	runtime.KeepAlive(padded)
	sources := map[string]bool{}
	for _, page := range s.Snapshot().State.Pages {
		sources[page.Source] = true
	}
	assert.Len(t, sources, 4, "each insert is a source of its own")
}

func TestAPictureIsNotCopiedWhileItIsConverted(t *testing.T) {
	const side = 3000
	picture := image.NewNRGBA(image.Rect(0, 0, side, side))
	const repeats = 256 << 9
	for i := range repeats {
		picture.Pix[i] = byte(i>>9) | 1
	}
	for at := repeats; at < len(picture.Pix); at *= 2 {
		copy(picture.Pix[at:], picture.Pix[:at])
	}
	var file bytes.Buffer
	require.NoError(t, (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&file, picture))
	path := filepath.Join(t.TempDir(), "large.png")
	require.NoError(t, os.WriteFile(path, file.Bytes(), 0o600))

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	p, err := readPicture(path)
	require.NoError(t, err)
	made, err := p.pdf(t.Context(), 500)
	require.NoError(t, err)
	runtime.ReadMemStats(&after)
	needed := uint64(len(picture.Pix)+file.Len()) + uint64(made.size)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, needed+16<<20)

	whole := make([]byte, made.size)
	_, err = made.ReadAt(whole, 0)
	require.NoError(t, err)
	part := make([]byte, 100_000)
	for at := int64(0); at < made.size; at += 77_777 {
		n, err := made.ReadAt(part, at)
		if at+int64(len(part)) <= made.size {
			require.NoError(t, err)
		}
		require.True(t, bytes.Equal(whole[at:at+int64(n)], part[:n]))
	}
}

func TestAnInsertThatWaitsCanBeCanceled(t *testing.T) {
	st, _ := testStore(t)
	s := openData(t, st, pdftest.Text(1))
	require.NoError(t, s.SetMode(Edit))
	inserting <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	failed := make(chan error, 1)
	go func() {
		_, err := s.Edit(ctx, Mutation{BaseRev: 1}, []byte(`{"type":"pages.insert","after":null,"from":{"kind":"blank"}}`))
		failed <- err
	}()
	await.Until(t, func() bool { return len(failed) > 0 || goroutine("(*Session).insert(", "[select") }, "the insert to wait")
	require.Empty(t, failed, "didn't wait")
	cancel()
	assert.ErrorIs(t, await.Next(t, failed, "the canceled insert"), context.Canceled)
	<-inserting
	_, err := s.Edit(t.Context(), Mutation{BaseRev: 1}, []byte(`{"type":"pages.insert","after":null,"from":{"kind":"blank"}}`))
	assert.NoError(t, err)
}

func TestAnInsertedPictureIsAPageOfTheSavedFile(t *testing.T) {
	st := saveStore(t)
	var gray bytes.Buffer
	require.NoError(t, jpeg.Encode(&gray, image.NewGray(image.Rect(0, 0, 50, 40)), nil))
	for name, test := range map[string]struct {
		data  []byte
		entry string
	}{
		"gray": {gray.Bytes(), "/DeviceGray"},
		"RGB":  {contents(t, "../backend/testdata/rgb.jpg"), "/ColorTransform 0"}, // without it the colors are read as YCbCr
	} {
		t.Run(name, func(t *testing.T) {
			picture := filepath.Join(t.TempDir(), "photo.jpg")
			require.NoError(t, os.WriteFile(picture, test.data, 0o600))
			s := openEditing(t, st, pdftest.Text(1), "")
			edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+picture+`"}}`)
			saved := contents(t, save(t, s, SaveOptions{}).Path)
			assert.True(t, bytes.Contains(saved, test.data), "the JPEG is embedded as it is")
			assert.Contains(t, string(saved), test.entry)
			assert.Len(t, s.Snapshot().State.Pages, 2)
		})
	}
}

// jpegHeader has everything up to the picture data. frame is its SOF marker, sampling has a byte per component.
func jpegHeader(frame byte, width, height int, sampling ...byte) []byte {
	data := []byte{0xff, 0xd8, 0xff, frame, 0, byte(8 + 3*len(sampling)), 8}
	data = binary.BigEndian.AppendUint16(data, uint16(height))
	data = binary.BigEndian.AppendUint16(data, uint16(width))
	data = append(data, byte(len(sampling)))
	for i, factors := range sampling {
		data = append(data, byte(i+1), factors, 0)
	}
	return append(data, 0xff, 0xda, 0, 6, 1, 1, 0, 0)
}

func TestAJPEGIsRefusedBeforeItTakesTooMuchMemory(t *testing.T) {
	st, _ := testStore(t)
	const progressive, baseline = 0xc2, 0xc0
	for name, c := range map[string]struct {
		header []byte
		bytes  int
		code   string
	}{
		"2 KB claim 50 megapixels":        {jpegHeader(progressive, 7000, 7000, 0x11, 0x11, 0x11), 2000, engine.CodeDamaged},
		"the same without steps":          {jpegHeader(baseline, 7000, 7000, 0x11, 0x11, 0x11), 2000, engine.CodeDamaged},
		"60 megapixels at 4:4:4":          {jpegHeader(progressive, 7800, 7800, 0x11, 0x11, 0x11), 10 << 20, engine.CodeTooLarge},
		"junk between the segments":       {append([]byte{0xff, 0xd8, 0xff, 0xe0, 0, 2, 0, 7, 0xff, 0, 0xff}, jpegHeader(progressive, 7800, 7800, 0x11, 0x11, 0x11)[2:]...), 10 << 20, engine.CodeTooLarge},
		"40 megapixels of ink":            {jpegHeader(progressive, 6400, 6400, 0x11, 0x11, 0x11, 0x11), 10 << 20, engine.CodeTooLarge},
		"50 megapixels at 4:4:4":          {jpegHeader(progressive, 7000, 7000, 0x11, 0x11, 0x11), 10 << 20, ""},
		"100 megapixels at 4:2:0":         {jpegHeader(progressive, 10_000, 10_000, 0x22, 0x11, 0x11), 10 << 20, ""},
		"100 megapixels, one step":        {jpegHeader(baseline, 10_000, 10_000, 0x11, 0x11, 0x11), 10 << 20, ""},
		"100 megapixels of flat gray":     {jpegHeader(progressive, 10_000, 10_000, 0x11), 391_000, ""},
		"100 megapixels of flat color":    {jpegHeader(progressive, 10_000, 10_000, 0x22, 0x11, 0x11), 586_000, ""},
		"100 megapixels, odd subsampling": {jpegHeader(progressive, 10_000, 10_000, 0x11, 0x22, 0x11), 586_000, engine.CodeTooLarge},
	} {
		path := filepath.Join(t.TempDir(), "photo.jpg")
		require.NoError(t, os.WriteFile(path, append(c.header, make([]byte, c.bytes)...), 0o600))
		_, err := st.Inspect(t.Context(), path, "")
		if c.code == "" {
			assert.NoError(t, err, name)
			continue
		}
		assert.Equal(t, c.code, code(err), name)
	}
}

func TestAPageTakesNoMoreThanCanBeDrawn(t *testing.T) {
	st, _ := testStore(t)
	s := openData(t, st, pdftest.Text(1))
	require.NoError(t, s.SetMode(Edit))
	page := s.Snapshot().State.Pages[0].ID
	add := func(boxes int) error {
		op := map[string]any{"type": "annot.add"}
		annots := make([]any, boxes)
		for i := range annots {
			annots[i] = map[string]any{
				"page": page, "kind": "textbox", "rect": []any{10, 10, 500, 500}, "fontSize": 10, "color": "#000000",
				"text": strings.Repeat("Full text box. ", 650),
			}
		}
		op["annots"] = annots
		raw, err := json.Marshal(op)
		require.NoError(t, err)
		_, err = s.Edit(t.Context(), Mutation{BaseRev: s.Snapshot().Rev}, raw)
		return err
	}
	drawn := func() []byte {
		tile, ok := st.TilePage(s.ID, page)
		require.True(t, ok)
		return tile.Layer
	}
	accepted := 0
	for ; accepted < 10; accepted++ {
		if err := add(10); err != nil {
			assert.Equal(t, engine.CodeTooLarge, code(err))
			break
		}
		require.Same(t, &drawn()[0], &drawn()[0], "every tile gets the same layer")
	}
	assert.Positive(t, accepted)
	assert.Less(t, accepted, 10)
	assert.Len(t, s.Snapshot().State.Pages[0].Added, accepted*10)
	assert.NotEmpty(t, drawn())
}

// overlapping has an opaque text box, and above it an opaque stamp that covers half of it.
func overlapping(attributes string) []byte {
	form := func(color string) string {
		content := color + " rg 0 0 100 100 re f"
		return fmt.Sprintf("<</Type/XObject/Subtype/Form/BBox[0 0 100 100]/Resources<<>>/Length %d>>\nstream\n%s\nendstream", len(content), content)
	}
	var file bytes.Buffer
	file.WriteString("%PDF-1.7\n")
	var offsets []int
	for i, object := range []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 400]" + attributes + "/Annots[4 0 R 5 0 R]/Resources<<>>>>",
		"<</Type/Annot/Subtype/FreeText/F 4/Rect[100 100 200 200]/NM(a)/DA(/Helv 60 Tf 0 0 1 rg)/Contents(XXXXX)/AP<</N 6 0 R>>>>",
		"<</Type/Annot/Subtype/Stamp/F 4/Rect[150 150 250 250]/NM(b)/AP<</N 7 0 R>>>>",
		form("0.5 0.8 1"), form("1 0.8 0.5"),
	} {
		offsets = append(offsets, file.Len())
		fmt.Fprintf(&file, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	start := file.Len()
	fmt.Fprintf(&file, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&file, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&file, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, start)
	return file.Bytes()
}

func firstPage(t *testing.T, st *Store, s *Session) []byte {
	t.Helper()
	return pagePicture(t, st, s, 0)
}

func pagePicture(t *testing.T, st *Store, s *Session, index int) []byte {
	t.Helper()
	page, ok := st.TilePage(s.ID, s.Snapshot().State.Pages[index].ID)
	require.True(t, ok)
	w, h := int(page.Width+0.5), int(page.Height+0.5)
	pixels := make([]byte, w*h*4)
	require.NoError(t, st.Engine.With(t.Context(), page.Source, engine.Interactive, func(d engine.Doc) error {
		return d.Render(engine.RenderRequest{
			Page: page.Index, Rotation: page.Rotation, Hide: page.Hide, Layer: page.Layer, W: w, H: h, Width: w, Height: h,
		}, pixels)
	}))
	return pixels
}

// Edges are smoothed a little differently, which doesn't count.
func differentColors(a, b []byte) int {
	different := 0
	for i := range a {
		if i%4 != 3 && max(a[i], b[i])-min(a[i], b[i]) > 40 {
			different++
		}
	}
	return different
}

func TestAPageInsertedTwiceIsTwoPagesInTheSavedFile(t *testing.T) {
	st := saveStore(t)
	other := filepath.Join(t.TempDir(), "other.pdf")
	require.NoError(t, os.WriteFile(other, overlapping(""), 0o600))
	for name, own := range map[string]bool{"another file": false, "the document's own": true} {
		t.Run(name, func(t *testing.T) {
			s := openEditing(t, st, overlapping(""), "")
			path := s.Snapshot().Path
			from := other
			if own {
				from = path
			}
			for range 2 {
				edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+from+`"}}`)
			}
			edit(t, s, `{"type":"annot.update","id":"P1a0","color":"#ff0000"}`)
			edit(t, s, `{"type":"annot.delete","ids":["P2a1"]}`)
			var shown [][]byte
			for i := range 3 {
				shown = append(shown, pagePicture(t, st, s, i))
			}
			save(t, s, SaveOptions{})
			require.NoError(t, st.Close(s.ID, true))
			reopened, _, err := st.Open(t.Context(), path, "")
			require.NoError(t, err)
			for i := range shown {
				assert.Zero(t, differentColors(shown[i], pagePicture(t, st, reopened, i)), "page %d", i)
			}
		})
	}
}

func TestWhatIsShownIsWhatIsSaved(t *testing.T) {
	st := saveStore(t)
	const (
		ink   = `{"type":"annot.add","annots":[{"page":"P0","kind":"ink","color":"#ff0000","width":6,"strokes":[[20,150,280,150,280,200,20,200]]}]}`
		box   = `{"type":"annot.add","annots":[{"page":"P0","kind":"textbox","color":"#ff0000","fontSize":30,"text":"XXXXXXXXXXXX","rect":[60,130,220,100]}]}`
		mark  = `{"type":"annot.add","annots":[{"page":"P0","kind":"highlight","color":"#ff0000","quads":[[60,150,280,150,60,190,280,190]]}]}`
		color = `{"type":"annot.update","id":"P0a0","color":"#ff0000"}`
	)
	for _, attributes := range []string{"", "/Rotate 90/CropBox[50 60 350 380]", "/Rotate 180", "/Rotate 270"} {
		for name, ops := range map[string][]string{
			"ink": {ink}, "text box": {box}, "highlight": {mark},
			"recolored text box": {color}, "recolored below a new one": {ink, color}, "comment only": {`{"type":"annot.update","id":"P0a1","text":"new"}`},
		} {
			t.Run(name+attributes, func(t *testing.T) {
				s := openEditing(t, st, overlapping(attributes), "")
				before := firstPage(t, st, s)
				for _, op := range ops {
					edit(t, s, op)
				}
				shown := firstPage(t, st, s)
				assert.Equal(t, name == "comment only", bytes.Equal(before, shown))
				path := filepath.Join(t.TempDir(), "saved.pdf")
				save(t, s, SaveOptions{Path: path})
				require.NoError(t, st.Close(s.ID, true))
				reopened, _, err := st.Open(t.Context(), path, "")
				require.NoError(t, err)
				saved := firstPage(t, st, reopened)
				require.NoError(t, st.Close(reopened.ID, true))
				assert.Zero(t, differentColors(shown, saved))
			})
		}
	}
}

func FuzzImageDirectories(f *testing.F) {
	tiff := "MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00"
	f.Add([]byte(tiff))
	f.Add([]byte("\xff\xd8\xff\xff\xe1\x00\x1eExif\x00\x00" + tiff))
	f.Add([]byte("RIFF\x00\x00\x00\x00WEBPEXIF\x16\x00\x00\x00" + tiff))
	f.Add([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x16eXIf" + tiff))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 12 {
			return
		}
		if frames, err := tiffFrames(data); err == nil && len(frames) == 0 {
			t.Fatal("neither a page nor an error")
		}
		_ = checkJPEG(data)
		for _, format := range []imageFormat{jpegImage, pngImage, webpImage} {
			if got := orientation(format, data); got < 1 || got > 8 {
				t.Fatalf("%d: %d", format, got)
			}
		}
	})
}

func TestADrawingOfAnotherAppKeepsItsLineWidth(t *testing.T) {
	st := saveStore(t)
	huge := "1" + strings.Repeat("0", 30) + ".0"
	for name, test := range map[string]struct {
		drawing string
		same    bool
	}{
		"in points":         {"1 0 0 RG 4 w 1 J 100 100 m 300 100 l S", true},
		"in a smaller unit": {".1 0 0 .1 0 0 cm 1 0 0 RG 40 w 1 J 1000 1000 m 3000 1000 l S", true},
		"in no usable unit": {huge + " 0 0 " + huge + " 0 0 cm 1 0 0 RG 4 w 0 0 m 1 1 l S", false},
	} {
		t.Run(name, func(t *testing.T) {
			s := openEditing(t, st, written(
				"<</Type/Catalog/Pages 2 0 R>>",
				"<</Type/Pages/Count 1/Kids[3 0 R]>>",
				"<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 400]/Annots[4 0 R]/Resources<<>>>>",
				"<</Type/Annot/Subtype/Ink/F 4/Rect[98 98 302 102]/InkList[[100 100 300 100]]/C[1 0 0]/AP<</N 5 0 R>>>>",
				stream("/Type/XObject/Subtype/Form/BBox[98 98 302 102]/Resources<<>>", test.drawing),
			), "")
			before := pagePicture(t, st, s, 0)
			for _, by := range []int{10, -10} {
				edit(t, s, fmt.Sprintf(`{"type":"annot.update","id":"P0a0","move":[0,%d]}`, by))
			}
			if test.same {
				assert.InDelta(t, 4, firstAnnot(t, st, s).Width, 0.001)
				assert.Zero(t, differentColors(before, pagePicture(t, st, s, 0)))
			}
		})
	}
}

func TestAnInsertReadsExactlyTheFileItNames(t *testing.T) {
	st, _ := testStore(t)
	s := openData(t, st, pdftest.Text(1))
	require.NoError(t, s.SetMode(Edit))
	folder := t.TempDir()
	for i, name := range []string{"caf\xe9.pdf", "caf\xe8.pdf", "caf\ufffd.pdf", "caf%E9.pdf", "a"} {
		require.NoError(t, os.WriteFile(filepath.Join(folder, name), pdftest.Text(i+1), 0o600))
	}
	insert := func(path string) error {
		return tryEdit(t.Context(), s, `{"type":"pages.insert","after":null,"from":{"kind":"file","path":"`+path+`"}}`, false)
	}
	for path, pages := range map[string]int{
		"file://" + folder + "/caf%E9.pdf":   1,
		"file://" + folder + "/caf%E8.pdf":   2,
		folder + "/caf\ufffd.pdf":            3,
		folder + "/caf%E9.pdf":               4,
		"file://" + folder + "/caf%25E9.pdf": 4,
	} {
		before := len(s.Snapshot().State.Pages)
		require.NoError(t, insert(path), path)
		assert.Len(t, s.Snapshot().State.Pages, before+pages, path)
	}
	before, held := s.Snapshot(), s.heldSources()
	for _, path := range []string{folder + "/missing/../a", "file://" + folder + "/missing/../a"} {
		assert.ErrorIs(t, insert(path), fs.ErrNotExist, path)
	}
	for _, path := range []string{"file://" + folder + "/a#b.pdf", "file://" + folder + "/a?b.pdf", "file://server" + folder + "/a", "file:a", "a"} {
		assert.Equal(t, CodeInvalid, code(insert(path)), path)
	}
	assert.Equal(t, before, s.Snapshot())
	assert.Equal(t, held, s.heldSources())
}
