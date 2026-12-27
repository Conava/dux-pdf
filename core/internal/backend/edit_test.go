package backend

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/hhrutter/tiff"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

type editor struct {
	t            *testing.T
	b            *Backend
	docID        string
	rev          int
	pages        []any
	docs, images <-chan map[string]any
	seq          int
}

func edited(t *testing.T, b *Backend, data []byte) *editor {
	t.Helper()
	e := &editor{t: t, b: b, docs: events(t, b, "doc"), images: events(t, b, "tiles")}
	opened := openFixture(t, b, data)
	e.docID, e.rev, e.pages = opened["docId"].(string), int(opened["rev"].(float64)), opened["pages"].([]any)
	e.mode("edit")
	return e
}

func (e *editor) call(method string, params map[string]any) map[string]any {
	e.t.Helper()
	all := map[string]any{"docId": e.docID, "baseRev": e.rev}
	for name, value := range params {
		all[name] = value
	}
	return call(e.t, e.b, method, all)
}

func (e *editor) mode(mode string) {
	e.t.Helper()
	require.Equal(e.t, true, e.call("doc.setMode", map[string]any{"mode": mode})["ok"])
	e.follow()
}

func (e *editor) follow() map[string]any {
	e.t.Helper()
	event := next(e.t, e.docs)
	e.rev = int(event["rev"].(float64))
	if pages, ok := event["pages"].([]any); ok {
		e.pages = pages
	}
	return event
}

func (e *editor) change(method string, params map[string]any) map[string]any {
	e.t.Helper()
	answer := e.call(method, params)
	require.Equal(e.t, true, answer["ok"], answer)
	e.follow()
	require.EqualValues(e.t, e.rev, answer["rev"])
	return answer
}

func (e *editor) edit(op map[string]any) []any {
	e.t.Helper()
	return e.change("doc.edit", map[string]any{"op": op})["created"].([]any)
}

func (e *editor) insert(after any, from map[string]any) []any {
	e.t.Helper()
	return e.edit(map[string]any{"type": "pages.insert", "after": after, "from": from})
}

func (e *editor) page(index int) string { return e.pages[index].([]any)[0].(string) }

func (e *editor) size(index int) [2]float64 {
	page := e.pages[index].([]any)
	return [2]float64{page[1].(float64), page[2].(float64)}
}

func (e *editor) annots(index int) []any {
	e.t.Helper()
	return e.call("page.info", map[string]any{"page": e.page(index)})["annots"].([]any)
}

type sheet struct {
	*image.RGBA
	scale float64
}

func (s sheet) at(x, y float64) color.RGBA {
	return s.RGBAAt(int(x*s.scale), int(y*s.scale))
}

func (s sheet) count(rect [4]float64, pass func(color.RGBA) bool) int {
	n := 0
	for y := int(rect[1] * s.scale); y < int((rect[1]+rect[3])*s.scale); y++ {
		for x := int(rect[0] * s.scale); x < int((rect[0]+rect[2])*s.scale); x++ {
			if pass(s.RGBAAt(x, y)) {
				n++
			}
		}
	}
	return n
}

func dark(c color.RGBA) bool { return int(c.R)+int(c.G)+int(c.B) < 200 }
func near(a, b color.RGBA) bool {
	return max(a.R, b.R)-min(a.R, b.R) <= 2 && max(a.G, b.G)-min(a.G, b.G) <= 2 && max(a.B, b.B)-min(a.B, b.B) <= 2
}

func inked(c color.RGBA) bool   { return int(c.R)+int(c.G)+int(c.B) < 600 }
func colored(c color.RGBA) bool { return c.R != c.G || c.G != c.B }

// All tiles are asked for at once, so that several workers draw at the same time.
func (e *editor) draw(scale float64, indexes ...int) []sheet {
	e.t.Helper()
	e.look(scale, nil)
	sheets := map[string]sheet{}
	var wants []any
	missing := 0
	for _, index := range indexes {
		page := e.pages[index].([]any)
		w, h := int(page[1].(float64)*scale+0.5), int(page[2].(float64)*scale+0.5)
		sheets[page[0].(string)] = sheet{image.NewRGBA(image.Rect(0, 0, w, h)), scale}
		var tiles [][2]int
		for r := 0; r*1024 < h; r++ {
			for c := 0; c*1024 < w; c++ {
				tiles = append(tiles, [2]int{c, r})
			}
		}
		missing += len(tiles)
		wants = append(wants, map[string]any{"page": page[0], "rev": page[3], "tiles": tiles})
	}
	e.look(scale, wants)
	for missing > 0 {
		for _, item := range next(e.t, e.images)["images"].([]any) {
			picture := item.(map[string]any)
			require.NotContains(e.t, picture, "error")
			missing--
			into := sheets[picture["page"].(string)]
			data, err := os.ReadFile(picture["path"].(string))
			require.NoError(e.t, err)
			w, h := int(picture["w"].(float64)), int(picture["h"].(float64))
			data = data[len(data)-w*h*3:]
			left, top := int(picture["c"].(float64))*1024, int(picture["r"].(float64))*1024
			for i := range w * h {
				into.SetRGBA(left+i%w, top+i/w, color.RGBA{data[i*3], data[i*3+1], data[i*3+2], 255})
			}
		}
	}
	drawn := make([]sheet, len(indexes))
	for i, index := range indexes {
		drawn[i] = sheets[e.page(index)]
	}
	return drawn
}

