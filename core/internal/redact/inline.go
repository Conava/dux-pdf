package redact

import (
	"bytes"
)

var longKeys = map[Name]Name{
	"BPC": "BitsPerComponent", "CS": "ColorSpace", "D": "Decode", "DP": "DecodeParms", "F": "Filter", "H": "Height",
	"IM": "ImageMask", "I": "Interpolate", "W": "Width", "L": "Length",
}

var longSpaces = map[Name]Name{"G": "DeviceGray", "RGB": "DeviceRGB", "CMYK": "DeviceCMYK", "I": "Indexed"}

// inlineImage handles an image inside of the content. When an area meets it, it becomes an image of its own.
func (w *walker) inlineImage(l *lexer) {
	d, data, ok := w.inlineData(l, w.scope, false)
	if !ok {
		unsure("a damaged image in the content")
	}
	w.interrupts()
	box, needs := w.st.ctm.box(rect{0, 0, 1, 1}), w.imageNeeds(d)
	if w.goesUnseen(box) {
		w.dropped()
		return
	}
	if w.overImage() {
		made, visible := w.image(&Stream{Dict: d, Data: data})
		if !visible {
			w.dropped()
			return
		}
		if made != nil {
			w.noteShown(box)
			w.put(made, needs)
			return
		}
	}
	w.noteShown(box)
	space, _ := d["ColorSpace"].(Name)
	out := []byte("BI")
	for _, key := range sortedKeys(d) {
		value := d[key]
		if key == "ColorSpace" && space == "" {
			name := w.scope.new("ColorSpace", value)
			w.scope.use("ColorSpace", name)
			value = name
		}
		if key != "Type" && key != "Subtype" {
			out = append(appendValue(append(out, ' '), key), ' ')
			out = appendValue(out, value)
		}
	}
	out = append(append(out, " ID "...), data...)
	w.step(piece{raw: append(out, "\nEI"...), kind: isShown, needs: needs})
}

// inlineData reads what is between BI and EI, with the names as they are for other images. Where the data ends follows
// from the data itself, since two letters in it can look like the end. guess allows to trust them where that is too
// hard, which is fine as long as nothing is written from it.
func (r *run) inlineData(l *lexer, s *scope, guess bool) (d Dict, data []byte, ok bool) {
	start := l.at
	d = Dict{"Subtype": Name("Image")}
	for {
		value, more, err := l.next(0)
		if err != nil || !more {
			return nil, nil, false
		}
		if value == keyword("ID") {
			break
		}
		key, isName := value.(Name)
		value, more, err = l.next(0)
		if _, isWord := value.(keyword); err != nil || !more || !isName || isWord {
			return nil, nil, false
		}
		if long, short := longKeys[key]; short {
			key = long
		}
		if _, twice := d[key]; twice {
			return nil, nil, false
		}
		switch key {
		case "BitsPerComponent", "ColorSpace", "Decode", "DecodeParms", "Filter", "Height", "ImageMask", "Interpolate", "Width":
			d[key] = value
		}
	}
	switch space := d["ColorSpace"].(type) {
	case Name:
		d["ColorSpace"] = s.longSpace(space)
	case Array:
		list := make(Array, len(space))
		for i, entry := range space {
			list[i] = entry
			if name, isName := entry.(Name); isName {
				list[i] = s.longSpace(name)
			}
		}
		d["ColorSpace"] = list
	}
	if l.at >= len(l.src) || !isSpace(l.src[l.at]) {
		return nil, nil, false
	}
	l.at++
	rest := l.src[l.at:]
	length := r.inlineLength(d, rest, guess)
	if length < 0 || length > len(rest) {
		return nil, nil, false
	}
	data = rest[:length]
	l.at += length
	l.skipSpace()
	if value, _, err := l.next(0); err != nil || value != keyword("EI") {
		return nil, nil, false
	}
	for _, joint := range l.joints {
		if joint >= start && joint < l.at {
			return nil, nil, false
		}
	}
	return d, data, true
}

// longSpace returns what a name stands for in an image inside of the content.
func (s *scope) longSpace(name Name) any {
	if long, short := longSpaces[name]; short {
		return long
	}
	if s != nil {
		if value := s.find("ColorSpace", name); value != nil {
			return value
		}
	}
	return name
}

func (r *run) inlineLength(d Dict, data []byte, guess bool) int {
	steps := r.steps(d)
	if len(steps) > 0 {
		switch first := steps[0]; first.name {
		case "DCTDecode":
			return photoLength(data)
		case "CCITTFaxDecode":
			if guess {
				return beforeEnd(data)
			}
			return -1
		default:
			most := maxOther
			_, used := r.undo(step{name: first.name}, data, most)
			r.spend(max(used, 0) / 16)
			if first.name == "FlateDecode" && used >= 0 {
				// Up to four bytes of a checksum.
				if end := beforeEnd(data[used:]); end >= 0 && end <= 4 {
					return used + end
				}
				return -1
			}
			return used
		}
	}
	width, height := r.side(d["Width"]), r.side(d["Height"])
	depth, colors := int(r.number(d["BitsPerComponent"], 8)), 1
	if d["ImageMask"] == true {
		depth = 1
	} else {
		if depth < 1 || depth > 16 {
			return -1
		}
		colors = len(r.colorSpace(d["ColorSpace"], depth))
	}
	return (width*colors*depth + 7) / 8 * height
}

// beforeEnd returns where the next EI is that stands alone.
func beforeEnd(data []byte) int {
	for from := 0; ; {
		at := bytes.Index(data[from:], []byte("EI"))
		if at < 0 {
			return -1
		}
		at += from
		if after := at + 2; (after == len(data) || isSpace(data[after])) && (at == 0 || isSpace(data[at-1])) {
			return max(at-1, 0)
		}
		from = at + 1
	}
}

// photoLength follows the parts of a JPEG to its end.
func photoLength(data []byte) int {
	for at := 2; at+4 <= len(data); {
		if data[at] != 0xff {
			return -1
		}
		kind := data[at+1]
		switch kind {
		case 0xff:
			at++
			continue
		case 0xd9:
			return at + 2
		}
		at += 2 + int(data[at+2])<<8 + int(data[at+3])
		if kind != 0xda {
			continue
		}
		for at+1 < len(data) && (data[at] != 0xff || data[at+1] == 0 || data[at+1] >= 0xd0 && data[at+1] <= 0xd7) {
			at++
		}
		if at+1 < len(data) && data[at+1] == 0xd9 {
			return at + 2
		}
	}
	return -1
}
