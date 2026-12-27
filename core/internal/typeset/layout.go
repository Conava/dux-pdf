package typeset

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	textbidi "github.com/go-text/typesetting/bidi"
	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/harfbuzz"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/unicode/bidi"
)

// Lengths in this file are in thousandths of the font size. Text is shaped at a size of 100, because
// the shaper rounds sizes to whole numbers and larger ones could overflow in very long lines.
const (
	em        = 1000
	shapeSize = 100
	perFixed  = em / float64(shapeSize*64)

	maxOutline = 64 << 20
	// What decoding the outlines of one box may take. Text in sound fonts stays far below.
	maxLayoutPoints = 1 << 24
)

type glyph struct {
	font    *family
	id      font.GID
	x, y    float64
	cluster int
	char    rune
}

type line struct {
	glyphs   []glyph // from left to right
	pictures []glyph
	start    float64
	width    float64
	baseline float64 // below the top of the box
}

// alignTo leaves a line that is too long at the left edge.
func (l *line) alignTo(align Align, width float64) {
	if align == Auto {
		return
	}
	by := max(0, width-l.width)*float64(align-Left)/2 - l.start
	for _, glyphs := range [][]glyph{l.glyphs, l.pictures} {
		for i := range glyphs {
			glyphs[i].x += by
		}
	}
	l.start += by
}

type item struct {
	start, end int
	level      int8 // odd is right to left
	font       *family
	emoji      bool
	input      shaping.Input
	glyphs     []shaping.Glyph
	rise, drop float64
}

type paragraph struct {
	text    []rune
	rtl     bool
	items   []item
	advance []float64 // of the glyphs that start at a character
	// word and char say whether a line may start at a character, char only when a word is too long.
	word, char []bool
}

func clean(text string) []string {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n", "\t", "    ").Replace(text)
	text = strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
	return strings.Split(text, "\n")
}

// Kana means Japanese, hangul Korean, bopomofo Taiwanese. Otherwise the system language counts, and Simplified Chinese
// is the default.
func hanRegion(text, lang string) string {
	region := ""
	for _, r := range text {
		switch {
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			return "ja"
		case unicode.Is(unicode.Hangul, r):
			region = "ko"
		case region == "" && unicode.Is(unicode.Bopomofo, r):
			region = "zh-tw"
		}
	}
	switch {
	case region != "":
		return region
	case strings.HasPrefix(lang, "ja"), strings.HasPrefix(lang, "ko"):
		return lang[:2]
	case strings.HasPrefix(lang, "zh-hk"), strings.HasPrefix(lang, "zh-mo"):
		return "zh-hk"
	case strings.HasPrefix(lang, "zh-tw"), strings.HasPrefix(lang, "zh-hant"):
		return "zh-tw"
	}
	return "zh-cn"
}

func isHan(script language.Script) bool {
	switch script {
	case language.Han, language.Hiragana, language.Katakana, language.Hangul, language.Bopomofo:
		return true
	}
	return false
}

func (t *typesetter) arrange(text string, width float64) (lines []line, height float64, err error) {
	base := t.mainFont()
	t.using = base
	rise, drop := extents(base.face)
	region := hanRegion(text, t.lang)
	for _, s := range clean(text) {
		p, err := t.shape([]rune(s), base, region)
		if err != nil {
			return nil, 0, err
		}
		for start := 0; ; {
			end := p.lineEnd(start, width)
			rise, drop := p.extents(start, end, rise, drop)
			l := p.line(start, end, width)
			l.baseline = height + rise
			height += rise + drop
			lines = append(lines, l)
			if start = end; start >= len(p.text) {
				break
			}
		}
	}
	return lines, height, nil
}

func extents(face *font.Face) (rise, drop float64) {
	e, _ := face.FontHExtents()
	scale := em / float64(face.Upem())
	rise, drop = float64(e.Ascender)*scale, -float64(e.Descender)*scale
	if rise+drop <= 0 {
		return 0.8 * em, 0.2 * em
	}
	return rise, drop
}