func (e *editor) look(scale float64, pages []any) {
	e.t.Helper()
	e.seq++
	require.Equal(e.t, true, e.call("view.set", map[string]any{
		"channel": "pages", "seq": e.seq, "scale": scale, "pages": pages,
	})["ok"])
}

func (e *editor) markup(kind string, page int, x1, y1, x2, y2 float64) map[string]any {
	e.t.Helper()
	return e.call("text.markup", map[string]any{
		"kind": kind, "color": "#ffdd00", "unit": "char",
		"from": map[string]any{"page": e.page(page), "x": x1, "y": y1},
		"to":   map[string]any{"page": e.page(page), "x": x2, "y": y2},
	})
}

func TestACommentKeepsItsAuthorWhileTheSettingsAreDamaged(t *testing.T) {
	b := startBackend(t)
	file := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "dpdf", "config.json")
	account := call(t, b, "settings.get", nil)["authorDefault"]
	require.Equal(t, true, call(t, b, "settings.set", map[string]any{"author": "Ada", "openIn": "window"})["ok"])
	e := edited(t, b, pdftest.Text(1))
	author := func() any {
		require.Equal(t, true, e.markup("highlight", 0, 57, 173, 500, 173)["ok"])
		e.follow()
		annots := e.annots(0)
		return annots[len(annots)-1].(map[string]any)["author"]
	}

	require.NoError(t, os.WriteFile(file, []byte(`{"author":"Bob`), 0o600))
	assert.Equal(t, "Ada", author())
	assert.Equal(t, "window", call(t, b, "settings.get", nil)["openIn"])
	assert.Equal(t, false, call(t, b, "settings.set", map[string]any{"theme": "dark"})["ok"])
	require.NoError(t, os.Remove(file))
	assert.Equal(t, account, author(), "a file that is gone means the defaults")
}

func TestAHighlightIsInTheNextTileAndGoneAfterUndo(t *testing.T) {
	b := startBackend(t)
	require.Equal(t, true, call(t, b, "settings.set", map[string]any{"author": "Ada"})["ok"])
	e := edited(t, b, pdftest.Text(2))
	before := e.draw(2, 0)[0]

	answer := e.markup("highlight", 0, 57, 173, 500, 173)
	require.Equal(t, true, answer["ok"], answer)
	assert.Equal(t, []any{e.page(0)}, e.follow()["annotPages"])
	after := e.draw(2, 0)[0]
	line := [4]float64{60, 168, 400, 11}
	assert.Zero(t, before.count(line, colored))
	assert.Greater(t, after.count(line, colored), 10_000)
	assert.NotZero(t, before.count(line, dark))
	for i := 0; i < len(before.Pix); i += 4 {
		at := color.RGBA{before.Pix[i], before.Pix[i+1], before.Pix[i+2], 255}
		if dark(at) && !dark(color.RGBA{after.Pix[i], after.Pix[i+1], after.Pix[i+2], 255}) {
			require.Fail(t, "text is lighter under the highlight")
		}
	}
	assert.Zero(t, after.count([4]float64{60, 182, 400, 200}, colored), "nothing below the line")

	annots := e.annots(0)
	require.Len(t, annots, 1)
	annot := annots[0].(map[string]any)
	assert.Equal(t, answer["created"], []any{annot["id"]})
	assert.Equal(t, "Ada", annot["author"])
	assert.Equal(t, false, annot["foreign"])
	assert.NotEmpty(t, annot["modified"])

	e.change("doc.undo", nil)
	assert.Equal(t, before.Pix, e.draw(2, 0)[0].Pix)
	e.change("doc.redo", nil)
	assert.Equal(t, after.Pix, e.draw(2, 0)[0].Pix)
}

func TestMarkupLiesOnTheTextOfCroppedAndTurnedPages(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Mixed())
	for index := 3; index < len(e.pages); index++ {
		size := e.size(index)
		selection := map[string]any{
			"from": map[string]any{"page": e.page(index), "x": 0, "y": 0},
			"to":   map[string]any{"page": e.page(index), "x": size[0], "y": size[1]}, "unit": "line", "seq": 1,
		}
		var marked [][4]float64
		for _, quad := range e.call("text.select", selection)["pages"].([]any)[0].(map[string]any)["quads"].([]any) {
			q := quad.([]any)
			x1, y1, x2, y2 := q[0].(float64), q[1].(float64), q[6].(float64), q[7].(float64)
			marked = append(marked, [4]float64{min(x1, x2) - 1, min(y1, y2) - 1, max(x1, x2) + 1, max(y1, y2) + 1})
		}
		before := e.draw(1, index)[0]
		selection["kind"], selection["color"] = "highlight", "#00ff00"
		e.change("text.markup", selection)
		after := e.draw(1, index)[0]
		inside, outside := 0, 0
		for y := range int(size[1]) {
			for x := range int(size[0]) {
				// Blending rounds colors by up to 2, also next to the mark.
				if near(before.RGBAAt(x, y), after.RGBAAt(x, y)) {
					continue
				}
				if slices.ContainsFunc(marked, func(r [4]float64) bool {
					return float64(x) >= r[0]-1 && float64(x) <= r[2] && float64(y) >= r[1]-1 && float64(y) <= r[3]
				}) {
					inside++
				} else {
					outside++
				}
			}
		}
		assert.Greater(t, inside, 500, "page %d", index)
		assert.Zero(t, outside, "page %d", index)
	}
}

