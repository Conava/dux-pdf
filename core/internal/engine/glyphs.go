package engine

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"unicode"
	"unicode/utf16"

	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"golang.org/x/text/unicode/bidi"
)

// Glyph is a character at its place. It starts in the lower corner X, Y in user space and goes Width points in the
// direction of Angle, which is counterclockwise from left to right.
type Glyph struct {
	Rune          rune
	X, Y          float64
	Width, Height float64
	Angle         float64
	// Apart says that it doesn't continue the text before it.
	Apart bool
}

type characterReader interface {
	characters(page int, areas [][4]float64) ([]character, error)
}

// character is one as PDFium reads it: in reading order, which isn't the order of the page for right to left scripts.
type character struct {
	rune     rune
	box, ink [4]float64 // ink is empty for a space, and for a glyph without a known shape
	along    [2]float64 // where it leads, of length 1
	size     float64    // of its font
	made     bool       // PDFium added it, as a space or as the end of a line
	ends     bool       // the next one is on another line
	unsure   bool
	at       float64 // its middle along the line
}

const (
	maxObjects = 50_000 // on a page, looked through for replaced text
	maxMarks   = 32     // around an object
)

func (d *pdfiumDoc) characters(index int, areas [][4]float64) ([]character, error) {
	page, err := d.page(index)
	if err != nil {
		return nil, err
	}
	replaced, err := d.replacedText(page, areas)
	if err != nil {
		return nil, err
	}
	loaded, err := d.in.FPDFText_LoadPage(&requests.FPDFText_LoadPage{Page: page})
	if err != nil {
		return nil, d.check(err)
	}
	text := loaded.TextPage
	defer func() { _, _ = d.in.FPDFText_ClosePage(&requests.FPDFText_ClosePage{TextPage: text}) }()
	counted, err := d.in.FPDFText_CountChars(&requests.FPDFText_CountChars{TextPage: text})
	if err != nil {
		return nil, d.check(err)
	}
	list := make([]character, min(max(counted.Count, 0), maxChars))
	for i := range list {
		c := &list[i]
		char, err := d.in.FPDFText_GetUnicode(&requests.FPDFText_GetUnicode{TextPage: text, Index: i})
		if err != nil {
			return nil, d.check(err)
		}
		c.rune = rune(char.Unicode)
		added, err := d.in.FPDFText_IsGenerated(&requests.FPDFText_IsGenerated{TextPage: text, Index: i})
		if err != nil {
			return nil, d.check(err)
		}
		if added.IsGenerated {
			c.made, c.ends = true, c.rune != ' '
			continue
		}
		// What can't be asked for is unsure, unless PDFium crashed.
		sure := func(err error) (bool, error) {
			if err != nil && trapped(err) {
				return false, d.check(err)
			}
			c.unsure = c.unsure || err != nil
			return err == nil, nil
		}
		hyphen, err := d.in.FPDFText_IsHyphen(&requests.FPDFText_IsHyphen{TextPage: text, Index: i})
		if known, err := sure(err); err != nil {
			return nil, err
		} else if known && hyphen.IsHyphen {
			c.rune, c.ends = '-', true // PDFium has a mark of its own for one that ends a line
		}
		unknown, err := d.in.FPDFText_HasUnicodeMapError(&requests.FPDFText_HasUnicodeMapError{TextPage: text, Index: i})
		if known, err := sure(err); err != nil {
			return nil, err
		} else if known && unknown.HasUnicodeMapError {
			c.unsure = true
		}
		loose, err := d.in.FPDFText_GetLooseCharBox(&requests.FPDFText_GetLooseCharBox{TextPage: text, Index: i})
		if known, err := sure(err); err != nil {
			return nil, err
		} else if known {
			r := loose.Rect
			c.box = [4]float64{float64(r.Left), float64(r.Bottom), float64(r.Right), float64(r.Top)}
		}
		ink, err := d.in.FPDFText_GetCharBox(&requests.FPDFText_GetCharBox{TextPage: text, Index: i})
		if known, err := sure(err); err != nil {
			return nil, err
		} else if known {
			c.ink = [4]float64{ink.Left, ink.Bottom, ink.Right, ink.Top}
		}
		matrix, err := d.in.FPDFText_GetMatrix(&requests.FPDFText_GetMatrix{TextPage: text, Index: i})
		if known, err := sure(err); err != nil {
			return nil, err
		} else if known {
			c.point(float64(matrix.Matrix.A), float64(matrix.Matrix.B))
		}
		size, err := d.in.FPDFText_GetFontSize(&requests.FPDFText_GetFontSize{TextPage: text, Index: i})
		if known, err := sure(err); err != nil {
			return nil, err
		} else if known {
			c.size = math.Abs(size.FontSize) * math.Hypot(float64(matrix.Matrix.C), float64(matrix.Matrix.D))
		}
		if replaced.possible() {
			unsure, err := d.replaced(replaced, text, i)
			if err != nil {
				return nil, err
			}
			c.unsure = c.unsure || unsure
		}
	}
	return list, nil
}

