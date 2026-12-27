// Package typeset turns text in any script into outlines, so it looks the same in viewers that don't have the fonts. It
// also gives PDFium access to the system's fonts.
package typeset

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/Conava/dux-pdf/core/internal/appname"
	"github.com/duxlabs-dev/dux-go/paths"
	textbidi "github.com/go-text/typesetting/bidi"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/segmenter"
	"github.com/go-text/typesetting/shaping"
)

const (
	MaxRunes = 10_000

	minSize        = 0.01
	maxSize        = 10_000
	maxWidth       = 1e6
	maxKept        = 1000
	maxKeptOutline = 32 << 20

	// Looking through the font folders for a character nobody has takes longer than the layout.
	scanInterval = 3 * time.Second
)

var ErrTooLong = errors.New("text is too long for a text box")

// Result is shared, so its slices must not be modified.
type Result struct {
	// Path is PDF drawing code in the current fill color. The origin is the top left corner of the box and y grows
	// upwards, so everything is drawn below 0.
	Path     []byte
	Pictures []Picture
	// Bounds is left, bottom, right, top of what is drawn, since letters can stick out of their lines. It is zero when
	// there is nothing to see.
	Bounds [4]float64
	// Width is how far the longest line reaches from its start, without the spaces at its end.
	Width  float64
	Height float64
	// Family is the main font, the one for Latin text.
	Family string
	// Families starts with the main font, even if nothing in the text needs it, and ends with the emoji font. In that
	// order Qt picks the same ones.
	Families []string
}

// X and Y are the lower left corner, in the coordinates of Path. Equal pictures share the same PNG slice.
type Picture struct {
	PNG        []byte
	X, Y, W, H float64
}

type MissingError struct{ Char rune }

func (e *MissingError) Error() string { return fmt.Sprintf("no font has the character %q", e.Char) }

var system = sync.OnceValue(func() *typesetter {
	var lang string
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if lang = os.Getenv(name); lang != "" {
			break
		}
	}
	return newTypesetter(systemFolders, filepath.Join(paths.XDGCacheHome(), appname.Name, "fonts"), lang)
})

// Layout takes points. It is safe for concurrent use. The first call reads the list of installed fonts.
func Layout(text string, size, width float64) (Result, error) {
	return LayoutAligned(text, size, width, Auto)
}

type Align int

const (
	Auto Align = iota // each paragraph starts at the side its script starts at
	Left
	Center
	Right
)

// LayoutAligned is Layout with every line at the same side.
func LayoutAligned(text string, size, width float64, align Align) (Result, error) {
	return system().layoutAligned(box{text, size, width, align})
}

// Trim waits for a Layout that is running. The next one loads the fonts again.
func Trim() { system().trim() }

type box struct {
	text        string
	size, width float64
	align       Align
}

type kept struct {
	box
	Result
}

type typesetter struct {
	folders func() []string
	index   string
	lang    string

	mu      sync.Mutex
	files   []indexedFile
	scanned time.Time
	fonts   *catalog
	recent  []kept // oldest first
	names   map[rune]string
	// using is the font go-text is working with, the one to drop when it turns out to be damaged.
	using *family
	// Emoji pictures are chosen to be sharp at this many pixels per font size.
	pixels float64
	// usable has the number of pixels of the emoji pictures checked so far, 0 for unusable ones. The key is the first
	// byte of the picture in the font.
	usable       map[*byte]int
	painted      map[paintedGlyph]painting
	paintedBytes int
	// work is what painting emoji has taken for the box being laid out.
	work int
	// points is what decoding the outlines for it has taken.
	points int

	bidi      textbidi.Paragraph
	segmenter segmenter.Segmenter
	scripts   shaping.Segmenter
	shaper    shaping.HarfbuzzShaper
}

// locale is a name like ja_JP.UTF-8.
func newTypesetter(folders func() []string, index, locale string) *typesetter {
	lang, _, _ := strings.Cut(locale, ".")
	return &typesetter{folders: folders, index: index, lang: string(language.NewLanguage(lang)), names: map[rune]string{}, usable: map[*byte]int{}, painted: map[paintedGlyph]painting{}}
}

func (t *typesetter) layout(text string, size, width float64) (Result, error) {
	return t.layoutAligned(box{text, size, width, Auto})
}