func TestAnnotationsOfTheFileChangeOnScreenAndComeBack(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Annotations())
	const scale = 5 // several tiles, so all workers draw the page
	before := e.draw(scale, 0, 1)
	stamp, square, line := [4]float64{60, 242, 120, 40}, [4]float64{248, 230, 104, 74}, [4]float64{60, 129, 240, 16}
	assert.NotZero(t, before[0].count(stamp, inked))
	assert.NotZero(t, before[0].count(square, inked))
	id := func(kind string, nth int) any {
		for _, annot := range e.annots(0) {
			if annot.(map[string]any)["kind"] == kind {
				if nth == 0 {
					return annot.(map[string]any)["id"]
				}
				nth--
			}
		}
		return nil
	}

	e.edit(map[string]any{"type": "annot.delete", "ids": []any{id("other", 0)}})
	after := e.draw(scale, 0, 1)
	assert.Zero(t, after[0].count(stamp, inked), "the stamp is deleted")
	assert.Equal(t, before[0].count(square, inked), after[0].count(square, inked))
	assert.Equal(t, before[1].Pix, after[1].Pix)

	e.edit(map[string]any{"type": "annot.update", "id": id("highlight", 0), "color": "#00ccff"})
	blue := func(c color.RGBA) bool { return c.B > 240 && c.R < 200 }
	assert.Zero(t, after[0].count(line, blue))
	after = e.draw(scale, 0)
	assert.NotZero(t, after[0].count(line, blue))

	e.edit(map[string]any{"type": "annot.update", "id": id("note", 0), "move": []any{0, 200}})
	after = e.draw(scale, 0)
	assert.Zero(t, after[0].count([4]float64{400, 132, 20, 20}, inked))
	assert.NotZero(t, after[0].count([4]float64{400, 332, 20, 20}, colored))

	for range 3 {
		e.change("doc.undo", nil)
	}
	for i, page := range e.draw(scale, 0, 1) {
		assert.Equal(t, before[i].Pix, page.Pix, "page %d", i)
	}
}

func TestATextBoxShowsAnyScriptUprightOnATurnedPage(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Mixed())
	const text = "Grüße 😀\nzweite Zeile"
	layout := call(t, e.b, "textbox.layout", map[string]any{"text": text, "fontSize": 18, "width": 200, "seq": 4})
	require.Equal(t, true, layout["ok"], layout)
	assert.EqualValues(t, 4, layout["seq"])
	assert.NotContains(t, layout, "missing")
	assert.Equal(t, layout["family"], layout["families"].([]any)[0])
	height := layout["height"].(float64)
	assert.Greater(t, height, 36.0)
	rect := []any{100, 60, 200, height}
	before := e.draw(2, 4)[0]
	created := e.edit(map[string]any{"type": "annot.add", "annots": []any{map[string]any{
		"page": e.page(4), "kind": "textbox", "rect": rect, "fontSize": 18, "color": "#cc0000", "text": text,
	}}})
	drawn := e.draw(2, 4)[0]
	red := func(c color.RGBA) bool { return c.R > 180 && c.G < 60 && c.B < 60 }
	for line := range 2 {
		area := [4]float64{100, 60 + float64(line)*height/2, 60, height / 2}
		assert.Zero(t, before.count(area, red))
		assert.NotZero(t, drawn.count(area, red), "line %d", line)
	}
	all := [4]float64{100, 60, 200, height}
	emptied := e.call("doc.edit", map[string]any{"op": map[string]any{"type": "annot.update", "id": created[0], "text": " "}})
	assert.Equal(t, "INVALID", emptied["code"])
	assert.Equal(t, drawn.count(all, red), e.draw(2, 4)[0].count(all, red), "the text is still there")
	e.edit(map[string]any{"type": "annot.delete", "ids": created})
	assert.Zero(t, e.draw(2, 4)[0].count(all, red))
}

func TestACharacterNoFontHasIsNamedAndNotAccepted(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Text(1))
	const text = "a\U0010fffdb"
	layout := call(t, e.b, "textbox.layout", map[string]any{"text": text, "fontSize": 12, "width": 100, "seq": 1})
	assert.Equal(t, true, layout["ok"], layout)
	assert.Equal(t, "\U0010fffd", layout["missing"])
	assert.Greater(t, layout["height"], 10.0)
	add := func(text string) any {
		return e.call("doc.edit", map[string]any{"op": map[string]any{"type": "annot.add", "annots": []any{map[string]any{
			"page": e.page(0), "kind": "textbox", "rect": []any{10, 10, 100, 20}, "fontSize": 12, "color": "#000000", "text": text,
		}}}})["code"]
	}
	assert.Equal(t, "UNENCODABLE", add(text))
	assert.Equal(t, "TOOLARGE", add(strings.Repeat("😀", 1001)))
	assert.Empty(t, e.annots(0))

	long := map[string]any{"text": strings.Repeat("a", 10_001), "fontSize": 12, "width": 100}
	assert.Equal(t, "TOOLARGE", call(t, e.b, "textbox.layout", long)["code"])
	assert.Equal(t, "INVALID", call(t, e.b, "textbox.layout", map[string]any{"text": "a", "width": 100})["code"])
}