func (c *character) point(x, y float64) {
	length := math.Hypot(x, y)
	if !(length > 0) || math.IsInf(length, 0) {
		c.unsure = true
		return
	}
	c.along = [2]float64{x / length, y / length}
}

// replacements has the objects of a page that a text of its author stands for, and whether one that it stands for
// touches an area. PDFium returns that text at the place of the first of them, wherever the others are.
type replacements struct {
	touched map[replacement]bool
	forms   bool // which may have such objects as well
}

type replacement struct {
	text   string
	bounds [4]float32
}

func (r replacements) possible() bool { return r.forms || len(r.touched) > 0 }

const replacementKey = "ActualText"

func (d *pdfiumDoc) replacedText(page requests.Page, areas [][4]float64) (replacements, error) {
	found := replacements{touched: map[replacement]bool{}}
	counted, err := d.in.FPDFPage_CountObjects(&requests.FPDFPage_CountObjects{Page: page})
	if err != nil {
		return found, d.check(err)
	}
	if counted.Count > maxObjects {
		found.forms = true // so that every character is asked, and one with such a text is unsure
		return found, nil
	}
	type group struct {
		bounds  [][4]float32
		touched bool
	}
	type key struct {
		text  string
		group *group
	}
	var groups []key
	before := map[string]*group{} // around the object before
	for i := range counted.Count {
		object, err := d.in.FPDFPage_GetObject(&requests.FPDFPage_GetObject{Page: page, Index: i})
		if err != nil {
			return found, d.check(err)
		}
		kind, err := d.in.FPDFPageObj_GetType(&requests.FPDFPageObj_GetType{PageObject: object.PageObject})
		if err != nil {
			return found, d.check(err)
		}
		found.forms = found.forms || kind.Type == enums.FPDF_PAGEOBJ_FORM
		texts, sure, err := d.replacementsOf(object.PageObject)
		if err != nil {
			return found, err
		}
		found.forms = found.forms || !sure
		around := map[string]*group{}
		for _, text := range texts {
			g := before[text]
			if g == nil {
				g = &group{}
				groups = append(groups, key{text, g})
			}
			around[text] = g
			bounds, known, err := d.boundsOf(object.PageObject)
			if err != nil {
				return found, err
			}
			g.bounds = append(g.bounds, bounds)
			g.touched = g.touched || !known || touches(widened(bounds), areas)
		}
		before = around
	}
	for _, k := range groups {
		for _, bounds := range k.group.bounds {
			at := replacement{k.text, bounds}
			found.touched[at] = found.touched[at] || k.group.touched
		}
	}
	return found, nil
}

// replaced says that a character comes from such a text and may stand for something in an area.
func (d *pdfiumDoc) replaced(all replacements, page references.FPDF_TEXTPAGE, index int) (bool, error) {
	object, err := d.in.FPDFText_GetTextObject(&requests.FPDFText_GetTextObject{TextPage: page, Index: index})
	if err != nil {
		if trapped(err) {
			return false, d.check(err)
		}
		return true, nil
	}
	texts, known, err := d.replacementsOf(object.TextObject)
	if err != nil || !known {
		return true, err
	}
	if len(texts) == 0 {
		return false, nil
	}
	bounds, known, err := d.boundsOf(object.TextObject)
	if err != nil || !known {
		return true, err
	}
	for _, text := range texts {
		if touched, ok := all.touched[replacement{text, bounds}]; touched || !ok {
			return true, nil
		}
	}
	return false, nil
}

// known is false when the marks can't all be read.
func (d *pdfiumDoc) replacementsOf(object references.FPDF_PAGEOBJECT) (texts []string, known bool, err error) {
	failed := func(err error) ([]string, bool, error) {
		if trapped(err) {
			return nil, false, d.check(err)
		}
		return nil, false, nil
	}
	marks, err := d.in.FPDFPageObj_CountMarks(&requests.FPDFPageObj_CountMarks{PageObject: object})
	if err != nil || marks.Count > maxMarks {
		return failed(cmp.Or(err, errors.ErrUnsupported))
	}
	for i := range marks.Count {
		mark, err := d.in.FPDFPageObj_GetMark(&requests.FPDFPageObj_GetMark{PageObject: object, Index: uint64(i)})
		if err != nil {
			return failed(err)
		}
		kind, err := d.in.FPDFPageObjMark_GetParamValueType(&requests.FPDFPageObjMark_GetParamValueType{
			PageObjectMark: mark.Mark, Key: replacementKey,
		})
		if err != nil {
			return failed(err)
		}
		if kind.ValueType == enums.FPDF_OBJECT_TYPE_UNKNOWN {
			continue // there is none
		}
		// PDFium follows a reference when it reads the text of a page, but not here.
		text, err := d.in.FPDFPageObjMark_GetParamStringValue(&requests.FPDFPageObjMark_GetParamStringValue{
			PageObjectMark: mark.Mark, Key: replacementKey,
		})
		if err != nil {
			return failed(err)
		}
		texts = append(texts, text.Value)
	}
	return texts, true, nil
}

