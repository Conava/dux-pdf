package doc

import (
	"math"
	"slices"
	"strings"
	"time"
)

type Kind string

const (
	Highlight Kind = "highlight"
	Underline Kind = "underline"
	Strikeout Kind = "strikeout"
	Note      Kind = "note"
	Ink       Kind = "ink"
	TextBox   Kind = "textbox"
	Redact    Kind = "redact" // marked, but not removed yet
	Other     Kind = "other"
	FormPart  Kind = "field" // a place of a filled field, which isn't listed as an annotation
)

const TextBoxPadding = 4.0

// NamePrefix starts the NM entry of our annotations. It is in saved files, so it never changes.
const NamePrefix = "dux-pdf-"

// Annot is in PDF user space. Its slices are shared between states and must not be changed.
type Annot struct {
	ID          string       `json:"id"`
	Kind        Kind         `json:"kind"`
	Shape       string       `json:"shape,omitempty"`
	Covers      bool         `json:"covers,omitempty"`
	Rect        [4]float64   `json:"rect"`              // left, bottom, right, top
	Quads       [][8]float64 `json:"quads,omitempty"`   // top left, top right, bottom left, bottom right
	Strokes     [][]float64  `json:"strokes,omitempty"` // x and y by turns
	Color       string       `json:"color,omitempty"`
	Width       float64      `json:"width,omitempty"`
	FontSize    float64      `json:"fontSize,omitempty"`
	Fill        string       `json:"fill,omitempty"`
	Border      float64      `json:"border,omitempty"`
	BorderColor string       `json:"borderColor,omitempty"`
	Radius      float64      `json:"radius,omitempty"`
	Padding     float64      `json:"padding,omitempty"` // from Rect to the border
	Dash        []float64    `json:"dash,omitempty"`    // of a text box's border, nil for a plain line
	Tip         *[2]float64  `json:"tip,omitempty"`     // where the line of a callout points
	Line        []float64    `json:"line,omitempty"`    // that line as another app drew it, until it is drawn here
	Extras      *Extras      `json:"extras,omitempty"`
	Rotation    int          `json:"rotation,omitempty"` // quarter turns clockwise
	Text        string       `json:"text,omitempty"`
	Parent      string       `json:"parent,omitempty"` // the id of the annotation this note is a reply to
	State       string       `json:"state,omitempty"`  // a status that another app gave with a reply
	StateModel  string       `json:"stateModel,omitempty"`
	Group       bool         `json:"-"` // grouped with what it refers to in the file, which makes it no reply
	Author      string       `json:"author,omitempty"`
	NM          string       `json:"nm,omitempty"`
	Created     time.Time    `json:"created,omitzero"`
	Modified    time.Time    `json:"modified,omitzero"`
	Field       *Field       `json:"field,omitempty"`
}

// Extras is what only text boxes of other apps have. It is behind a pointer since a journal can hold millions of
// annotations.
type Extras struct {
	Knee       *[2]float64 `json:"knee,omitempty"`   // where the line of a callout bends
	Ending     string      `json:"ending,omitempty"` // at the tip of a callout, a PDF name, also one that isn't drawn
	EndingFill string      `json:"endingFill,omitempty"`
	Cloud      float64     `json:"cloud,omitempty"` // intensity of a cloudy border, 0 for a plain one
}

// Extra is the zero value for an annotation without them.
func (a *Annot) Extra() Extras {
	if a.Extras == nil {
		return Extras{}
	}
	return *a.Extras
}

func (e Extras) same(other Extras) bool {
	knee := samePoint(e.Knee, other.Knee)
	e.Knee, other.Knee = nil, nil
	return knee && e == other
}

type Can struct {
	Comment bool `json:"comment"`
	Color   bool `json:"color"`
	Move    bool `json:"move"`
	Resize  bool `json:"resize"`
	Delete  bool `json:"delete"`
}

func (a *Annot) Can() Can {
	return Can{
		Comment: a.Kind != Redact,
		Color:   a.Kind != Other && a.Kind != Redact && !a.IsReply(),
		Move:    (a.Kind == Note || a.Kind == Ink || a.Kind == TextBox) && !a.IsReply(),
		Resize:  a.Kind == TextBox,
		Delete:  true,
	}
}

func (a *Annot) Foreign() bool { return !strings.HasPrefix(a.NM, NamePrefix) }

// Scanned books have such white shapes over specks.
func (a *Annot) Patch() bool {
	return a.Covers && strings.TrimSpace(a.Text) == ""
}

// An empty Kind is for what isn't listed and can't be edited: popups, links, form fields.
// ShapeOfField is the Shape of a place of a form field, which isn't listed.
const ShapeOfField = "Widget"

type FileAnnot struct {
	Annot
	Parent int // index, -1 for none
}

func (k Kind) hasRect() bool { return k == Note || k == TextBox }