func TestBrowsingAllowsOnlyTheHighlightOfASelection(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Text(1))
	e.edit(map[string]any{"type": "meta.set", "title": "Edited"})
	e.mode("browse")
	assert.Equal(t, "BROWSE", e.markup("underline", 0, 57, 173, 300, 173)["code"])
	assert.Equal(t, "BROWSE", e.call("doc.edit", map[string]any{"op": map[string]any{"type": "meta.set", "title": "x"}})["code"])
	assert.Equal(t, "INVALID", e.markup("highlight", 0, 5, 5, 5, 5)["code"], "nothing selected")
	assert.Equal(t, "INVALID", e.markup("note", 0, 57, 173, 300, 173)["code"])
	require.Equal(t, true, e.markup("highlight", 0, 57, 173, 300, 173)["ok"])
	e.follow()
	e.change("doc.undo", nil)
	assert.Equal(t, "BROWSE", e.call("doc.undo", nil)["code"])
	e.change("doc.redo", nil)
	e.mode("edit")
	require.Equal(t, true, e.markup("strikeout", 0, 57, 190, 300, 190)["ok"])
	e.follow()
	assert.Len(t, e.annots(0), 2)
}

func TestBrowseModeRefusesEveryOperation(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Annotations())
	page, highlight := e.page(0), e.annots(0)[0].(map[string]any)["id"]
	file := writeFixture(t, "other.pdf", pdftest.Text(1))
	operations := map[string]map[string]any{
		"annot.add": {"annots": []any{map[string]any{
			"page": page, "kind": "highlight", "color": "#ffff00", "quads": []any{[]any{10, 10, 50, 10, 10, 20, 50, 20}},
		}}},
		"annot.update": {"id": highlight, "color": "#00ff00"},
		"annot.delete": {"ids": []any{highlight}},
		"annot.clear":  {},
		"pages.delete": {"pages": []any{page}},
		"pages.move":   {"pages": []any{page}, "before": nil},
		"pages.rotate": {"pages": []any{page}, "by": 90},
		"pages.insert": {"after": nil, "from": map[string]any{"kind": "file", "path": file}},
		"meta.set":     {"title": "new"},
	}
	e.mode("browse")
	annots, pages := e.annots(0), e.pages
	for name, op := range operations {
		op["type"] = name
		assert.Equal(t, "BROWSE", e.call("doc.edit", map[string]any{"op": op, "confirmSigned": true})["code"], name)
	}
	assert.Empty(t, e.docs)
	assert.Equal(t, annots, e.annots(0))

	// In edit mode each of them works, so the refusals above came from the mode.
	e.mode("edit")
	assert.Equal(t, pages, e.pages)
	for _, op := range operations {
		e.edit(op)
		e.change("doc.undo", nil)
	}
}

func TestBrowsingTakesChangesOfTheAnnotationARequestNames(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Annotations())
	one := e.annots(0)[0].(map[string]any)["id"]
	e.edit(map[string]any{"type": "annot.update", "id": one, "text": "While editing"})
	e.mode("browse")
	update := map[string]any{"type": "annot.update", "id": one, "text": "While reading"}
	assert.Equal(t, "BROWSE", e.call("doc.edit", map[string]any{"op": update})["code"], "without saying so")
	assert.Equal(t, "BROWSE", e.call("doc.edit", map[string]any{"op": update, "only": ""})["code"])
	all := len(e.annots(0))
	e.change("doc.edit", map[string]any{"op": update, "only": one})
	assert.Equal(t, "While reading", e.annots(0)[0].(map[string]any)["text"])
	e.change("doc.edit", map[string]any{"op": map[string]any{"type": "annot.delete", "ids": []any{one}}, "only": one})
	assert.Less(t, len(e.annots(0)), all)
	e.change("doc.undo", nil)
	e.change("doc.undo", nil)
	assert.Equal(t, "While editing", e.annots(0)[0].(map[string]any)["text"])
	assert.Equal(t, "BROWSE", e.call("doc.undo", nil)["code"], "the step before stays")
}

func TestOfTwoEditsAtTheSameMomentOneWins(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Text(1))
	for range 10 {
		var together sync.WaitGroup
		codes := make([]any, 2)
		for i := range codes {
			together.Go(func() { codes[i] = e.markup("highlight", 0, 57, 173, 300, 173)["code"] })
		}
		together.Wait()
		assert.ElementsMatch(t, []any{nil, "STALE"}, codes)
		e.follow()
	}
	assert.Len(t, e.annots(0), 10)
	missing := call(t, e.b, "doc.undo", map[string]any{"docId": e.docID})
	assert.Equal(t, "INVALID", missing["code"], "without baseRev")
}

// Top left, top right, bottom left, bottom right.
var quarters = []color.RGBA{{200, 0, 0, 255}, {0, 160, 0, 255}, {0, 0, 200, 255}, {220, 180, 0, 255}}

func quartered(width, height int) image.Image {
	picture := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			picture.Set(x, y, quarters[x*2/width+y*2/height*2])
		}
	}
	return picture
}

func encoded(t *testing.T, encode func(out *bytes.Buffer) error) []byte {
	t.Helper()
	var out bytes.Buffer
	require.NoError(t, encode(&out))
	return out.Bytes()
}

func inspection(kind string, pages int, restricted, protected bool) map[string]any {
	return map[string]any{"ok": true, "kind": kind, "pages": float64(pages), "restricted": restricted, "protected": protected}
}

