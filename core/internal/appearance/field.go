package appearance

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/go-text/typesetting/segmenter"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/typeset"
)

const (
	fieldRoom = 2.0 // between the border and the text
	// Text that chooses its own size is one line as large as fits, or several lines within these sizes.
	smallestFit = 4.0
	largestFit  = 12.0
	fitStep     = 0.5
)

// The color of the chosen lines of a list in most viewers. Black and dark text stay easy to read on it.
var chosenLine = rgb{0.6, 0.757, 0.855}

// fieldForm draws one place of a filled field, as it is on the page and in the file. What is too long is cut at the
// edge, as in other viewers.
func fieldForm(f *doc.Field, decoded pictures) (Form, error) {
	look := &f.Look
	if !writable(look.Rect[:]) || !writable([]float64{look.Size, look.Border}) || !writable(look.Dash) {
		return Form{}, errNumber
	}
	ink, err := parseColor(&doc.Annot{Color: look.Color})
	if err != nil {
		return Form{}, err
	}
	m, width, height := upright(look.Rect, look.Turns)
	d := &fieldDrawing{Field: f, ink: ink, width: width, height: height}
	d.op("cm", m[:]...)
	if err := d.frame(); err != nil {
		return Form{}, err
	}
	var used []*Picture
	switch f.Type {
	case doc.Checkbox, doc.Radio:
		if f.State != "" {
			d.mark()
		}
	case doc.TextField, doc.Dropdown, doc.ListField:
		// Programs that change the value later replace what is between these two.
		d.code = append(d.code, "/Tx BMC\nq\n"...)
		d.op("re", d.edge, d.edge-height, width-2*d.edge, height-2*d.edge)
		d.op("W")
		d.op("n")
		if err := d.text(); err != nil {
			return Form{}, err
		}
		used = d.place(decoded, d.pictures)
		d.code = append(d.code, "Q\nEMC\n"...)
	default:
		// Of one that was redacted only the frame is left.
		if f.After == 0 || len(f.Values) > 0 {
			return Form{}, fmt.Errorf("no appearance for a field of type %q", f.Type)
		}
	}
	return Form{BBox: look.Rect, Content: d.code, Pictures: used}, nil
}

// fieldDrawing has its origin at the top left corner of the upright field.
type fieldDrawing struct {
	*doc.Field
	content
	ink           rgb
	width, height float64
	edge          float64 // how wide the border is
	pictures      []typeset.Picture
}

func (d *fieldDrawing) round() bool { return d.Type == doc.Radio && d.Look.Mark == doc.CircleMark }

// Edge is how far the border of a field reaches into it, which its text stays clear of.
func Edge(look *doc.FieldLook) float64 {
	line := min(look.Border, (look.Rect[2]-look.Rect[0])/2, (look.Rect[3]-look.Rect[1])/2)
	if look.BorderColor == "" || line <= 0 {
		return 0
	}
	if look.BorderStyle == doc.BeveledBorder || look.BorderStyle == doc.InsetBorder {
		return 2 * line
	}
	return line
}

// outline is the edge of the field, this far inside.
func (d *fieldDrawing) outline(inside float64) {
	if d.round() {
		side := min(d.width, d.height) - 2*inside
		d.panel((d.width-side)/2, -(d.height+side)/2, side, side, side/2)
		return
	}
	d.op("re", inside, inside-d.height, d.width-2*inside, d.height-2*inside)
}

func (d *fieldDrawing) frame() error {
	fill := rgb{0.5, 0.5, 0.5}
	if d.Look.Fill != "" {
		var err error
		if fill, err = parseColor(&doc.Annot{Color: d.Look.Fill}); err != nil {
			return err
		}
		d.op("rg", fill[:]...)
		d.outline(0)
		d.op("f")
	}
	line := min(d.Look.Border, d.width/2, d.height/2)
	if d.Look.BorderColor == "" || line <= 0 {
		return nil
	}
	d.edge = line
	if err := d.stroke(d.Look.BorderColor, d.ink, line); err != nil {
		return err
	}
	switch d.Look.BorderStyle {
	case doc.UnderlineBorder:
		d.line(0, line/2-d.height, d.width, line/2-d.height)
		return nil
	case doc.DashedBorder:
		d.dash(d.Look.Dash)
	case doc.BeveledBorder, doc.InsetBorder:
		if d.round() || 4*line > min(d.width, d.height) {
			break
		}
		d.edge = 2 * line
		light, shade := rgb{1, 1, 1}, fill.mix(0, 0.5)
		if d.Look.BorderStyle == doc.InsetBorder {
			light, shade = rgb{0.5, 0.5, 0.5}, rgb{0.75, 0.75, 0.75}
		}
		d.bevel(light, line, line-d.height, line, -line, d.width-line, -line)
		d.bevel(shade, d.width-line, -line, d.width-line, line-d.height, line, line-d.height)
	}
	d.outline(line / 2)
	d.op("S")
	if cell := d.width / float64(max(d.Look.Comb, 1)); d.Type == doc.TextField && cell > line {
		for x := cell; x < d.width-cell/2; x += cell {
			d.op("m", x, line-d.height)
			d.op("l", x, -line)
		}
		d.op("S")
	}
	return nil
}