// As in Qt, a line is at least as high as the main font, unless it has nothing but emoji.
func (p *paragraph) extents(start, end int, mainRise, mainDrop float64) (rise, drop float64) {
	text := start == end
	for _, it := range p.between(start, end) {
		rise, drop = max(rise, it.rise), max(drop, it.drop)
		text = text || !it.emoji
	}
	if text {
		rise, drop = max(rise, mainRise), max(drop, mainDrop)
	}
	return rise, drop
}

func (p *paragraph) between(start, end int) []item {
	first := sort.Search(len(p.items), func(i int) bool { return p.items[i].end > start })
	last := sort.Search(len(p.items), func(i int) bool { return p.items[i].start >= end })
	return p.items[first:max(first, last)]
}

func (t *typesetter) shape(text []rune, base *family, region string) (*paragraph, error) {
	n := len(text)
	p := &paragraph{text: text, rtl: startsRightToLeft(text), advance: make([]float64, n), word: make([]bool, n+1), char: make([]bool, n+1)}
	if n == 0 {
		return p, nil
	}
	t.segmenter.Init(text)
	for it := t.segmenter.LineIterator(); it.Next(); {
		p.word[it.Line().Offset] = true
	}
	for it := t.segmenter.GraphemeIterator(); it.Next(); {
		p.char[it.Grapheme().Offset] = true
	}
	lang := language.Language(t.lang)
	if slices.ContainsFunc(text, func(r rune) bool { return isHan(language.LookupScript(r)) }) {
		lang = language.Language(region)
	}
	dir := di.DirectionLTR
	if p.rtl {
		dir = di.DirectionRTL
	}
	levels := t.levels(text, p.rtl)
	t.using = base
	// shown is what gets shaped: text, with a box for each emoji that no font can draw.
	shown := text
	input := shaping.Input{Text: text, RunEnd: n, Direction: dir, Size: fixed.I(shapeSize), Language: lang}
	for _, run := range t.scripts.Split(input, oneFont{base.face}) {
		var last *family
		for i := run.RunStart; i < run.RunEnd; {
			end := i + 1
			for end < run.RunEnd && !p.char[end] {
				end++
			}
			all, emoji := t.choose(text[i:end], run.Script, region, base, last)
			for ; i < end; i++ {
				f := all
				if f == nil {
					f, emoji = t.choose(text[i:i+1], run.Script, region, base, last)
				}
				if f == nil {
					if !t.emptyEmoji(text[i]) {
						return nil, &MissingError{text[i]}
					}
					if &shown[0] == &text[0] {
						shown = slices.Clone(text)
					}
					shown[i], f, emoji = '\u25a1', t.fonts.builtIn, false
				}
				last = f
				if emoji {
					last = nil
				}
				if n := len(p.items); n > 0 {
					it := &p.items[n-1]
					if it.end == i && it.start >= run.RunStart && it.font == f && it.emoji == emoji && it.level == levels[i] {
						it.end++
						continue
					}
				}
				it := item{start: i, end: i + 1, level: levels[i], font: f, emoji: emoji, input: run}
				it.input.Face = f.face
				if emoji {
					it.input.Script = language.Common
				}
				p.items = append(p.items, it)
			}
		}
	}
	started := make([]bool, n+1)
	for i := range p.items {
		it := &p.items[i]
		it.input.RunStart, it.input.RunEnd = it.start, it.end
		it.input.Text = shown
		t.using = it.font
		it.glyphs = t.shaper.ShapeNoExtents(it.input).Glyphs
		it.rise, it.drop = extents(it.input.Face)
		scale := 1.0
		if it.emoji {
			scale = pictureScale(it.input.Face)
			it.rise, it.drop = it.rise*scale, it.drop*scale
		}
		for k := range it.glyphs {
			g := &it.glyphs[k]
			at := g.TextIndex()
			if g.GlyphID == 0 && !unicode.IsSpace(text[at]) {
				if !slices.ContainsFunc(text[at:at+g.RunesCount()], invisible) {
					// The font had a glyph when it was chosen, so its rules are damaged.
					if it.font != t.fonts.builtIn {
						return nil, fmt.Errorf("%w: its rules remove %q", errDamaged, text[at])
					}
					return nil, &MissingError{text[at]}
				}
				g.Advance = 0
			}
			g.Advance = fixed.Int26_6(math.Round(float64(g.Advance) * scale))
			started[at] = true
			p.advance[at] += float64(g.Advance) * perFixed
		}
	}
	// A ligature can't be cut.
	for _, breaks := range [][]bool{p.word, p.char} {
		for i := range n {
			breaks[i] = breaks[i] && started[i]
		}
	}
	return p, nil
}