func photo(t *testing.T, orientation byte) []byte {
	plain := encoded(t, func(out *bytes.Buffer) error {
		return jpeg.Encode(out, quartered(400, 200), &jpeg.Options{Quality: 95})
	})
	exif := append([]byte("Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00"), orientation, 0, 0, 0, 0, 0, 0)
	segment := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(exif) + 2)}, exif...)
	return append(segment, plain[2:]...)
}

// webp was made with cwebp from the same picture, 40 by 20, with EXIF orientation 6.
const webp = "UklGRngAAABXRUJQVlA4WAoAAAAIAAAAJwAAEwAAVlA4TDgAAAAvJ8AEAB8gEEjy5xlrIIEAIUKC/w5ZYsFkWPlfYc1/4E5yQE3ANAwmMYnJjrwIiOj/BJjDZmLYDEVYSUYaAAAATU0AKgAAAAgAAQESAAMAAAABAAYAAAAAAAA="

func TestAnInsertedPictureFillsAPageTheRightWayUp(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Mixed())
	fromWebP, err := base64.StdEncoding.DecodeString(webp)
	require.NoError(t, err)
	for _, c := range []struct {
		name  string
		data  []byte
		shown []int
	}{
		{"png", encoded(t, func(out *bytes.Buffer) error { return png.Encode(out, quartered(400, 200)) }), []int{0, 1, 2, 3}},
		{"tiff", encoded(t, func(out *bytes.Buffer) error { return tiff.Encode(out, quartered(400, 200), nil) }), []int{0, 1, 2, 3}},
		{"webp", fromWebP, []int{2, 0, 3, 1}},
		{"photo 1", photo(t, 1), []int{0, 1, 2, 3}},
		{"photo 2", photo(t, 2), []int{1, 0, 3, 2}},
		{"photo 3", photo(t, 3), []int{3, 2, 1, 0}},
		{"photo 4", photo(t, 4), []int{2, 3, 0, 1}},
		{"photo 5", photo(t, 5), []int{0, 2, 1, 3}},
		{"photo 6", photo(t, 6), []int{2, 0, 3, 1}},
		{"photo 7", photo(t, 7), []int{3, 1, 2, 0}},
		{"photo 8", photo(t, 8), []int{1, 3, 0, 2}},
		{"photo 9", photo(t, 9), []int{0, 1, 2, 3}},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := writeFixture(t, "misleading.pdf", c.data)
			inspected := call(t, e.b, "source.inspect", map[string]any{"path": path})
			assert.Equal(t, inspection("image", 1, false, false), inspected)
			created := e.insert(e.page(0), map[string]any{"kind": "file", "path": path})
			require.Equal(t, []any{e.page(1)}, created)
			height := 297.5
			if lyingDown := (c.shown[0]+c.shown[1])%2 == 0; lyingDown {
				height = 1190
			}
			size := e.size(1)
			assert.InDelta(t, 595, size[0], 0.01)
			assert.InDelta(t, height, size[1], 0.01)
			drawn := e.draw(1, 1)[0]
			for i, quarter := range c.shown {
				got := drawn.at(size[0]*(0.25+0.5*float64(i%2)), size[1]*(0.25+0.5*float64(i/2)))
				want := quarters[quarter]
				assert.InDelta(t, want.R, got.R, 4, "quarter %d", i)
				assert.InDelta(t, want.G, got.G, 4, "quarter %d", i)
				assert.InDelta(t, want.B, got.B, 4, "quarter %d", i)
			}
			e.change("doc.undo", nil)
		})
	}
	data := encoded(t, func(out *bytes.Buffer) error {
		return tiff.EncodeAll(out, []image.Image{quartered(40, 20), quartered(20, 40), quartered(30, 30)}, nil)
	})
	path := writeFixture(t, "scan.tif", data)
	assert.Equal(t, inspection("image", 3, false, false), call(t, e.b, "source.inspect", map[string]any{"path": path}))
	before := len(e.pages)
	require.Len(t, e.insert(e.page(0), map[string]any{"kind": "file", "path": path}), 3, "every page of a TIFF")
	require.Len(t, e.pages, before+3)
	for i, page := range e.draw(1, 1, 2, 3) {
		size := e.size(i + 1)
		assert.InDelta(t, []float64{0.5, 2, 1}[i], size[1]/size[0], 0.01)
		got := page.at(size[0]/4, size[1]/4)
		assert.InDelta(t, quarters[0].R, got.R, 2)
		assert.InDelta(t, quarters[0].B, got.B, 2)
	}

	settings, err := filepath.Glob(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "pdfcpu*"))
	require.NoError(t, err)
	assert.Empty(t, settings)
}

