package pdfwrite

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/Conava/dux-pdf/core/internal/appearance"
	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
)

var subtypes = map[doc.Kind]types.Name{
	doc.Highlight: "Highlight", doc.Underline: "Underline", doc.Strikeout: "StrikeOut",
	doc.Note: "Text", doc.Ink: "Ink", doc.TextBox: "FreeText", doc.Redact: "Redact",
}

type writer struct {
	*file
	pictures map[[32]byte]types.IndirectRef // by their pixels
}

func (w *writer) add(o types.Object) (types.IndirectRef, error) {
	number, err := w.InsertObject(o)
	if err != nil {
		return types.IndirectRef{}, err
	}
	w.Write.IncrementWithObjNr(number)
	return *types.NewIndirectRef(number, 0), nil
}

func (w *writer) rewrite(ref types.IndirectRef) { w.Write.IncrementWithObjNr(ref.ObjectNumber.Value()) }

func (w *writer) page(index int, p Page) error {
	page, list, err := w.annots(index)
	if err != nil {
		return err
	}
	relist := len(p.Added)+len(p.Deleted) > 0
	if _, err := w.answeredRefs(list, p); err != nil {
		return err
	}
	// The indexes of the file count, which the changes below move.
	inFile := slices.Clone(list)
	var top types.Array
	moved := slices.Clone(p.Deleted)
	for _, o := range p.Changed {
		if o.Annot.Field != nil {
			continue
		}
		if o.Index >= len(list) || o.Index >= len(p.Originals) {
			return fmt.Errorf("no annotation %d", o.Index)
		}
		annot, err := w.DereferenceDict(list[o.Index])
		if err != nil {
			return err
		}
		if annot == nil {
			return fmt.Errorf("annotation %d is empty", o.Index)
		}
		if err := w.change(annot, &p.Originals[o.Index].Annot, &o.Annot, o.Look); err != nil {
			return err
		}
		if ref, ok := list[o.Index].(types.IndirectRef); ok {
			w.rewrite(ref)
		} else {
			list[o.Index], relist = annot, true
		}
		if o.Look {
			// A changed look is drawn over the other annotations, so it has to be above them here too.
			top, relist = append(top, list[o.Index]), true
			moved = append(moved, o.Index)
		}
	}
	if !relist {
		return nil
	}
	slices.Sort(moved)
	for _, at := range slices.Backward(moved) {
		if at >= len(list) {
			return fmt.Errorf("no annotation %d", at)
		}
		list = slices.Delete(list, at, at+1)
	}
	list = append(list, top...)
	added, replies := map[string]types.IndirectRef{}, map[string]types.Dict{}
	for i := range p.Added {
		a := &p.Added[i]
		var annot types.Dict
		if a.IsReply() {
			annot = w.reply(a, w.pages[index])
			replies[a.ID] = annot
		} else if annot, err = w.annot(a, w.pages[index]); err != nil {
			return err
		}
		ref, err := w.add(annot)
		if err != nil {
			return err
		}
		added[a.ID] = ref
		list = append(list, ref)
	}
	if err := answer(inFile, p, added, replies); err != nil {
		return err
	}
	return w.relist(index, page, list)
}

// Text boxes that don't say how they stand get the quarter turns from before the page was turned, since their text
// counts as upright on the page as the file has it. What can't be read stays as it is.
func (w *writer) keepUpright(index, turned int) error {
	page, list, err := w.annots(index)
	if err != nil {
		return err
	}
	before := -turned
	if now := page.IntEntry("Rotate"); now != nil {
		before += *now / 90
	}
	relist := false
	for i, entry := range list {
		annot, err := w.DereferenceDict(entry)
		if err != nil || annot == nil {
			continue
		}
		kind := annot.Subtype()
		if kind == nil || *kind != string(subtypes[doc.TextBox]) {
			continue
		}
		said, err := w.DereferenceStringOrHexLiteral(annot[engine.UprightKey], model.V10, nil)
		if _, usable := engine.ParseUpright(said); usable && err == nil {
			continue
		}
		annot[engine.UprightKey] = quarters(before)
		if ref, ok := entry.(types.IndirectRef); ok {
			w.rewrite(ref)
		} else {
			list[i], relist = annot, true
		}
	}
	if !relist {
		return nil
	}
	return w.relist(index, page, list)
}

func quarters(turns int) types.StringLiteral {
	return types.StringLiteral(strconv.Itoa((turns%4 + 4) % 4))
}