type oneFont struct{ *font.Face }

func (f oneFont) ResolveFace(rune) *font.Face { return f.Face }

// Skin tones count, because outlines have a single color. A font with pictures has them drawn in.
func invisible(r rune) bool {
	return unicode.IsSpace(r) || harfbuzz.IsDefaultIgnorable(r) || r >= 0x1f3fb && r <= 0x1f3ff
}

// choose takes the emoji font for emoji, otherwise one with outlines, and the other of the two if that has none.
func (t *typesetter) choose(text []rune, script language.Script, region string, base, last *family) (f *family, emoji bool) {
	first := isEmoji(text)
	if first {
		if f := t.emojiFont(text); f != nil {
			return f, true
		}
	}
	if f := t.pick(text, script, region, base, last); f != nil || first {
		return f, false
	}
	return t.emojiFont(text), true
}

// last is the font before it in the same script, or nil.
func (t *typesetter) pick(text []rune, script language.Script, region string, base, last *family) *family {
	hard := rune(-1)
	need := make([]rune, 0, 4)
	for _, r := range text {
		if invisible(r) {
			continue
		}
		need = append(need, r)
		if hard < 0 && !t.draws(base, r) {
			hard = r
		}
	}
	switch {
	case len(need) == 0:
		return cmp.Or(last, base)
	case hard < 0:
		return base
	}
	for _, list := range t.candidates(hard, script, region, last) {
		for _, f := range list {
			if !slices.ContainsFunc(need, func(r rune) bool { return !t.draws(f, r) }) {
				return f
			}
		}
	}
	return nil
}

func (t *typesetter) candidates(r rune, script language.Script, region string, last *family) (lists [][]*family) {
	name := t.scriptName(r)
	shared := name == "Common" || name == "Inherited"
	if shared && last != nil {
		lists = append(lists, []*family{last})
	}
	if isHan(language.LookupScript(r)) || shared && isHan(script) {
		lists = append(lists, t.fonts.rank(region))
	}
	return append(lists, t.fonts.rank(name))
}

func (t *typesetter) scriptName(r rune) string {
	name, ok := t.names[r]
	if !ok {
		for script, table := range unicode.Scripts {
			if unicode.Is(table, r) {
				name = script
				break
			}
		}
		t.names[r] = name
	}
	return name
}

func bidiClass(r rune) bidi.Class {
	p, _ := bidi.LookupRune(r)
	return p.Class()
}

func startsRightToLeft(text []rune) bool {
	for _, r := range text {
		switch bidiClass(r) {
		case bidi.L:
			return false
		case bidi.R, bidi.AL:
			return true
		}
	}
	return false
}