func TestPicturesOfEveryKindKeepTheirColors(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Text(1))
	add := func(path string) sheet {
		t.Helper()
		path, err := filepath.Abs(path)
		require.NoError(t, err)
		e.insert(e.page(0), map[string]any{"kind": "file", "path": path})
		return e.draw(1, 1)[0]
	}
	check := func(name string, drawn sheet, quarter int, want color.RGBA, within float64) {
		t.Helper()
		w, h := float64(drawn.Rect.Dx()), float64(drawn.Rect.Dy())
		got := drawn.at(w*(0.25+0.5*float64(quarter%2)), h*(0.25+0.5*float64(quarter/2)))
		assert.InDelta(t, want.R, got.R, within, "%s, quarter %d", name, quarter)
		assert.InDelta(t, want.G, got.G, within, "%s, quarter %d", name, quarter)
		assert.InDelta(t, want.B, got.B, within, "%s, quarter %d", name, quarter)
	}
	for name, within := range map[string]float64{
		"rgb.jpg": 6, "jpeg.tif": 6, "cmyk.tif": 6,
		"lossy.webp": 6, "cmyk.jpg": 85, // PDFium mixes inks its own way
	} {
		drawn := add(filepath.Join("testdata", name))
		for i, want := range quarters {
			check(name, drawn, i, want, within)
		}
	}
	white, black := color.RGBA{255, 255, 255, 255}, color.RGBA{0, 0, 0, 255}
	for _, name := range []string{"fax-white-is-zero.tif", "fax-black-is-zero.tif"} {
		drawn := add(filepath.Join("testdata", name))
		for i, want := range []color.RGBA{black, white, white, black} {
			check(name, drawn, i, want, 0)
		}
	}
	drawn := add(filepath.Join("testdata", "see-through.webp"))
	check("see-through.webp", drawn, 0, quarters[0], 6)
	check("see-through.webp", drawn, 3, white, 0)

	deep := image.NewNRGBA64(image.Rect(0, 0, 40, 20))
	indexed := image.NewPaletted(image.Rect(0, 0, 40, 20), color.Palette{quarters[0], color.NRGBA{0, 0, 200, 128}, color.Transparent})
	gray := image.NewGray16(image.Rect(0, 0, 40, 20))
	for y := range 20 {
		for x := range 40 {
			deep.SetNRGBA64(x, y, color.NRGBA64{0xc8c8, 0, 0, uint16(0xffff * (1 - x/20))})
			indexed.SetColorIndex(x, y, uint8(x/20+y/10))
			gray.SetGray16(x, y, color.Gray16{0x7fff})
		}
	}
	for name, picture := range map[string]image.Image{"16 bit": deep, "indexed": indexed, "16 bit gray": gray} {
		drawn := add(writeFixture(t, "picture.png", encoded(t, func(out *bytes.Buffer) error { return png.Encode(out, picture) })))
		switch picture {
		case deep:
			check(name, drawn, 0, quarters[0], 2)
			check(name, drawn, 1, white, 0)
		case indexed:
			check(name, drawn, 0, quarters[0], 2)
			check(name, drawn, 1, color.RGBA{127, 127, 227, 255}, 3)
			check(name, drawn, 3, white, 0)
		default:
			check(name, drawn, 0, color.RGBA{127, 127, 127, 255}, 2)
		}
	}
}

func TestPagesOfAnotherFileAndBlankOnesComeInOrder(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Annotations())
	path := writeFixture(t, "mixed.png", pdftest.Mixed())
	assert.Equal(t, inspection("pdf", 9, false, false), call(t, e.b, "source.inspect", map[string]any{"path": path}))
	first, second := e.page(0), e.page(1)
	created := e.insert(first, map[string]any{"kind": "file", "path": path, "range": "9,1-2"})
	require.Len(t, created, 3)
	assert.Equal(t, []any{first, created[0], created[1], created[2], second},
		[]any{e.page(0), e.page(1), e.page(2), e.page(3), e.page(4)})
	assert.Equal(t, [][2]float64{{620, 440}, {595, 842}, {792, 612}}, [][2]float64{e.size(1), e.size(2), e.size(3)})
	for i, page := range e.draw(1, 1, 2, 3) {
		assert.NotZero(t, page.count([4]float64{0, 0, 40, 40}, colored), "page %d", i)
	}

	blank := e.insert(created[2], map[string]any{"kind": "blank"})
	assert.Equal(t, blank[0], e.page(4))
	assert.Equal(t, [2]float64{792, 612}, e.size(4))
	assert.Zero(t, e.draw(1, 4)[0].count([4]float64{0, 0, 792, 612}, inked))
	e.insert(nil, map[string]any{"kind": "blank"})
	assert.InDelta(t, 595.28, e.size(0)[0], 0.01)

	reviewed := writeFixture(t, "reviewed.pdf", pdftest.Annotations())
	e.insert(e.page(0), map[string]any{"kind": "file", "path": reviewed, "range": "1,1"})
	annots := e.annots(1)
	require.Len(t, annots, 5)
	original := e.draw(1, 2)[0]
	e.edit(map[string]any{"type": "annot.delete", "ids": []any{annots[2].(map[string]any)["id"]}})
	stamp := [4]float64{60, 242, 120, 40}
	pages := e.draw(1, 1, 2)
	assert.Zero(t, pages[0].count(stamp, inked))
	assert.Equal(t, original.Pix, pages[1].Pix)
	assert.Len(t, e.annots(2), 5)
}

