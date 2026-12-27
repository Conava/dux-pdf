package pdfwrite

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

func (r *formReader) button(p *doc.Place, n *formNode, field int) {
	looks := as[types.Dict](r, as[types.Dict](r, n.dict["AP"])["N"])
	r.charge(len(looks))
	if r.err != nil {
		return
	}
	at := len(r.form.Fields[field].Places)
	state, _ := r.text(n.dict["AS"], maxFieldText)
	for _, key := range slices.Sorted(maps.Keys(looks)) {
		name, _ := r.text(types.Name(key), maxFieldText)
		if name == "" {
			continue
		}
		if name != stateOff && (p.On == "" || name == state) {
			p.On = name
		}
		// An empty look is right for a box that isn't ticked. For a ticked one it means that viewers draw it.
		if stream, ok := r.at(looks[key]).(types.StreamDict); ok && (name == stateOff || len(stream.Raw) > 0) {
			p.States = append(p.States, name)
		}
	}
	if p.On == "" && state != stateOff {
		p.On = state
	}
	if p.On == "" {
		p.On = "Yes"
		if r.form.Fields[field].Type == doc.Radio {
			p.On = strconv.Itoa(at)
		}
	}
	if state != "" {
		r.chosen[doc.Spot{Field: field, Place: at}] = state
	}
	// With this list the states are only numbers of its entries.
	p.Export = p.On
	list, _ := r.inherited(n, "Opt").(types.Array)
	if entry, err := strconv.Atoi(p.On); err == nil && entry >= 0 && entry < len(list) {
		p.Export, _ = r.text(list[entry], maxFieldText)
	}
}

func (r *formReader) look(n *formNode, kind doc.FieldType) doc.FieldLook {
	look := doc.FieldLook{}
	if rect := r.numbers(n.dict["Rect"], 4); len(rect) == 4 {
		look.Rect = [4]float64{min(rect[0], rect[2]), min(rect[1], rect[3]), max(rect[0], rect[2]), max(rect[1], rect[3])}
	}
	written, _ := r.text(cmp.Or(r.inherited(n, "DA"), r.common["DA"]), maxFieldText)
	look.Color, look.Size = textLook(written)
	align, _ := r.at(cmp.Or(r.inherited(n, "Q"), r.common["Q"])).(types.Integer)
	if align >= 0 && align <= types.Integer(doc.AlignRight) {
		look.Align = doc.Align(align)
	}
	if flags := r.flags(n); kind == doc.TextField {
		look.Multiline = flags&flagMultiline != 0
		if boxes, ok := r.number(r.inherited(n, "MaxLen")); ok && boxes >= 1 && boxes <= maxComb && flags&flagComb != 0 && !look.Multiline {
			look.Comb = int(boxes)
		}
	}
	style := as[types.Dict](r, n.dict["MK"])
	if turned := as[types.Integer](r, style["R"]).Value(); turned%90 == 0 {
		look.Turns = (turned/90%4 + 4) % 4
	}
	look.Fill = r.color(style["BG"])
	if look.BorderColor = r.color(style["BC"]); look.BorderColor != "" {
		r.border(&look, n.dict)
	}
	if kind == doc.Checkbox || kind == doc.Radio {
		look.Mark = doc.CheckMark
		if kind == doc.Radio {
			look.Mark = doc.CircleMark
		}
		// These are the signs of the font ZapfDingbats.
		sign, _ := r.text(style["CA"], maxFieldText)
		if mark := map[string]doc.Mark{
			"4": doc.CheckMark, "8": doc.CrossMark, "l": doc.CircleMark, "n": doc.SquareMark, "u": doc.DiamondMark, "H": doc.StarMark,
		}[sign]; mark != "" {
			look.Mark = mark
		}
	}
	return look
}

func (r *formReader) border(look *doc.FieldLook, d types.Dict) {
	look.Border, look.BorderStyle = defaultBorder, doc.SolidBorder
	var dash types.Object
	if style := as[types.Dict](r, d["BS"]); style != nil {
		if width, ok := r.number(style["W"]); ok {
			look.Border = width
		}
		if found := map[types.Name]doc.BorderStyle{
			"D": doc.DashedBorder, "B": doc.BeveledBorder, "I": doc.InsetBorder, "U": doc.UnderlineBorder,
		}[as[types.Name](r, style["S"])]; found != "" {
			look.BorderStyle = found
		}
		dash = style["D"]
	} else if border := r.list(d["Border"]); len(border) >= 3 {
		if width, ok := r.number(border[2]); ok {
			look.Border = width
		}
		if len(border) > 3 {
			dash, look.BorderStyle = border[3], doc.DashedBorder
		}
	}
	if look.Border <= 0 {
		look.Border, look.BorderColor, look.BorderStyle = 0, "", ""
		return
	}
	if look.BorderStyle == doc.DashedBorder {
		const most = 8
		look.Dash = r.numbers(dash, most)
		total := 0.0
		for _, length := range look.Dash {
			total += length
			if length < 0 {
				total = math.Inf(-1)
			}
		}
		if total <= 0 {
			look.Dash = []float64{defaultDash}
		}
	}
}

func (r *formReader) color(o types.Object) string { return hexColor(r.numbers(o, 5)) }

func hexColor(c []float64) string {
	switch len(c) {
	case 1:
		c = []float64{c[0], c[0], c[0]}
	case 3:
	case 4:
		c = []float64{(1 - c[0]) * (1 - c[3]), (1 - c[1]) * (1 - c[3]), (1 - c[2]) * (1 - c[3])}
	default:
		return ""
	}
	part := func(v float64) int { return int(math.Round(min(max(v, 0), 1) * 255)) }
	return fmt.Sprintf("#%02x%02x%02x", part(c[0]), part(c[1]), part(c[2]))
}

func textLook(line string) (color string, size float64) {
	color = "#000000"
	var numbers []float64
	for _, word := range strings.Fields(strings.ReplaceAll(line, "/", " /")) {
		n, err := strconv.ParseFloat(word, 64)
		if err == nil && math.Abs(n) <= farthest {
			numbers = append(numbers, n)
			continue
		}
		count := map[string]int{"g": 1, "rg": 3, "k": 4, "Tf": 1}[word]
		if count > 0 && len(numbers) >= count {
			used := numbers[len(numbers)-count:]
			if word != "Tf" {
				color = hexColor(used)
			} else if size = math.Abs(used[0]); size > largestFontSize {
				size = 0
			}
		}
		numbers = nil
	}
	return color, size
}