func (w *writer) annot(a *doc.Annot, page types.IndirectRef) (types.Dict, error) {
	d := types.Dict{
		"Type": types.Name("Annot"), "Subtype": subtypes[a.Kind], "P": page, "F": types.Integer(4),
		"NM": text(a.NM), "Contents": text(a.Text),
	}
	if a.Author != "" {
		d["T"] = text(a.Author)
	}
	if !a.Created.IsZero() {
		d["CreationDate"] = date(a.Created)
	}
	switch a.Kind {
	case doc.Highlight, doc.Underline, doc.Strikeout, doc.Redact:
		points := make(types.Array, 0, 8*len(a.Quads))
		for i := range a.Quads {
			points = append(points, numbers(a.Quads[i][:])...)
		}
		d["QuadPoints"] = points
		if a.Kind == doc.Redact {
			d["IC"] = types.Array{types.Integer(0), types.Integer(0), types.Integer(0)} // of the area once it is gone
			delete(d, "F")                                                              // it isn't printed
		}
	case doc.Note:
		d["Name"] = types.Name("Comment")
	}
	return d, w.look(d, a)
}

// Everything that doesn't differ between old and a stays in d.
func (w *writer) change(d types.Dict, old, a *doc.Annot, look bool) error {
	if a.Text != old.Text {
		d["Contents"] = text(a.Text)
		// The same text with formatting, which other apps would show instead.
		delete(d, "RC")
	}
	if !a.Modified.IsZero() {
		d["M"] = date(a.Modified)
	}
	if !look {
		return nil
	}
	if a.Kind == doc.TextBox {
		if a.Color != old.Color || a.FontSize != old.FontSize {
			delete(d, "RC")
			delete(d, "DS")
		}
		// What is drawn is written again. /LE, /IC and /BE stay as the file has them.
		delete(d, "CL")
		delete(d, "IT")
		if a.Extra().Ending == "" {
			delete(d, "LE")
		}
		if cloud, err := w.cloud(d); err != nil {
			return err
		} else if a.Extra().Cloud == 0 && cloud > 0 {
			delete(d, "BE")
		}
	}
	return w.look(d, a)
}

// look also writes what other apps need to draw the annotation themselves.
func (w *writer) look(d types.Dict, a *doc.Annot) error {
	if !a.Modified.IsZero() {
		d["M"] = date(a.Modified)
	}
	form, err := appearance.Build(*a)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDraw, err)
	}
	ref, err := w.xobject(&form)
	if err != nil {
		return err
	}
	d["AP"] = types.Dict{"N": ref}
	delete(d, "AS")
	d["Rect"] = numbers(form.BBox[:])

	switch a.Kind {
	case doc.TextBox:
		c := components(a.Color)
		d["DA"] = types.StringLiteral(fmt.Sprintf("%s %s %s rg /Helv %s Tf", decimal(c[0]), decimal(c[1]), decimal(c[2]), decimal(math.Round(a.FontSize*1000)/1000)))
		insets := []float64{
			a.Rect[0] - form.BBox[0], form.BBox[3] - a.Rect[3], form.BBox[2] - a.Rect[2], a.Rect[1] - form.BBox[1],
		}
		delete(d, engine.PaddingKey)
		delete(d, engine.KneeKey)
		if extras := a.Extra(); extras != (doc.Extras{}) {
			d[engine.PaddingKey] = types.StringLiteral(decimal(a.Padding))
			if extras.Knee != nil {
				d[engine.KneeKey] = types.StringLiteral(engine.TipEntry(*extras.Knee, form.BBox))
			}
			// Other apps draw a cloud around this box.
			edge := a.Padding + a.Border/2
			d["RD"] = numbers([]float64{
				insets[0] - edge, insets[1] - edge, insets[2] - edge, insets[3] - edge,
			})
		} else {
			d["RD"] = numbers(insets)
		}
		// PDFium can't read lists of numbers.
		d[engine.InsetsKey] = types.StringLiteral(strings.Join([]string{
			decimal(insets[0]), decimal(insets[1]), decimal(insets[2]), decimal(insets[3]),
		}, " "))
		// The color entry of a text box is its background.
		delete(d, "C")
		if a.Fill != "" {
			d["C"] = colorArray(a.Fill)
		}
		// Without an entry other apps draw a border.
		border := types.Dict{"Type": types.Name("Border"), "S": types.Name("S"), "W": number(a.Border)}
		if len(a.Dash) > 0 {
			border["S"], border["D"] = types.Name("D"), numbers(a.Dash)
		}
		d["BS"] = border
		delete(d, "Border")
		if a.Radius > 0 {
			// BS wins over Border, so both say the same. Only Border has room for round corners.
			line := types.Array{number(a.Radius), number(a.Radius), number(a.Border)}
			if len(a.Dash) > 0 {
				line = append(line, numbers(a.Dash))
			}
			d["Border"] = line
		}
		if form.Callout != nil {
			d["CL"], d["IT"] = numbers(form.Callout), types.Name("FreeTextCallout")
		}
		delete(d, engine.TipKey)
		if a.Tip != nil {
			d[engine.TipKey] = types.StringLiteral(engine.TipEntry(*a.Tip, form.BBox))
		}
		d[engine.UprightKey] = quarters(a.Rotation)
		delete(d, engine.BorderColorKey)
		if a.BorderColor != "" {
			d[engine.BorderColorKey] = types.StringLiteral(a.BorderColor)
		}
		return nil
	case doc.Ink:
		strokes := make(types.Array, len(a.Strokes))
		for i, stroke := range a.Strokes {
			strokes[i] = numbers(stroke)
		}
		d["InkList"] = strokes
		border, err := w.DereferenceDict(d["BS"])
		if err != nil {
			return err
		}
		if border == nil {
			border = types.Dict{"Type": types.Name("Border"), "S": types.Name("S")}
		} else {
			if err := w.spend(elements(border, 0)); err != nil {
				return err
			}
			border = border.Clone().(types.Dict)
		}
		border["W"] = number(a.Width)
		d["BS"] = border
	}
	if a.Color != "" {
		d["C"] = colorArray(a.Color)
	}
	return nil
}

