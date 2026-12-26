package appearance

import (
	"errors"
	"fmt"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/typeset"
)

// The sizes typeset takes. Text boxes of other apps can have any.
const (
	defaultFontSize = 12.0
	minFontSize     = 0.01
	maxFontSize     = 10_000.0
	maxTextWidth    = 1e6
	calloutWidth    = 1.0 // of its line when the box has no border
)

func TextHeight(a *doc.Annot) (float64, error) {
	text, _, err := layOut(a)
	return text.Height, err
}

func layOut(a *doc.Annot) (text typeset.Result, width float64, err error) {
	size := defaultFontSize
	if a.FontSize > 0 {
		size = min(max(a.FontSize, minFontSize), maxFontSize)
	}
	if _, width, _ = upright(a.Rect, a.Rotation); width <= 0 {
		width = size
	}
	width = min(width, maxTextWidth)
	text, err = typeset.Layout(a.Text, size, width)
	if missing := (*typeset.MissingError)(nil); errors.As(err, &missing) {
		return text, width, &UnencodableError{missing.Char}
	}
	if err != nil {
		return text, width, fmt.Errorf("lay out text box: %w", err)
	}
	return text, width, nil
}

func textBox(a *doc.Annot, ink rgb, decoded pictures) (Form, error) {
	text, width, err := layOut(a)
	if err != nil {
		return Form{}, err
	}
	m, _, height := upright(a.Rect, a.Rotation)
	c := &content{code: make([]byte, 0, len(text.Path)+128*(2+len(text.Pictures)))}
	c.op("cm", m[:]...)
	drawn := bounds{0, -max(height, text.Height), width, 0}
	drawn.add(text.Bounds[:]...)
	bottom := max(height+a.Padding, text.Height)
	if a.Fill != "" || a.Border > 0 {
		edge, err := c.frame(a, ink, width, bottom)
		if err != nil {
			return Form{}, err
		}
		drawn.add(edge[:]...)
	}
	var callout []float64
	if a.Tip != nil {
		x, y := m.undo(a.Tip[0], a.Tip[1])
		if endX, endY, ok := nearestSide(x, y, bounds{-a.Padding, -bottom, width + a.Padding, a.Padding}); ok {
			thick := a.Border
			if thick <= 0 {
				thick = calloutWidth
			}
			if err := c.stroke(a.BorderColor, ink, thick); err != nil {
				return Form{}, err
			}
			c.line(x, y, endX, endY)
			reach := thick / 2
			drawn.add(x-reach, y-reach, x+reach, y+reach, endX-reach, endY-reach, endX+reach, endY+reach)
			endX, endY = m.apply(endX, endY)
			callout = []float64{a.Tip[0], a.Tip[1], endX, endY}
		}
	}
	c.op("rg", ink[:]...)
	c.code = append(c.code, text.Path...)
	used := c.place(decoded, text.Pictures)
	return Form{
		BBox:    m.box(drawn[0], drawn[1], drawn[2], drawn[3]),
		Content: c.code, Pictures: used, Callout: callout,
	}, nil
}

// When the file is read again, background and border are found in the first path.
func (c *content) frame(a *doc.Annot, ink rgb, width, bottom float64) (bounds, error) {
	operator := "S"
	if a.Fill != "" {
		fill, err := parseColor(&doc.Annot{Color: a.Fill})
		if err != nil {
			return bounds{}, err
		}
		c.op("rg", fill[:]...)
		operator = "f"
	}
	if a.Border > 0 {
		if err := c.stroke(a.BorderColor, ink, a.Border); err != nil {
			return bounds{}, err
		}
		if len(a.Dash) > 0 {
			c.dash(a.Dash)
		}
		if operator == "f" {
			operator = "B"
		}
	}
	c.panel(-a.Padding, -bottom, width+2*a.Padding, bottom+a.Padding, a.Radius)
	c.op(operator)
	reach := a.Padding + a.Border/2
	return bounds{-reach, -bottom - a.Border/2, width + reach, reach}, nil
}

func (c *content) stroke(color string, ink rgb, width float64) (err error) {
	if color != "" {
		if ink, err = parseColor(&doc.Annot{Color: color}); err != nil {
			return err
		}
	}
	c.op("RG", ink[:]...)
	c.op("w", width)
	return nil
}

func (c *content) dash(lengths []float64) {
	c.code = append(c.code, '[')
	for _, n := range lengths {
		c.code = append(appendNumber(c.code, n), ' ')
	}
	c.code = append(c.code, "] 0 d\n"...)
}

// line is plain, also when the border before it has dashes.
func (c *content) line(x1, y1, x2, y2 float64) {
	c.dash(nil)
	c.op("m", x1, y1)
	c.op("l", x2, y2)
	c.op("S")
}

// nearestSide gives the middle of the side that faces a point, so that a line to it stays outside of the box. Inside
// there is none.
func nearestSide(x, y float64, box bounds) (sideX, sideY float64, ok bool) {
	middleX, middleY := (box[0]+box[2])/2, (box[1]+box[3])/2
	farthest := 0.0
	for _, side := range [][3]float64{
		{box[0] - x, box[0], middleY}, {x - box[2], box[2], middleY},
		{box[1] - y, middleX, box[1]}, {y - box[3], middleX, box[3]},
	} {
		if side[0] > farthest {
			farthest, sideX, sideY = side[0], side[1], side[2]
		}
	}
	return sideX, sideY, farthest > 0
}

func (c *content) panel(x, y, width, height, radius float64) {
	radius = min(radius, width/2, height/2)
	if radius <= 0 {
		c.op("re", x, y, width, height)
		return
	}
	right, top, handle := x+width, y+height, radius*(1-quarterCircle)
	c.op("m", x+radius, y)
	c.op("l", right-radius, y)
	c.op("c", right-handle, y, right, y+handle, right, y+radius)
	c.op("l", right, top-radius)
	c.op("c", right, top-handle, right-handle, top, right-radius, top)
	c.op("l", x+radius, top)
	c.op("c", x+handle, top, x, top-handle, x, top-radius)
	c.op("l", x, y+radius)
	c.op("c", x, y+handle, x+handle, y, x+radius, y)
	c.op("h")
}