// The library joins neighbors that run in the same direction, so a number after right-to-left text (level 2) takes the
// left-to-right text behind it (level 0) along, and both would end up on the wrong side. They are separated again here.
// Levels joined by explicit control characters stay joined, so such text can come out in a different order.
func (t *typesetter) levels(text []rune, rtl bool) []int8 {
	dir := textbidi.LeftToRight
	if rtl {
		dir = textbidi.RightToLeft
	}
	levels := make([]int8, len(text))
	runs := t.bidi.Segment(text, dir)
	for i := range runs.NumRuns() {
		run := runs.Run(i)
		number := run.End
		if !rtl && run.Level == 2 {
			number = numberEnd(text, run.Start, run.End)
		}
		for k := run.Start; k < run.End; k++ {
			levels[k] = int8(run.Level)
			if k >= number {
				levels[k] = 0
			}
		}
	}
	return levels
}

// Signs like % belong to a number, except after Arabic.
func numberEnd(text []rune, start, end int) int {
	arabic := false
	for i := start - 1; i >= 0 && !arabic; i-- {
		if c := bidiClass(text[i]); c == bidi.R || c == bidi.L {
			break
		} else if c == bidi.AL {
			arabic = true
		}
	}
	number := start
	for i := start; i < end; i++ {
		switch c := bidiClass(text[i]); {
		case c == bidi.L:
			end = i
		case c == bidi.EN || c == bidi.AN || c == bidi.ET && i == number && !arabic:
			number = i + 1
		}
	}
	if number == start {
		return end
	}
	return number
}

// Spaces at the end may stick out.
func (p *paragraph) lineEnd(start int, width float64) int {
	word, char := 0, 0
	x := 0.0
	for i := start; i < len(p.text); i++ {
		if i > start {
			if p.word[i] {
				word = i
			}
			if p.char[i] {
				char = i
			}
		}
		x += p.advance[i]
		if x > width && !unicode.IsSpace(p.text[i]) {
			if at := cmp.Or(word, char); at > 0 {
				return at
			}
		}
	}
	return len(p.text)
}

func (p *paragraph) line(start, end int, width float64) (l line) {
	for end > start && unicode.IsSpace(p.text[end-1]) {
		end--
	}
	for i := start; i < end; i++ {
		l.width += p.advance[i]
	}
	x := 0.0
	if p.rtl {
		x = width - l.width
	}
	l.start = x
	parts := slices.Clone(p.between(start, end))
	toVisualOrder(parts)
	for _, it := range parts {
		out := &l.glyphs
		if it.emoji {
			out = &l.pictures
		}
		for _, g := range it.within(start, end) {
			at := g.TextIndex()
			*out = append(*out, glyph{
				font: it.font, id: g.GlyphID, cluster: at, char: p.text[at],
				x: x + float64(g.XOffset)*perFixed, y: float64(g.YOffset) * perFixed,
			})
			x += float64(g.Advance) * perFixed
		}
	}
	return l
}

// toVisualOrder is rule L2 of the Unicode bidirectional algorithm: from the highest level down to 1,
// reverse every sequence at that level or higher.
func toVisualOrder(parts []item) {
	for level := int8(math.MaxInt8); level > 0; level-- {
		for i := 0; i < len(parts); i++ {
			from := i
			for i < len(parts) && parts[i].level >= level {
				i++
			}
			slices.Reverse(parts[from:i])
		}
	}
}

// The glyphs are in visual order, so their text index falls in right-to-left items.
func (it *item) within(start, end int) []shaping.Glyph {
	from := func(at int) int {
		return sort.Search(len(it.glyphs), func(i int) bool {
			if it.level%2 == 1 {
				return it.glyphs[i].TextIndex() < at
			}
			return it.glyphs[i].TextIndex() >= at
		})
	}
	if it.level%2 == 1 {
		return it.glyphs[from(end):from(start)]
	}
	return it.glyphs[from(start):from(end)]
}