func (w *writer) xobject(form *appearance.Form) (types.IndirectRef, error) {
	resources := types.Dict{}
	if form.Blend != "" {
		resources["ExtGState"] = types.Dict{form.Blend: types.Dict{
			"Type": types.Name("ExtGState"), "BM": types.Name(form.Blend), "ca": number(form.Opacity),
		}}
	}
	if len(form.Pictures) > 0 {
		objects := types.Dict{}
		for i, picture := range form.Pictures {
			ref, err := w.picture(picture)
			if err != nil {
				return types.IndirectRef{}, err
			}
			objects[appearance.PictureName(i)] = ref
		}
		resources["XObject"] = objects
	}
	return w.stream(form.Content, types.Dict{
		"Type": types.Name("XObject"), "Subtype": types.Name("Form"), "BBox": numbers(form.BBox[:]), "Resources": resources,
	})
}

func (w *writer) picture(p *appearance.Picture) (types.IndirectRef, error) {
	sum := sha256.New()
	fmt.Fprintf(sum, "%d %d ", p.Width, p.Height)
	sum.Write(p.RGB)
	sum.Write(p.Alpha)
	key := [32]byte(sum.Sum(nil))
	if ref, ok := w.pictures[key]; ok {
		return ref, nil
	}
	entries := func(space types.Name) types.Dict {
		return types.Dict{
			"Type": types.Name("XObject"), "Subtype": types.Name("Image"), "Width": types.Integer(p.Width),
			"Height": types.Integer(p.Height), "BitsPerComponent": types.Integer(8), "ColorSpace": space,
		}
	}
	mask, err := w.stream(p.Alpha, entries("DeviceGray"))
	if err != nil {
		return types.IndirectRef{}, err
	}
	colors := entries("DeviceRGB")
	colors["SMask"] = mask
	ref, err := w.stream(p.RGB, colors)
	if err != nil {
		return types.IndirectRef{}, err
	}
	w.pictures[key] = ref
	return ref, nil
}

func (w *writer) stream(data []byte, entries types.Dict) (types.IndirectRef, error) {
	stream, err := w.NewStreamDictForBuf(data)
	if err != nil {
		return types.IndirectRef{}, err
	}
	for key, value := range entries {
		stream.Dict[key] = value
	}
	if err := stream.Encode(); err != nil {
		return types.IndirectRef{}, err
	}
	return w.add(*stream)
}

// Text that isn't plain ASCII is written as UTF-16.
func text(s string) types.Object {
	ascii := true
	for i := range len(s) {
		ascii = ascii && (s[i] >= ' ' && s[i] < 0x7f || s[i] == '\n')
	}
	if ascii {
		if escaped, err := types.Escape(s); err == nil {
			return types.StringLiteral(*escaped)
		}
	}
	data := []byte{0xfe, 0xff}
	for _, unit := range utf16.Encode([]rune(s)) {
		data = append(data, byte(unit>>8), byte(unit))
	}
	return types.NewHexLiteral(data)
}

func date(t time.Time) types.StringLiteral { return types.StringLiteral(types.DateString(t)) }

func newFileID() types.HexLiteral {
	id := make([]byte, 16)
	_, _ = rand.Read(id) // never fails
	return types.NewHexLiteral(id)
}

func numbers(list []float64) types.Array {
	array := make(types.Array, len(list))
	for i, n := range list {
		array[i] = number(n)
	}
	return array
}

// Whole numbers are written without decimals, which pdfcpu wouldn't do.
func number(n float64) types.Object {
	n = math.Round(n*1000) / 1000
	if n == math.Trunc(n) {
		return types.Integer(n)
	}
	return types.Float(n)
}

func colorArray(color string) types.Array {
	c := components(color)
	return types.Array{types.Float(c[0]), types.Float(c[1]), types.Float(c[2])}
}

func decimal(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

// Anything but #rrggbb is black.
func components(color string) [3]float64 {
	if len(color) != 7 {
		return [3]float64{}
	}
	value, err := strconv.ParseUint(color[1:], 16, 32)
	if err != nil {
		return [3]float64{}
	}
	// Rounded up, since some readers cut off instead of rounding when they turn it back into 0 to 255.
	part := func(n uint64) float64 { return math.Ceil(float64(n&0xff)/255*1e5) / 1e5 }
	return [3]float64{part(value >> 16), part(value >> 8), part(value)}
}
