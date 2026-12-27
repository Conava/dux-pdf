package redact

import (
	"bytes"
	"compress/flate"
	"encoding/ascii85"
	"io"
	"math"

	"golang.org/x/image/tiff/lzw"
)

// step is one filter with its settings.
type step struct {
	name  Name
	parms Dict
}

var shortFilters = map[Name]Name{
	"AHx": "ASCIIHexDecode", "A85": "ASCII85Decode", "LZW": "LZWDecode", "Fl": "FlateDecode", "RL": "RunLengthDecode",
	"CCF": "CCITTFaxDecode", "DCT": "DCTDecode",
}

func (r *run) steps(d Dict) []step {
	filters, parms := r.get(either(d, "Filter", "F")), r.get(either(d, "DecodeParms", "DP"))
	names, ok := filters.(Array)
	if !ok {
		if filters == nil {
			return nil
		}
		names, parms = Array{filters}, Array{parms}
	}
	settings, _ := parms.(Array)
	if len(names) > 8 {
		unsure("too many filters")
	}
	steps := make([]step, len(names))
	for i := range names {
		name := r.name(names[i])
		if long, ok := shortFilters[name]; ok {
			name = long
		}
		steps[i].name = name
		if i < len(settings) {
			steps[i].parms, _ = get[Dict](r, settings[i])
		}
	}
	return steps
}

func either(d Dict, long, short Name) any {
	if value, ok := d[long]; ok {
		return value
	}
	return d[short]
}

// decode undoes the filters. When the last one is for images, it is returned with the data that it needs.
func (r *run) decode(d Dict, data []byte, most int) (out []byte, image *step) {
	if _, external := d["F"].(String); external {
		unsure("a stream in another file")
	}
	steps := r.steps(d)
	for i, s := range steps {
		r.spend(1 + len(data)/64)
		switch s.name {
		case "DCTDecode", "CCITTFaxDecode", "JBIG2Decode", "JPXDecode":
			if i != len(steps)-1 {
				unsure("an image in a wrong filter")
			}
			return data, &steps[i]
		}
		var used int
		data, used = r.undo(s, data, most)
		if used < 0 {
			unsure("data that can't be unpacked")
		}
	}
	return data, nil
}

// undo returns the unpacked data, and how much of the input it took, or -1 when that is damaged.
func (r *run) undo(s step, data []byte, most int) (out []byte, used int) {
	in := bytes.NewReader(data)
	var err error
	all := func(from io.Reader) {
		out, err = io.ReadAll(io.LimitReader(from, int64(most)+1))
	}
	predicted := false
	switch s.name {
	case "FlateDecode":
		// The checksum at the end is wrong or missing in some files, and no program minds.
		if len(data) < 2 || data[0]&15 != 8 || (int(data[0])<<8|int(data[1]))%31 != 0 || data[1]&32 != 0 {
			return nil, -1
		}
		_, _ = in.Seek(2, io.SeekStart)
		all(flate.NewReader(in))
		predicted = true
	case "LZWDecode":
		if r.number(s.parms["EarlyChange"], 1) != 1 {
			unsure("an unusual filter")
		}
		all(lzw.NewReader(in, lzw.MSB, 8))
		predicted = true
	case "ASCIIHexDecode":
		end := bytes.IndexByte(data, '>')
		if end < 0 {
			return nil, -1
		}
		l := &lexer{src: append([]byte{'<'}, data[:end+1]...)}
		value, _, failed := l.next(0)
		text, _ := value.(String)
		return text, usedUnless(failed, end+1)
	case "ASCII85Decode":
		end := bytes.Index(data, []byte("~>"))
		if end < 0 {
			return nil, -1
		}
		all(ascii85.NewDecoder(bytes.NewReader(bytes.TrimPrefix(bytes.TrimSpace(data[:end]), []byte("<~")))))
		in = bytes.NewReader(data[end+2:])
	case "RunLengthDecode":
		out, used = unrun(data, most)
		if used < 0 {
			return nil, -1
		}
		in = bytes.NewReader(data[used:])
	default:
		unsure("an unknown filter")
	}
	if len(out) > most {
		unsure("data that unpacks into too much")
	}
	if err != nil {
		return nil, -1
	}
	if predicted {
		out = r.unpredicted(s.parms, out)
	}
	return out, len(data) - in.Len()
}

func usedUnless(err error, used int) int {
	if err != nil {
		return -1
	}
	return used
}

func unrun(data []byte, most int) (out []byte, used int) {
	for at := 0; at < len(data) && len(out) <= most; {
		length := int(data[at])
		at++
		switch {
		case length == 128:
			return out, at
		case length < 128:
			if at+length+1 > len(data) {
				return nil, -1
			}
			out = append(out, data[at:at+length+1]...)
			at += length + 1
		default:
			if at == len(data) {
				return nil, -1
			}
			out = append(out, bytes.Repeat(data[at:at+1], 257-length)...)
			at++
		}
	}
	return out, len(data)
}

// unpredicted undoes the step before packing in which each value is written as the difference to its neighbor.
func (r *run) unpredicted(parms Dict, data []byte) []byte {
	kind := r.number(parms["Predictor"], 1)
	if kind == 1 {
		return data
	}
	colors, depth := r.number(parms["Colors"], 1), r.number(parms["BitsPerComponent"], 8)
	columns := r.number(parms["Columns"], 1)
	if colors < 1 || colors > 32 || depth < 1 || depth > 16 || columns < 1 || columns > maxSide {
		unsure("an unusual filter")
	}
	pixel := max(int(colors*depth)/8, 1)
	row := int(math.Ceil(colors * depth * columns / 8))
	if kind == 2 {
		if depth != 8 {
			unsure("an unusual filter")
		}
		for start := 0; start < len(data); start += row {
			line := data[start:min(start+row, len(data))]
			for i := pixel; i < len(line); i++ {
				line[i] += line[i-pixel]
			}
		}
		return data
	}
	if kind < 10 || kind > 15 {
		unsure("an unusual filter")
	}
	out := make([]byte, 0, len(data))
	above := make([]byte, row)
	for len(data) > 1 {
		filter, line := data[0], data[1:min(row+1, len(data))]
		data = data[1+len(line):]
		for i := range line {
			var left, corner byte
			if i >= pixel {
				left, corner = line[i-pixel], above[i-pixel]
			}
			switch filter {
			case 0:
			case 1:
				line[i] += left
			case 2:
				line[i] += above[i]
			case 3:
				line[i] += byte((int(left) + int(above[i])) / 2)
			case 4:
				line[i] += paeth(left, above[i], corner)
			default:
				unsure("damaged data")
			}
		}
		out = append(out, line...)
		above = append(line, make([]byte, row-len(line))...)
	}
	return out
}

func paeth(left, above, corner byte) byte {
	estimate := int(left) + int(above) - int(corner)
	toLeft, toAbove, toCorner := distance(estimate, left), distance(estimate, above), distance(estimate, corner)
	switch {
	case toLeft <= toAbove && toLeft <= toCorner:
		return left
	case toAbove <= toCorner:
		return above
	}
	return corner
}

func distance(estimate int, value byte) int {
	if estimate < int(value) {
		return int(value) - estimate
	}
	return estimate - int(value)
}