// Only for annotations made here: those of a file may lack things or have odd values.
func (a *Annot) checkNew() error {
	fits := false
	switch a.Kind {
	case Highlight, Underline, Strikeout, Redact:
		fits = slices.ContainsFunc(a.Quads, quadHasArea) && a.Strokes == nil && a.Width == 0 && a.FontSize == 0
	case Note:
		fits = a.hasArea() && a.Quads == nil && a.Strokes == nil && a.Width == 0 && a.FontSize == 0
	case Ink:
		fits = len(a.Strokes) > 0 && a.Quads == nil && positive(a.Width) && a.FontSize == 0
	case TextBox:
		fits = a.hasArea() && a.Quads == nil && a.Strokes == nil && a.Width == 0 && positive(a.FontSize)
	}
	if !fits {
		return newError(CodeInvalid, "annotation of kind %q lacks something or has too much", a.Kind)
	}
	if a.Kind != TextBox && (a.Fill != "" || a.Border != 0 || a.BorderColor != "" || a.Radius != 0 || a.Padding != 0 ||
		a.Dash != nil || a.Tip != nil || a.Line != nil ||
		a.Extras != nil) {
		return newError(CodeInvalid, "a %s has no background or border", a.Kind)
	}
	if a.IsReply() && a.Kind != Note {
		return newError(CodeInvalid, "a %s can't be a reply", a.Kind)
	}
	if err := a.checkFrame(); err != nil {
		return err
	}
	if !isColor(a.Color) {
		return newError(CodeInvalid, "%q is not a color", a.Color)
	}
	points := 4 * len(a.Quads)
	for _, stroke := range a.Strokes {
		if len(stroke) == 0 || len(stroke)%2 != 0 {
			return newError(CodeInvalid, "a stroke has no whole points")
		}
		points += len(stroke) / 2
	}
	if points > maxPoints {
		return newError(CodeInvalid, "a %s has more than %d points", a.Kind, maxPoints)
	}
	if !a.within(maxCoordinate) {
		return newError(CodeInvalid, "annotation is too far from the page")
	}
	return nil
}

func (a *Annot) checkFrame() error {
	if a.Fill != "" && !isColor(a.Fill) {
		return newError(CodeInvalid, "%q is not a color", a.Fill)
	}
	if a.Border != 0 && !positive(a.Border) {
		return newError(CodeInvalid, "a border can't be %g wide", a.Border)
	}
	if a.BorderColor != "" && !isColor(a.BorderColor) {
		return newError(CodeInvalid, "%q is not a color", a.BorderColor)
	}
	if a.Radius != 0 && !positive(a.Radius) {
		return newError(CodeInvalid, "corners can't have a radius of %g", a.Radius)
	}
	return nil
}

func (a *Annot) hasArea() bool { return rectHasArea(a.Rect) }

func rectHasArea(r [4]float64) bool { return r[2] > r[0] && r[3] > r[1] }

func quadHasArea(quad [8]float64) bool { return rectHasArea(bounds(quad[:])) }

func bounds(points []float64) [4]float64 {
	r := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for i := 0; i+1 < len(points); i += 2 {
		x, y := points[i], points[i+1]
		r[0], r[1], r[2], r[3] = min(r[0], x), min(r[1], y), max(r[2], x), max(r[3], y)
	}
	return r
}

// within is false for NaN as well.
func (a *Annot) within(limit float64) bool {
	ok := func(numbers []float64) bool {
		return !slices.ContainsFunc(numbers, func(n float64) bool { return !(math.Abs(n) <= limit) })
	}
	return ok(a.Rect[:]) && ok([]float64{a.Width, a.FontSize, a.Border, a.Radius, a.Padding}) &&
		ok(a.Dash) && ok(a.Line) && (a.Tip == nil || ok(a.Tip[:])) && (a.Extra().Knee == nil || ok(a.Extra().Knee[:])) &&
		ok([]float64{a.Extra().Cloud}) &&
		!slices.ContainsFunc(a.Quads, func(quad [8]float64) bool { return !ok(quad[:]) }) &&
		!slices.ContainsFunc(a.Strokes, func(stroke []float64) bool { return !ok(stroke) })
}

func (a *Annot) fitRect() {
	points := slices.Concat(a.Strokes...)
	for i := range a.Quads {
		points = append(points, a.Quads[i][:]...)
	}
	if len(points) < 2 {
		return
	}
	r, margin := bounds(points), a.Width/2
	a.Rect = [4]float64{r[0] - margin, r[1] - margin, r[2] + margin, r[3] + margin}
}

// The strokes are replaced, since other states share them.
func (a *Annot) move(dx, dy float64) {
	a.Rect = [4]float64{a.Rect[0] + dx, a.Rect[1] + dy, a.Rect[2] + dx, a.Rect[3] + dy}
	strokes := make([][]float64, len(a.Strokes))
	for i, stroke := range a.Strokes {
		strokes[i] = slices.Clone(stroke)
		for j := 0; j+1 < len(stroke); j += 2 {
			strokes[i][j] += dx
			strokes[i][j+1] += dy
		}
	}
	if len(strokes) > 0 {
		a.Strokes = strokes
	}
}

// What would leave the page by growing moves back onto it, but not a side that was off the page before.
func (a *Annot) growTo(height float64, crop [4]float64) {
	// Lines follow each other downwards in user space, or to the right, upwards and to the left.
	turns := (a.Rotation%4 + 4) % 4
	low, high := 1, 3
	if turns%2 == 1 {
		low, high = 0, 2
	}
	from, to, first, last := a.Rect[low], a.Rect[high], crop[low], crop[high]
	backwards := turns == 0 || turns == 3
	if backwards {
		from, to, first, last = -to, -from, -last, -first
	}
	if height-(to-from) < 0.001 {
		return
	}
	from = max(min(first, from), min(from, max(last, to)-height))
	to = from + height
	if backwards {
		from, to = -to, -from
	}
	a.Rect[low], a.Rect[high] = from, to
}

// Quads and strokes aren't compared, since every move changes the rect too.
func (a *Annot) looksLike(b *Annot) bool {
	return a.Rect == b.Rect && a.Color == b.Color && a.Width == b.Width && a.FontSize == b.FontSize &&
		a.Fill == b.Fill && a.Border == b.Border && a.BorderColor == b.BorderColor && a.Radius == b.Radius &&
		slices.Equal(a.Dash, b.Dash) && samePoint(a.Tip, b.Tip) && a.Extra().same(b.Extra()) &&
		(a.Kind != TextBox || a.Text == b.Text)
}

func samePoint(a, b *[2]float64) bool { return a == b || a != nil && b != nil && *a == *b }
