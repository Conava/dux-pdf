// Package appearance draws annotations as PDF code, the same for the screen and the saved file.
package appearance

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

type UnencodableError struct{ Char rune }

func (e *UnencodableError) Error() string { return fmt.Sprintf("no font has the character %q", e.Char) }

func (e *UnencodableError) Code() string { return "UNENCODABLE" }

type Form struct {
	// BBox is in PDF user space. The annotation's Rect in the file has to be the same, or viewers stretch the drawing.
	// It can be larger than Annot.Rect: a j at the start of a line sticks out of its text box.
	BBox [4]float64
	// Content is in user space. It needs an ExtGState named like Blend, and Pictures[i] as the XObject PictureName(i).
	Content []byte
	Blend   string
	// Opacity is the ca of that ExtGState.
	Opacity  float64
	Pictures []*Picture
	// Callout is the line from the tip over its knee to the box, nil when none is drawn.
	Callout []float64
}

func PictureName(i int) string { return "P" + strconv.Itoa(i) }

func Build(a doc.Annot) (Form, error) { return build(&a, pictures{}) }

func build(a *doc.Annot, decoded pictures) (Form, error) {
	if !writable(a.Rect[:]) || !writable([]float64{a.Width, a.Border, a.Radius, a.Padding}) || !writable(a.Dash) ||
		a.Tip != nil && !writable(a.Tip[:]) || a.Extra().Knee != nil && !writable(a.Extra().Knee[:]) || !writable([]float64{a.Extra().Cloud}) {
		return Form{}, errNumber
	}
	for i := range a.Quads {
		if !writable(a.Quads[i][:]) {
			return Form{}, errNumber
		}
	}
	for _, stroke := range a.Strokes {
		if !writable(stroke) {
			return Form{}, errNumber
		}
	}
	if a.Kind == doc.FormPart && a.Field != nil {
		return fieldForm(a.Field, decoded)
	}
	ink, err := parseColor(a)
	if err != nil {
		return Form{}, err
	}
	switch a.Kind {
	case doc.Highlight:
		return highlight(a, ink), nil
	case doc.Underline:
		return line(a, ink, 0.92, 1), nil
	case doc.Strikeout:
		return line(a, ink, 0.5, 0.59), nil
	case doc.Note:
		return note(a, ink), nil
	case doc.Ink:
		return drawing(a, ink), nil
	case doc.TextBox:
		return textBox(a, ink, decoded)
	case doc.Redact:
		return redaction(a, ink), nil
	}
	return Form{}, fmt.Errorf("no appearance for an annotation of kind %q", a.Kind)
}

var errNumber = errors.New("annotation has a number that can't be written")

// writable is false for NaN as well.
func writable(numbers []float64) bool {
	for _, n := range numbers {
		if !(math.Abs(n) <= 1e7) {
			return false
		}
	}
	return true
}

type rgb [3]float64

// An annotation without a color gets the one PDFium takes for it.
func parseColor(a *doc.Annot) (rgb, error) {
	if a.Color == "" {
		if a.Kind == doc.Highlight || a.Kind == doc.Note {
			return rgb{1, 1, 0}, nil
		}
		return rgb{}, nil
	}
	value, err := strconv.ParseUint(a.Color[1:], 16, 32)
	if err != nil || len(a.Color) != 7 || a.Color[0] != '#' {
		return rgb{}, fmt.Errorf("%q is not a color", a.Color)
	}
	return rgb{float64(value>>16) / 255, float64(value>>8&0xff) / 255, float64(value&0xff) / 255}, nil
}

func (c rgb) mix(other, share float64) rgb {
	for i := range c {
		c[i] += (other - c[i]) * share
	}
	return c
}

func (c rgb) dark() bool { return 0.299*c[0]+0.587*c[1]+0.114*c[2] < 0.5 }

type content struct{ code []byte }

func (c *content) op(name string, operands ...float64) {
	for _, n := range operands {
		c.code = append(appendNumber(c.code, n), ' ')
	}
	c.code = append(append(c.code, name...), '\n')
}

// It does what strconv.AppendFloat would, in a third of the time.
func appendNumber(out []byte, n float64) []byte {
	thousandths := int64(math.Round(n * 1000))
	if thousandths < 0 {
		out = append(out, '-')
		thousandths = -thousandths
	}
	out = strconv.AppendInt(out, thousandths/1000, 10)
	if rest := thousandths % 1000; rest > 0 {
		out = append(out, '.', byte('0'+rest/100), byte('0'+rest/10%10), byte('0'+rest%10))
		out = bytes.TrimRight(out, "0")
	}
	return out
}

type matrix [6]float64

func (m matrix) apply(x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

// undo is only for a matrix that moves and turns.
func (m matrix) undo(x, y float64) (float64, float64) {
	x, y = x-m[4], y-m[5]
	return m[0]*x + m[1]*y, m[2]*x + m[3]*y
}

func (m matrix) box(left, bottom, right, top float64) [4]float64 {
	x1, y1 := m.apply(left, bottom)
	x2, y2 := m.apply(right, top)
	return [4]float64{min(x1, x2), min(y1, y2), max(x1, x2), max(y1, y2)}
}

// upright puts the origin at the top left corner of rect as displayed after these quarter turns, with y upwards.
func upright(rect [4]float64, rotation int) (m matrix, width, height float64) {
	w, h := rect[2]-rect[0], rect[3]-rect[1]
	switch (rotation%4 + 4) % 4 {
	case 1:
		return matrix{0, 1, -1, 0, rect[0], rect[1]}, h, w
	case 2:
		return matrix{-1, 0, 0, -1, rect[2], rect[1]}, w, h
	case 3:
		return matrix{0, -1, 1, 0, rect[2], rect[3]}, h, w
	}
	return matrix{1, 0, 0, 1, rect[0], rect[3]}, w, h
}