// bevel fills a band along two sides of the field, between these three corners and the same ones closer to the middle.
func (d *fieldDrawing) bevel(color rgb, corners ...float64) {
	d.op("rg", color[:]...)
	inner := make([]float64, 0, len(corners))
	for i := 0; i < len(corners); i += 2 {
		x, y := corners[i], corners[i+1]
		inner = append(inner, x+math.Copysign(d.edge/2, d.width/2-x), y+math.Copysign(d.edge/2, -d.height/2-y))
	}
	d.polygon(append(corners, inner[4], inner[5], inner[2], inner[3], inner[0], inner[1])...)
}

func (d *fieldDrawing) polygon(points ...float64) {
	d.op("m", points[:2]...)
	for i := 2; i < len(points); i += 2 {
		d.op("l", points[i:i+2]...)
	}
	d.op("f")
}

func (d *fieldDrawing) mark() {
	const share = 0.8
	side := (min(d.width, d.height) - 2*d.edge) * share
	if d.Look.Size > 0 {
		side = min(side, d.Look.Size*share)
	}
	if side <= 0 {
		return
	}
	d.op("rg", d.ink[:]...)
	// From here on the mark is one unit high, around the middle.
	d.op("cm", side, 0, 0, side, d.width/2, -d.height/2)
	switch d.Look.Mark {
	case doc.CircleMark:
		const size = 0.65
		d.panel(-size/2, -size/2, size, size, size/2)
		d.op("f")
	case doc.SquareMark:
		d.op("re", -0.4, -0.4, 0.8, 0.8)
		d.op("f")
	case doc.DiamondMark:
		d.polygon(0, 0.5, 0.5, 0, 0, -0.5, -0.5, 0)
	case doc.StarMark:
		var points []float64
		for i := range 10 {
			reach := 0.5
			if i%2 == 1 {
				reach = 0.2
			}
			sin, cos := math.Sincos(float64(i) * math.Pi / 5)
			points = append(points, reach*sin, reach*cos)
		}
		d.polygon(points...)
	case doc.CrossMark:
		const reach, half = 0.4, 0.07
		d.polygon(
			0, half, reach-half, reach, reach, reach-half, half, 0, reach, half-reach, reach-half, -reach,
			0, -half, half-reach, -reach, -reach, half-reach, -half, 0, -reach, reach-half, half-reach, reach,
		)
	default:
		d.polygon(-0.45, 0, -0.35, 0.1, -0.13, -0.12, 0.35, 0.38, 0.45, 0.28, -0.13, -0.32)
	}
}

func (d *fieldDrawing) text() error {
	value := ""
	if len(d.Values) > 0 {
		value = cmp.Or(d.Shown, d.Values[0])
	}
	switch {
	case d.Type == doc.ListField:
		return d.list()
	case d.Type == doc.Dropdown:
		if i := slices.IndexFunc(d.Options, func(o doc.Option) bool { return o.Export == value }); i >= 0 {
			value = d.Options[i].Label
		}
	case d.Look.Multiline:
		return d.lines(value)
	case d.Look.Comb > 0:
		return d.letters(value)
	}
	text, err := d.oneLine(value, d.Look.Size, d.height-2*d.edge)
	if err != nil {
		return err
	}
	d.draw(text, d.ink, d.across(text), -(d.height-text.Height)/2)
	return nil
}

// across is where a line starts. The start of one that is too long stays in the field.
func (d *fieldDrawing) across(text typeset.Result) float64 {
	left := d.edge + fieldRoom
	return left + max(0, d.width-2*left-text.Width)*float64(d.Look.Align)/2
}

// oneLine has the size that fits for a size of 0.
func (d *fieldDrawing) oneLine(text string, size, height float64) (typeset.Result, error) {
	text = strings.ReplaceAll(text, "\n", " ")
	if size > 0 {
		return setText(text, size, maxTextWidth, typeset.Left)
	}
	tried, err := setText(text, largestFit, maxTextWidth, typeset.Left)
	if err != nil {
		return tried, err
	}
	share := height / tried.Height
	if tried.Width > 0 {
		share = min(share, (d.width-2*(d.edge+fieldRoom))/tried.Width)
	}
	return setText(text, max(math.Floor(share*largestFit*100)/100, smallestFit), maxTextWidth, typeset.Left)
}