func (t *typesetter) layoutAligned(b box) (Result, error) {
	// Written so that NaN fails too.
	if !(b.size >= minSize && b.size <= maxSize && b.width > 0 && b.width <= maxWidth) {
		return Result{}, fmt.Errorf("text box of size %v and width %v", b.size, b.width)
	}
	if utf8.RuneCountInString(b.text) > MaxRunes {
		return Result{}, ErrTooLong
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	if i := slices.IndexFunc(t.recent, func(k kept) bool { return k.box == b }); i >= 0 {
		k := t.recent[i]
		t.recent = append(slices.Delete(t.recent, i, i+1), k)
		return k.Result, nil
	}
	for {
		var r Result
		err := guard(func() (err error) {
			r, err = t.build(b)
			return err
		})
		if err == nil {
			t.keep(kept{b, r})
		}
		if !errors.Is(err, errDamaged) || t.using == nil || t.using == t.fonts.builtIn {
			return r, err
		}
		t.using.drop(err)
		t.shaper = shaping.HarfbuzzShaper{}
	}
}

var errDamaged = errors.New("damaged font")

// go-text panics over some damaged fonts, and that must not take unsaved documents with it.
func guard(read func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("%w: %v", errDamaged, p)
		}
	}()
	return read()
}

func (t *typesetter) build(b box) (r Result, err error) {
	t.using, t.work, t.points = nil, 0, 0
	if t.paintedBytes > maxPaintedBytes {
		t.forgetPictures()
	}
	t.pixels = b.size * 300 / 72
	lines, height, err := t.arrange(b.text, b.width/b.size*em)
	if missing := (*MissingError)(nil); errors.As(err, &missing) && time.Since(t.scanned) >= scanInterval && t.updateFonts() {
		lines, height, err = t.arrange(b.text, b.width/b.size*em)
	}
	if t.work > maxLayoutWork {
		return Result{}, ErrTooManyPictures
	}
	if t.points > maxLayoutPoints {
		return Result{}, ErrTooLong
	}
	if err != nil {
		return Result{}, err
	}
	longest := 0.0
	for i := range lines {
		lines[i].alignTo(b.align, b.width/b.size*em)
		longest = max(longest, lines[i].width)
	}
	pictures, err := t.placePictures(lines, b.size)
	if err != nil {
		return Result{}, err
	}
	path, bounds, err := t.draw(lines, b.size)
	if err != nil {
		return Result{}, err
	}
	for _, p := range pictures {
		bounds.add(p.X, p.Y, p.X+p.W, p.Y+p.H)
	}
	if bounds.empty() {
		bounds = extent{}
	}
	r = Result{Path: path, Pictures: pictures, Bounds: bounds, Width: longest * b.size / em, Height: height * b.size / em, Family: t.mainFont().name}
	r.Families = []string{r.Family}
	addFonts := func(glyphs []glyph) {
		for _, g := range glyphs {
			if !slices.Contains(r.Families, g.font.name) {
				r.Families = append(r.Families, g.font.name)
			}
		}
	}
	for _, l := range lines {
		addFonts(l.glyphs)
	}
	for _, l := range lines {
		addFonts(l.pictures)
	}
	return r, nil
}

func (t *typesetter) face(f *family) *font.Face {
	t.using = f
	return f.load()
}

func (t *typesetter) trim() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fonts != nil {
		for _, f := range t.fonts.families {
			f.face = nil
			if f.unread {
				f.broken, f.unread = false, false
			}
		}
	}
	t.recent, t.using = nil, nil
	t.shaper, t.scripts = shaping.HarfbuzzShaper{}, shaping.Segmenter{}
	t.forgetPictures()
	clear(t.names)
}

func (t *typesetter) forgetPictures() {
	clear(t.usable)
	clear(t.painted)
	t.paintedBytes = 0
}

func (t *typesetter) keep(k kept) {
	t.recent = append(t.recent, k)
	total := 0
	for i, k := range slices.Backward(t.recent) {
		total += len(k.Path) + len(k.Pictures)*int(unsafe.Sizeof(Picture{}))
		if len(t.recent)-i > maxKept || total > maxKeptOutline {
			t.recent = slices.Delete(t.recent, 0, i+1)
			return
		}
	}
}

func (t *typesetter) updateFonts() bool {
	files, changed := scan(t.folders(), t.files)
	t.files, t.scanned = files, time.Now()
	if !changed {
		return false
	}
	t.fonts, t.recent = newCatalog(files), nil
	// These hold on to the old fonts.
	t.shaper = shaping.HarfbuzzShaper{}
	t.forgetPictures()
	writeIndex(t.index, files)
	return true
}

func (t *typesetter) mainFont() *family {
	if t.fonts == nil {
		t.files = readIndex(t.index)
		if !t.updateFonts() {
			t.fonts = newCatalog(t.files)
		}
	}
	for _, f := range t.fonts.rank("Latin") {
		if t.draws(f, 'a') {
			return f
		}
	}
	return t.fonts.builtIn
}