func (d *pdfiumDoc) boundsOf(object references.FPDF_PAGEOBJECT) (bounds [4]float32, known bool, err error) {
	b, err := d.in.FPDFPageObj_GetBounds(&requests.FPDFPageObj_GetBounds{PageObject: object})
	if err != nil {
		if trapped(err) {
			return bounds, false, d.check(err)
		}
		return bounds, false, nil
	}
	return [4]float32{b.Left, b.Bottom, b.Right, b.Top}, true, nil
}

func widened(b [4]float32) [4]float64 {
	return [4]float64{float64(b[0]), float64(b[1]), float64(b[2]), float64(b[3])}
}

// A box that isn't one touches everything.
func touches(box [4]float64, areas [][4]float64) bool {
	for _, a := range areas {
		if !(box[0] > a[2] || box[2] < a[0] || box[1] > a[3] || box[3] < a[1]) {
			return true
		}
	}
	return false
}

// glyphs leaves out what touches an area, what can't be seen on the page, and what isn't certain.
func glyphs(list []character, crop [4]float64, areas [][4]float64) []Glyph {
	var found []Glyph
	joinHalves(&list)
	for i := 1; i < len(list); i++ {
		// An accent without a width of its own has no usable box. It shares that of its letter.
		c, letter := &list[i], list[i-1]
		if unicode.Is(unicode.M, c.rune) && !c.made && !letter.made && max(c.box[2]-c.box[0], c.box[3]-c.box[1]) < c.size/4 {
			c.box = letter.box
		}
	}
	for len(list) > 0 {
		end := 1
		for end < len(list) && !list[end-1].ends && list[end].continues(list[end-1]) {
			end++
		}
		found = append(found, lineGlyphs(list[:end], crop, areas)...)
		list = list[end:]
	}
	return found
}

// joinHalves puts together what PDFium returns as two halves, which are the wrong way round in text from right to left.
func joinHalves(list *[]character) {
	joined := (*list)[:0]
	for _, c := range *list {
		if n := len(joined); n > 0 && joined[n-1].box == c.box {
			before := joined[n-1].rune
			for _, pair := range [2][2]rune{{before, c.rune}, {c.rune, before}} {
				if whole := utf16.DecodeRune(pair[0], pair[1]); whole != unicode.ReplacementChar {
					joined[n-1].rune = whole
					joined[n-1].unsure = joined[n-1].unsure || c.unsure
					before = 0
					break
				}
			}
			if before == 0 {
				continue
			}
		}
		joined = append(joined, c)
	}
	*list = joined
}

// continues says that c is on the same line as the one before it, as far as its direction tells.
func (c character) continues(before character) bool {
	return c.made || before.made || c.along[0]*before.along[0]+c.along[1]*before.along[1] > 0.999
}

func lineGlyphs(list []character, crop [4]float64, areas [][4]float64) []Glyph {
	last := 0.0
	backwards := false
	for i := range list {
		c := &list[i]
		if !c.made {
			last = (c.box[0]+c.box[2])/2*c.along[0] + (c.box[1]+c.box[3])/2*c.along[1]
			backwards = backwards || rightToLeft(c.rune)
		}
		c.at = last
	}
	if backwards {
		list = asDrawn(list)
	}
	var found []Glyph
	apart, space := true, false
	for i := 0; i < len(list); i++ {
		c := list[i]
		if c.made {
			space = !c.ends
			continue
		}
		// One shape can stand for several characters. They share its width.
		same := 1
		for i+same < len(list) && !list[i+same].made && list[i+same].box == c.box && list[i+same].along == c.along {
			same++
		}
		for part := range same {
			g, ok := list[i+part].glyph(crop, areas)
			if !ok {
				apart, space = true, false
				continue
			}
			g.Width /= float64(same)
			g.X += float64(part) * g.Width * c.along[0]
			g.Y += float64(part) * g.Width * c.along[1]
			if len(found) > 0 && space && !apart {
				before := found[len(found)-1]
				gap := (g.X-before.X)*c.along[0] + (g.Y-before.Y)*c.along[1] - before.Width
				if gap > 0 {
					before.X += before.Width * c.along[0]
					before.Y += before.Width * c.along[1]
					before.Rune, before.Width, before.Apart = ' ', gap, false
					found = append(found, before)
				} else {
					apart = true
				}
			}
			g.Apart = apart
			apart, space = false, false
			found = append(found, g)
		}
		i += same - 1
	}
	return found
}

