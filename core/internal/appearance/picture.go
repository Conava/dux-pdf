package appearance

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"

	"github.com/Conava/dux-pdf/core/internal/typeset"
)

type Picture struct {
	Width, Height int
	RGB           []byte
	Alpha         []byte
}

// The key is the first byte of the PNG. Unreadable ones are nil.
type pictures map[*byte]*Picture

func (p pictures) decode(data []byte) *Picture {
	if len(data) == 0 {
		return nil
	}
	picture, known := p[&data[0]]
	if !known {
		picture = decode(data)
		p[&data[0]] = picture
	}
	return picture
}

func decode(data []byte) *Picture {
	source, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	size := source.Bounds().Size()
	pixels, ok := source.(*image.NRGBA)
	if !ok {
		pixels = image.NewNRGBA(image.Rectangle{Max: size})
		draw.Draw(pixels, pixels.Rect, source, source.Bounds().Min, draw.Src)
	}
	p := &Picture{Width: size.X, Height: size.Y, RGB: make([]byte, 0, 3*size.X*size.Y), Alpha: make([]byte, 0, size.X*size.Y)}
	for i := 0; i < len(pixels.Pix); i += 4 {
		p.RGB = append(p.RGB, pixels.Pix[i:i+3]...)
		p.Alpha = append(p.Alpha, pixels.Pix[i+3])
	}
	return p
}

func (c *content) place(decoded pictures, placed []typeset.Picture) []*Picture {
	var used []*Picture
	index := map[*Picture]int{}
	for _, p := range placed {
		picture := decoded.decode(p.PNG)
		if picture == nil {
			continue
		}
		i, ok := index[picture]
		if !ok {
			i = len(used)
			index[picture] = i
			used = append(used, picture)
		}
		c.code = append(c.code, "q "...)
		for _, n := range []float64{p.W, 0, 0, p.H, p.X, p.Y} {
			c.code = append(appendNumber(c.code, n), ' ')
		}
		c.code = append(append(append(c.code, "cm /"...), PictureName(i)...), " Do Q\n"...)
	}
	return used
}