func TestAProtectedFileIsInsertedWithItsPassword(t *testing.T) {
	b := startBackend(t)
	logFile := filepath.Join(t.TempDir(), "log")
	require.NoError(t, log.SetLogFile(logFile))
	log.SetLevel("debug")
	t.Cleanup(func() {
		log.SetLevel("info")
		_ = log.SetLogFile("")
	})
	e := edited(t, b, pdftest.Text(1))
	path := writeFixture(t, "secret.pdf", pdftest.Password())
	from := map[string]any{"kind": "file", "path": path}
	op := map[string]any{"op": map[string]any{"type": "pages.insert", "after": nil, "from": from}}
	assert.Equal(t, "PASSWORD", call(t, b, "source.inspect", from)["code"])
	assert.Equal(t, "PASSWORD", e.call("doc.edit", op)["code"])
	from["password"] = "wr0ng-passw0rd"
	assert.Equal(t, "PASSWORD", e.call("doc.edit", op)["code"])
	from["password"] = pdftest.UserPassword
	assert.Equal(t, inspection("pdf", 3, false, true), call(t, b, "source.inspect", from))
	locked := map[string]any{"path": writeFixture(t, "locked.pdf", pdftest.Locked())}
	assert.Equal(t, inspection("pdf", 3, true, false), call(t, b, "source.inspect", locked))
	locked["password"] = pdftest.OwnerPassword
	assert.Equal(t, inspection("pdf", 3, false, false), call(t, b, "source.inspect", locked))
	assert.Len(t, e.insert(nil, from), 3)
	assert.NotZero(t, e.draw(1, 0)[0].count([4]float64{56, 40, 300, 100}, inked))
	logged, err := os.ReadFile(logFile)
	require.NoError(t, err)
	assert.NotContains(t, string(logged), "wr0ng")
	assert.NotContains(t, string(logged), pdftest.UserPassword)
}

// claims is a PNG header without a picture.
func claims(width, height uint32) []byte {
	head := binary.BigEndian.AppendUint32([]byte("IHDR"), width)
	head = append(binary.BigEndian.AppendUint32(head, height), 8, 2, 0, 0, 0)
	data := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0d"), head...)
	return binary.BigEndian.AppendUint32(data, crc32.ChecksumIEEE(head))
}

func TestARefusedChangeLeavesTheDocumentAlone(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Text(1))
	whole := encoded(t, func(out *bytes.Buffer) error { return png.Encode(out, quartered(400, 200)) })
	for name, c := range map[string]struct {
		data []byte
		code string
	}{
		"a text file":               {[]byte("just some words"), "NOTPDF"},
		"an empty file":             {nil, "NOTPDF"},
		"a huge claimed size":       {claims(50_000, 50_000), "TOOLARGE"},
		"a claimed size overflows":  {claims(1<<31-1, 1<<31-1), "DAMAGED"},
		"a header without picture":  {claims(100, 100), "DAMAGED"},
		"a photo cut off":           {photo(t, 1)[:3000], "DAMAGED"},
		"a picture cut off":         {whole[:len(whole)/2], "DAMAGED"},
		"a JPEG that ends at once":  {[]byte("\xff\xd8\xff\xe1\x00\x10Exif\x00\x00MM"), "DAMAGED"},
		"a WebP that ends at once":  {[]byte("RIFF\xff\xff\xff\xffWEBPVP8L"), "DAMAGED"},
		"a damaged PDF":             {pdftest.CutOff(), "DAMAGED"},
		"a PDF with too many pages": {pdftest.ManyPages(), "TOOMANY"},
	} {
		op := map[string]any{"type": "pages.insert", "after": nil, "from": map[string]any{
			"kind": "file", "path": writeFixture(t, "picture.png", c.data),
		}}
		assert.Equal(t, c.code, e.call("doc.edit", map[string]any{"op": op})["code"], name)
	}
	insert := func(from map[string]any) any {
		return e.call("doc.edit", map[string]any{"op": map[string]any{"type": "pages.insert", "after": nil, "from": from}})["code"]
	}
	assert.Equal(t, "NOTPDF", insert(map[string]any{"kind": "file", "path": t.TempDir()}))
	assert.Equal(t, "NOTFOUND", insert(map[string]any{"kind": "file", "path": "/nonexistent.png"}))
	assert.Equal(t, "INVALID", insert(map[string]any{"kind": "file", "path": "relative.png"}))
	assert.Equal(t, "INVALID", insert(map[string]any{"kind": "file", "path": writeFixture(t, "a.pdf", pdftest.Text(2)), "range": "3"}))
	assert.Equal(t, "INVALID", call(t, e.b, "source.inspect", nil)["code"])
	all := map[string]any{"type": "pages.delete", "pages": []any{e.page(0)}}
	assert.Equal(t, "LASTPAGE", e.call("doc.edit", map[string]any{"op": all})["code"])

	assert.Empty(t, e.docs)
	assert.Len(t, e.pages, 1)
	e.edit(map[string]any{"type": "meta.set", "title": "still at the same revision"})
}

