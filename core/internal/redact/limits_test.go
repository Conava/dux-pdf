package redact

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// limited ends after an amount of work, since the work asks it every 4096 steps whether to go on.
type limited struct {
	context.Context
	left int
}

func (l *limited) Err() error {
	if l.left -= 1 << 12; l.left < 0 {
		return context.DeadlineExceeded
	}
	return nil
}

func inMemory(objects map[int]any, pages int, content string, list func(page int) Dict) Document {
	d := Document{Size: 10_000, Object: func(ref Ref) (any, error) { return objects[ref.Number], nil }}
	for page := range pages {
		d.Pages = append(d.Pages, Showing{Contents: &Stream{Dict{}, []byte(content)}, Resources: list(page)})
	}
	return d
}

// drawnLetters is a font for a to h, all with this drawing.
func drawnLetters(drawing Ref, resources any) Dict {
	names, procs, widths := Array{97.0}, Dict{}, Array{}
	for c := 'a'; c <= 'h'; c++ {
		names, widths, procs[Name(c)] = append(names, Name(c)), append(widths, 9.0), drawing
	}
	return Dict{
		"Type": Name("Font"), "Subtype": Name("Type3"), "FontMatrix": Array{.01, 0.0, 0.0, .01, 0.0, 0.0}, "FirstChar": 97.0, "LastChar": 104.0,
		"Widths": widths, "Encoding": Dict{"Differences": names}, "CharProcs": procs, "Resources": resources,
	}
}

func TestFontsThatShowEachOtherTakeLittleWork(t *testing.T) {
	const work = 1_000_000
	helvetica := Dict{"Type": Name("Font"), "Subtype": Name("Type1"), "BaseFont": Name("Helvetica")}
	// Each drawing shows all letters of two fonts, so without a memory there would be 16 times as many with each level.
	levels := func(count int, inList, circle bool) Document {
		objects, fonts := map[int]any{}, Dict{}
		for i := range count {
			next := i + 1
			if circle {
				next %= count
			}
			objects[100+i] = &Stream{Dict{}, fmt.Appendf(nil, "9 0 d0 BT /L%d 9 Tf (abcdefgh) Tj /M%d 9 Tf (abcdefgh) Tj ET", next, next)}
			for at, kind := range []string{"L", "M"} {
				name, font := Name(fmt.Sprint(kind, i)), drawnLetters(Ref{100 + i, 0}, nil)
				if fonts[name] = font; !inList {
					objects[10+2*i+at], fonts[name] = font, Ref{10 + 2*i + at, 0}
				}
			}
		}
		fonts[Name(fmt.Sprint("L", count))], fonts[Name(fmt.Sprint("M", count))] = helvetica, helvetica
		return inMemory(objects, 1, "BT /L0 9 Tf (abcdefgh) Tj ET", func(int) Dict { return Dict{"Font": fonts} })
	}
	itself := func(content string) Document {
		objects := map[int]any{5: &Stream{Dict{}, []byte("9 0 d0 BT /T 9 Tf (a) Tj ET")}}
		objects[4] = drawnLetters(Ref{5, 0}, Dict{"Font": Dict{"T": Ref{4, 0}}})
		return inMemory(objects, 1, content, func(int) Dict { return Dict{"Font": Dict{"T": Ref{4, 0}}} })
	}
	for name, test := range map[string]struct {
		document Document
		refused  bool
	}{
		"levels of fonts":                    {levels(7, false, false), false},
		"levels of fonts written in a list":  {levels(7, true, false), false},
		"more levels than allowed":           {levels(40, false, false), true},
		"a circle":                           {levels(3, false, true), true},
		"a circle of fonts written in lists": {levels(3, true, true), true},
		"a font that shows itself":           {itself("BT /T 9 Tf (a) Tj ET"), true},
		"the same in content with an error":  {itself("BT /T 9 Tf (a) Tj ET )"), true},
	} {
		_, err := See(&limited{t.Context(), work}, test.document, false)
		_, errRenew := Renew(&limited{t.Context(), work}, test.document)
		if test.refused {
			assert.ErrorIs(t, err, ErrUnsure, name)
			assert.ErrorIs(t, errRenew, ErrUnsure, name)
			continue
		}
		assert.NoError(t, err, name)
		assert.NoError(t, errRenew, name)
	}
}

func TestPagesWithTheSameListShareTheDrawings(t *testing.T) {
	drawing := "9 0 d0 /X Do " + strings.Repeat("1 2 m ", 1000)
	image := &Stream{Dict{"Subtype": Name("Image"), "Width": 1.0, "Height": 1.0, "ImageMask": true, "BitsPerComponent": 1.0}, []byte("a")}
	objects := map[int]any{4: drawnLetters(Ref{5, 0}, nil), 5: &Stream{Dict{}, []byte(drawing)}, 7: image}
	d := inMemory(objects, 500, "BT /T 9 Tf (abcdefgh) Tj ET", func(int) Dict {
		return Dict{"Font": Dict{"T": Ref{4, 0}}, "XObject": Dict{"X": Ref{7, 0}}}
	})
	const work = 1_000_000 // one time for each page would be 12 million
	_, err := See(&limited{t.Context(), work}, d, false)
	require.NoError(t, err)
	_, err = Renew(&limited{t.Context(), work}, d)
	require.NoError(t, err)
}

func TestManyNamesTakeLittle(t *testing.T) {
	objects := map[int]any{4: drawnLetters(Ref{5, 0}, nil), 5: &Stream{Dict{}, append([]byte("9 0 d0 ) "), bytes.Repeat([]byte("/a"), 1<<19)...)}}
	unreadable := inMemory(objects, 1, "BT /T 9 Tf (a) Tj ET", func(int) Dict { return Dict{"Font": Dict{"T": Ref{4, 0}}} })
	assert.Less(t, testing.AllocsPerRun(1, func() {
		_, err := Renew(t.Context(), unreadable)
		assert.NoError(t, err)
	}), 100_000.0, "each name is kept")

	var asked strings.Builder
	for i := range 20_000 {
		fmt.Fprintf(&asked, "/N%d gs ", i)
	}
	objects = map[int]any{5: &Stream{Dict{"Subtype": Name("Form"), "Resources": Dict{}}, []byte(asked.String())}}
	lacking := inMemory(objects, 1, "/F Do", func(int) Dict { return Dict{"XObject": Dict{"F": Ref{5, 0}}} })
	_, err := Renew(&limited{t.Context(), 2_000_000}, lacking)
	assert.NoError(t, err)
}