// Every letter is written in whole numbers from its own origin, so repeated letters are the same bytes and compress
// well.
func (t *typesetter) draw(lines []line, size float64) (out []byte, bounds extent, err error) {
	bounds = nothing()
	number := func(v float64) { out = append(strconv.AppendInt(out, int64(math.Round(v)), 10), ' ') }
	scale := strconv.FormatFloat(math.Round(size*em)/(em*em), 'f', -1, 64)
	out = append(out, "q "+scale+" 0 0 "+scale+" 0 0 cm\n"...)
	type shape struct {
		font *family
		id   font.GID
	}
	type outline struct {
		start, end int // in out
		extent
	}
	drawn := map[shape]outline{}
	for _, l := range lines {
		for _, g := range l.glyphs {
			// Glyph 0 is the box for an unknown character, here only ever an invisible one. A font without a space has
			// the empty glyph for those.
			if g.id == 0 || g.id == font.EmptyGlyph {
				continue
			}
			before := len(out)
			out = append(out, "q 1 0 0 1 "...)
			number(g.x)
			number(g.y - l.baseline)
			out = append(out, "cm\n"...)
			start := len(out)
			o, ok := drawn[shape{g.font, g.id}]
			if ok {
				out = append(out, out[o.start:o.end]...)
			} else {
				if out, o.extent, err = t.appendOutline(out, g.font, g.id); err != nil {
					return nil, extent{}, err
				}
				o.start, o.end = start, len(out)
				drawn[shape{g.font, g.id}] = o
			}
			if len(out) == start {
				out = out[:before]
				continue
			}
			out = append(out, "f\nQ\n"...)
			if len(out) > maxOutline {
				return nil, extent{}, ErrTooLong
			}
			x, y, perEm := g.x, g.y-l.baseline, size/em
			bounds.add((x+o.extent[0])*perEm, (y+o.extent[1])*perEm, (x+o.extent[2])*perEm, (y+o.extent[3])*perEm)
		}
	}
	return append(out, "Q\n"...), bounds, nil
}

// Left, bottom, right, top.
type extent [4]float64

func nothing() extent { return extent{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)} }

func (e *extent) empty() bool { return e[0] > e[2] }

func (e *extent) add(x1, y1, x2, y2 float64) {
	e[0], e[1], e[2], e[3] = min(e[0], x1), min(e[1], y1), max(e[2], x2), max(e[3], y2)
}

// How far the shape reaches comes from its points, since a font can claim any extents.
func (t *typesetter) appendOutline(out []byte, f *family, id font.GID) ([]byte, extent, error) {
	reach := nothing()
	face := t.face(f)
	if int(id) < len(f.costs) {
		if t.points += int(f.costs[id]); t.points > maxLayoutPoints {
			return out, reach, ErrTooLong
		}
	}
	outline, ok := face.GlyphDataOutline(id)
	if !ok {
		return out, reach, fmt.Errorf("%w: its glyph %d can't be read", errDamaged, id)
	}
	perUnit := em / float64(face.Upem())
	var last opentype.SegmentPoint
	for _, s := range outline.Segments {
		points := s.ArgsSlice()
		op := byte('c')
		switch s.Op {
		case opentype.SegmentOpMoveTo:
			op = 'm'
		case opentype.SegmentOpLineTo:
			op = 'l'
		case opentype.SegmentOpQuadTo:
			// PDF only has cubic curves.
			mid, to := points[0], points[1]
			third := func(p opentype.SegmentPoint) opentype.SegmentPoint {
				return opentype.SegmentPoint{X: (p.X + 2*mid.X) / 3, Y: (p.Y + 2*mid.Y) / 3}
			}
			points = []opentype.SegmentPoint{third(last), third(to), to}
		}
		for _, p := range points {
			out = append(strconv.AppendInt(out, int64(math.Round(float64(p.X)*perUnit)), 10), ' ')
			out = append(strconv.AppendInt(out, int64(math.Round(float64(p.Y)*perUnit)), 10), ' ')
			x, y := float64(p.X)*perUnit, float64(p.Y)*perUnit
			reach.add(x, y, x, y)
		}
		out = append(out, op, '\n')
		last = points[len(points)-1]
	}
	return out, reach, nil
}