func TestAsianTextWithoutItsFontIsDrawn(t *testing.T) {
	found := false
	for _, root := range []string{"/usr/share/fonts", "/usr/local/share/fonts"} {
		_ = filepath.WalkDir(root, func(path string, _ os.DirEntry, _ error) error {
			found = found || strings.Contains(strings.ToLower(filepath.Base(path)), "cjk")
			return nil
		})
	}
	if !found {
		pdftest.Missing(t, "a CJK font")
	}
	var file bytes.Buffer
	file.WriteString("%PDF-1.7\n")
	var offsets []int
	object := func(format string, args ...any) {
		offsets = append(offsets, file.Len())
		fmt.Fprintf(&file, "%d 0 obj\n%s\nendobj\n", len(offsets), fmt.Sprintf(format, args...))
	}
	scripts := []struct{ font, encoding, ordering, text string }{
		{"HeiseiMin-W3", "UniJIS-UCS2-H", "Japan1", "65E5672C8A9E"},
		{"STSong-Light", "UniGB-UCS2-H", "GB1", "4E2D65878BD5"},
		{"MSung-Light", "UniCNS-UCS2-H", "CNS1", "4E2D6587570B"},
		{"HYSMyeongJo-Medium", "UniKS-UCS2-H", "Korea1", "D55CAD6DC5B4"},
	}
	object("<</Type/Catalog/Pages 2 0 R>>")
	object("<</Type/Pages/Count 1/Kids[3 0 R]>>")
	object("<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 400]/Contents 4 0 R/Resources<</Font<</F0 5 0 R/F1 8 0 R/F2 11 0 R/F3 14 0 R>>>>>>")
	content := ""
	for i, s := range scripts {
		content += fmt.Sprintf("BT /F%d 40 Tf 20 %d Td <%s> Tj ET\n", i, 330-i*100, s.text)
	}
	object("<</Length %d>>\nstream\n%s\nendstream", len(content), content)
	for _, s := range scripts {
		n := len(offsets) + 1
		object("<</Type/Font/Subtype/Type0/BaseFont/%s/Encoding/%s/DescendantFonts[%d 0 R]>>", s.font, s.encoding, n+1)
		object("<</Type/Font/Subtype/CIDFontType0/BaseFont/%s/CIDSystemInfo<</Registry(Adobe)/Ordering(%s)/Supplement 2>>/DW 1000/FontDescriptor %d 0 R>>", s.font, s.ordering, n+2)
		object("<</Type/FontDescriptor/FontName/%s/Flags 6/FontBBox[0 -200 1000 900]/ItalicAngle 0/Ascent 800/Descent -200/CapHeight 700/StemV 80>>", s.font)
	}
	start := file.Len()
	fmt.Fprintf(&file, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&file, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&file, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, start)

	page := edited(t, startBackend(t), file.Bytes()).draw(1, 0)[0]
	for i, s := range scripts {
		assert.Greater(t, page.count([4]float64{20, float64(30 + i*100), 120, 50}, inked), 300, s.ordering)
	}
}

// What would make it slow is assembling the file anew, reading other pages or drawing more than the one that is asked for.
func TestAnEditIsOnScreenAtOnce(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Text(500))
	e.draw(1.5, 200)
	store := storeOf(t, e.b)
	read, assembled := &atomic.Int64{}, &atomic.Int64{}
	store.Engine = assembling{boxes{store.Engine, read}, assembled}
	for i := range 15 {
		e.edit(map[string]any{"type": "annot.add", "annots": []any{map[string]any{
			"page": e.page(200), "kind": "ink", "color": "#ff0000", "width": 2,
			"strokes": []any{[]any{100, 100 + i*20, 300, 110 + i*20}},
		}}})
		page := e.pages[200].([]any)
		e.look(1.5, []any{map[string]any{"page": page[0], "rev": page[3], "tiles": [][2]int{{0, 0}}}})
		images := next(t, e.images)["images"].([]any)
		require.Len(t, images, 1)
		assert.Equal(t, page[0], images[0].(map[string]any)["page"])
	}
	assert.Zero(t, assembled.Load(), "the file is not put together for an edit")
	assert.LessOrEqual(t, read.Load(), int64(15), "pages read for 15 edits")
}

type assembling struct {
	engine.Engine
	count *atomic.Int64
}

func (e assembling) Assemble(ctx context.Context, plan engine.Assembly, w io.Writer) error {
	e.count.Add(1)
	return e.Engine.Assemble(ctx, plan, w)
}

func TestClearingADocumentIsOneStepAndCounts(t *testing.T) {
	e := edited(t, startBackend(t), pdftest.Annotations())
	ink := map[string]any{"page": e.page(1), "kind": "ink", "color": "#000000", "width": 2, "strokes": []any{[]any{10, 10, 90, 90}}}
	e.edit(map[string]any{"type": "annot.add", "annots": []any{ink, ink}})
	counts := func() any {
		answer := e.call("annots.count", nil)
		require.Equal(t, true, answer["ok"], answer)
		return answer["counts"]
	}
	all := map[string]any{
		e.page(0): map[string]any{"highlight": 1.0, "note": 1.0, "other": 2.0},
		e.page(1): map[string]any{"ink": 2.0},
	}
	assert.Equal(t, all, counts())
	before := e.draw(1, 0, 1)

	answer := e.change("doc.edit", map[string]any{"op": map[string]any{"type": "annot.clear", "kind": "ink"}})
	assert.EqualValues(t, 2, answer["removed"])
	assert.Empty(t, e.annots(1))
	assert.Len(t, e.annots(0), 5)

	answer = e.change("doc.edit", map[string]any{"op": map[string]any{"type": "annot.clear"}})
	assert.EqualValues(t, 4, answer["removed"])
	assert.Empty(t, e.annots(0))
	assert.Equal(t, map[string]any{}, counts())
	assert.Zero(t, e.draw(1, 0)[0].count([4]float64{60, 242, 120, 40}, inked), "the stamp is off the page")

	answer = e.call("doc.edit", map[string]any{"op": map[string]any{"type": "annot.clear"}})
	assert.Equal(t, true, answer["ok"])
	assert.EqualValues(t, 0, answer["removed"])
	assert.EqualValues(t, e.rev, answer["rev"], "nothing happened")

	e.change("doc.undo", nil)
	e.change("doc.undo", nil)
	assert.Equal(t, all, counts())
	for i, page := range e.draw(1, 0, 1) {
		assert.Equal(t, before[i].Pix, page.Pix)
	}
}
