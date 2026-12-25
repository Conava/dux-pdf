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
	if a.Fill != "" || a.Border > 0 {
		edge, err := c.frame(a, ink, width, max(height+a.Padding, text.Height))
		if err != nil {
			return Form{}, err
		}
		drawn.add(edge[:]...)
	}
	c.op("rg", ink[:]...)
	c.code = append(c.code, text.Path...)
	used := c.place(decoded, text.Pictures)
	return Form{
		BBox:    m.box(drawn[0], drawn[1], drawn[2], drawn[3]),
		Content: c.code, Pictures: used,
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
		if a.BorderColor != "" {
			var err error
			if ink, err = parseColor(&doc.Annot{Color: a.BorderColor}); err != nil {
				return bounds{}, err
			}
		}
		c.op("RG", ink[:]...)
		c.op("w", a.Border)
		if operator == "f" {
			operator = "B"
		}
	}
	c.panel(-a.Padding, -bottom, width+2*a.Padding, bottom+a.Padding, a.Radius)
	c.op(operator)
	reach := a.Padding + a.Border/2
	return bounds{-reach, -bottom - a.Border/2, width + reach, reach}, nil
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
