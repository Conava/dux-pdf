package engine

import (
	"math"
	"unicode"
	"unicode/utf16"

	"github.com/klippa-app/go-pdfium/requests"
)

// More than any real page has. The rest of such a page can't be selected or searched.
const maxChars = 200_000

// Boxes and Turns have one entry per rune: left, bottom, right, top in PDF user space, and how many quarter turns
// clockwise its writing direction is away from left to right.
type PageText struct {
	Runes []rune
	Boxes [][4]float64
	Turns []uint8
}

func (d *pdfiumDoc) Text(index int) (PageText, error) {
	page, err := d.page(index)
	if err != nil {
		return PageText{}, err
	}
	loaded, err := d.in.FPDFText_LoadPage(&requests.FPDFText_LoadPage{Page: page})
	if err != nil {
		return PageText{}, d.check(err)
	}
	textPage := loaded.TextPage
	defer func() { _, _ = d.in.FPDFText_ClosePage(&requests.FPDFText_ClosePage{TextPage: textPage}) }()

	counted, err := d.in.FPDFText_CountChars(&requests.FPDFText_CountChars{TextPage: textPage})
	if err != nil {
		return PageText{}, d.check(err)
	}
	count := min(max(counted.Count, 0), maxChars)
	text := PageText{Runes: make([]rune, count), Boxes: make([][4]float64, count), Turns: make([]uint8, count)}
	for i := range count {
		char, err := d.in.FPDFText_GetUnicode(&requests.FPDFText_GetUnicode{TextPage: textPage, Index: i})
		if err != nil {
			return PageText{}, d.check(err)
		}
		text.Runes[i] = rune(char.Unicode)
		// A character without a box keeps the zero one.
		box, err := d.in.FPDFText_GetLooseCharBox(&requests.FPDFText_GetLooseCharBox{TextPage: textPage, Index: i})
		if err != nil && trapped(err) {
			return PageText{}, d.check(err)
		}
		if err == nil {
			r := box.Rect
			text.Boxes[i] = [4]float64{float64(r.Left), float64(r.Bottom), float64(r.Right), float64(r.Top)}
		}
		angle, err := d.in.FPDFText_GetCharAngle(&requests.FPDFText_GetCharAngle{TextPage: textPage, Index: i})
		if err != nil && trapped(err) {
			return PageText{}, d.check(err)
		}
		if err == nil && angle.CharAngle > 0 {
			text.Turns[i] = uint8(int(math.Round(float64(angle.CharAngle)/(math.Pi/2))) % 4)
		}
	}
	joinSurrogates(text.Runes)
	return text, nil
}

// joinSurrogates puts a character outside the basic plane, which PDFium reads as two halves, in the
// first of their places. The second stays, empty, so that every place keeps its box.
func joinSurrogates(runes []rune) {
	for i := 0; i+1 < len(runes); i++ {
		if joined := utf16.DecodeRune(runes[i], runes[i+1]); joined != unicode.ReplacementChar {
			runes[i], runes[i+1] = joined, 0
		}
	}
}