func rightToLeft(r rune) bool {
	properties, _ := bidi.LookupRune(r)
	return properties.Class() == bidi.R || properties.Class() == bidi.AL
}

// asDrawn puts a line with text from right to left into the order of the page, from left to right. Readers of a file
// turn it round again.
func asDrawn(list []character) []character {
	type cluster struct {
		at    float64
		parts []character
	}
	var clusters []cluster
	for i, c := range list {
		if properties, _ := bidi.LookupRune(c.rune); properties.IsBracket() {
			// PDFium has mirrored it where it reads backwards.
			if i+1 < len(list) && list[i+1].at < c.at || i+1 == len(list) && i > 0 && list[i-1].at > c.at {
				c.rune = []rune(bidi.ReverseString(string(c.rune)))[0]
			}
		}
		if n := len(clusters); n > 0 && !c.made {
			if first := clusters[n-1].parts[0]; !first.made && (unicode.Is(unicode.M, c.rune) || first.box == c.box) {
				clusters[n-1].parts = append(clusters[n-1].parts, c)
				continue
			}
		}
		at := c.at
		if c.made && i+1 < len(list) {
			at = (c.at + list[i+1].at) / 2
		}
		clusters = append(clusters, cluster{at, []character{c}})
	}
	slices.SortStableFunc(clusters, func(a, b cluster) int { return cmp.Compare(a.at, b.at) })
	drawn := make([]character, 0, len(list))
	for _, c := range clusters {
		if rightToLeft(c.parts[0].rune) {
			slices.Reverse(c.parts)
		}
		drawn = append(drawn, c.parts...)
	}
	return drawn
}

// glyph returns false for a character that must not be written again.
func (c character) glyph(crop [4]float64, areas [][4]float64) (Glyph, bool) {
	wide, high := c.box[2]-c.box[0], c.box[3]-c.box[1]
	x, y := (c.box[0]+c.box[2])/2, (c.box[1]+c.box[3])/2
	if c.unsure || !certain(c.rune) || !(wide >= 0 && high >= 0 && wide+high > 0) || math.IsInf(wide+high, 0) ||
		!inside(x, y, [][4]float64{crop}) || c.touches(areas) {
		return Glyph{}, false
	}
	// The box stands around the turned character, so its sides are sums of parts of both of its measures.
	across, down := math.Abs(c.along[0]), math.Abs(c.along[1])
	both := (wide + high) / (across + down)
	width := both - 1.17*c.size // halfway between two quarter turns both sides are the same
	if math.Abs(across-down) > 0.1 {
		width = (both + (wide-high)/(across-down)) / 2
	}
	width = max(width, 0)
	height := both - width
	if !(height > 0) {
		return Glyph{}, false
	}
	return Glyph{
		Rune: c.rune, Width: width, Height: height, Angle: math.Atan2(c.along[1], c.along[0]),
		X: x - c.along[0]*width/2 + c.along[1]*height/2,
		Y: y - c.along[1]*width/2 - c.along[0]*height/2,
	}, true
}

func certain(r rune) bool {
	const lastTwo = 0xfffe // of each plane stand for no character
	return r >= ' ' && r <= unicode.MaxRune && r != unicode.ReplacementChar && r&lastTwo != lastTwo &&
		(r < 0xfdd0 || r > 0xfdef) && !unicode.In(r, unicode.Cc, unicode.Cs, unicode.Co)
}

// touches goes by the shape of the character. The box around a line of text often reaches into the lines next to it, so
// of that only the middle half counts, unless the shape isn't known.
func (c character) touches(areas [][4]float64) bool {
	inked := c.ink[2] > c.ink[0] && c.ink[3] > c.ink[1]
	if inked && touches(c.ink, areas) {
		return true
	}
	body := c.box
	if inked || unicode.IsSpace(c.rune) {
		switch across, down := math.Abs(c.along[0]), math.Abs(c.along[1]); {
		case down < 0.1:
			quarter := (body[3] - body[1]) / 4
			body[1], body[3] = body[1]+quarter, body[3]-quarter
		case across < 0.1:
			quarter := (body[2] - body[0]) / 4
			body[0], body[2] = body[0]+quarter, body[2]-quarter
		}
	}
	return touches(body, areas)
}