func (d *fieldDrawing) lines(text string) error {
	margin := d.edge + fieldRoom
	width, height := max(d.width-2*margin, 1), d.height-2*margin
	set := func(size float64) (typeset.Result, error) {
		return setText(text, size, width, typeset.Left+typeset.Align(d.Look.Align))
	}
	size := d.Look.Size
	if size <= 0 {
		// The number of steps up from the smallest size that still fit.
		low, high := 0, int((largestFit-smallestFit)/fitStep)
		for low < high {
			middle := (low + high + 1) / 2
			tried, err := set(smallestFit + float64(middle)*fitStep)
			if err != nil {
				return err
			}
			if tried.Height <= height {
				low = middle
			} else {
				high = middle - 1
			}
		}
		size = smallestFit + float64(low)*fitStep
	}
	laidOut, err := set(size)
	if err != nil {
		return err
	}
	d.draw(laidOut, d.ink, margin, -margin)
	return nil
}

// letters puts each letter into a box of its own.
func (d *fieldDrawing) letters(text string) error {
	var split segmenter.Segmenter
	split.Init([]rune(shown(strings.ReplaceAll(text, "\n", " "))))
	var letters []string
	for each := split.GraphemeIterator(); each.Next() && len(letters) < d.Look.Comb; {
		letters = append(letters, string(each.Grapheme().Text))
	}
	cell := d.width / float64(d.Look.Comb)
	size := d.Look.Size
	if size <= 0 {
		share := math.Inf(1)
		for _, letter := range letters {
			tried, err := setText(letter, largestFit, maxTextWidth, typeset.Left)
			if err != nil {
				return err
			}
			share = min(share, (d.height-2*d.edge)/tried.Height)
			if tried.Width > 0 {
				share = min(share, cell/tried.Width)
			}
		}
		size = max(math.Floor(min(share, 1000)*largestFit*100)/100, smallestFit)
	}
	for i, letter := range letters {
		set, err := setText(letter, size, maxTextWidth, typeset.Left)
		if err != nil {
			return err
		}
		d.draw(set, d.ink, cell*(float64(i)+0.5)-set.Width/2, -(d.height-set.Height)/2)
	}
	return nil
}

func (d *fieldDrawing) list() error {
	size := d.Look.Size
	if size <= 0 {
		size = largestFit
	}
	empty, err := setText("", size, maxTextWidth, typeset.Left)
	if err != nil {
		return err
	}
	row, height := empty.Height, d.height-2*d.edge
	values := make(map[string]bool, len(d.Values))
	for _, value := range d.Values {
		values[value] = true
	}
	chosen := func(o doc.Option) bool { return values[o.Export] }
	// The first chosen line is in sight, and there is no room left at the end.
	whole := max(int(height/row), 1)
	first := slices.IndexFunc(d.Options, chosen)
	if first < whole {
		first = 0
	}
	first = min(first, max(len(d.Options)-whole, 0))
	for i, o := range d.Options[first:] {
		top := float64(i) * row
		if top >= height {
			break
		}
		text, err := d.oneLine(o.Label, size, row)
		if err != nil {
			return err
		}
		if chosen(o) {
			d.op("rg", chosenLine[:]...)
			d.op("re", d.edge, -d.edge-top-row, d.width-2*d.edge, row)
			d.op("f")
		}
		d.draw(text, d.ink, d.across(text), -d.edge-top-(row-text.Height)/2)
	}
	return nil
}

func (d *fieldDrawing) draw(text typeset.Result, ink rgb, x, y float64) {
	d.op("q")
	d.op("rg", ink[:]...)
	d.op("cm", 1, 0, 0, 1, x, y)
	d.code = append(d.code, text.Path...)
	d.op("Q")
	for _, picture := range text.Pictures {
		picture.X, picture.Y = picture.X+x, picture.Y+y
		d.pictures = append(d.pictures, picture)
	}
}

// shown is as much of a text as can be set. A value can be longer.
func shown(text string) string {
	count := 0
	for i := range text {
		if count++; count > typeset.MaxRunes {
			return text[:i]
		}
	}
	return text
}

func setText(text string, size, width float64, align typeset.Align) (typeset.Result, error) {
	set, err := typeset.LayoutAligned(shown(text), min(max(size, minFontSize), maxFontSize), min(width, maxTextWidth), align)
	if missing := (*typeset.MissingError)(nil); errors.As(err, &missing) {
		return set, &UnencodableError{missing.Char}
	}
	if err != nil {
		return set, fmt.Errorf("lay out field: %w", err)
	}
	return set, nil
}
