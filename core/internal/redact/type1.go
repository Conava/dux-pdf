package redact

import (
	"bytes"
	"encoding/hex"
	"regexp"
	"strconv"
)

type type1Font struct {
	glyphs [][]byte
	names  map[string]int
	subrs  [][]byte
	scale  float64
	// The two parts of the program, both readable.
	clear, private []byte
}

var (
	type1Matrix  = regexp.MustCompile(`/FontMatrix\s*\[\s*([-+.\deE]+)`)
	type1Code    = regexp.MustCompile(`dup\s+(\d+)\s*/([^\s/]+)\s+put`)
	type1Skipped = regexp.MustCompile(`/lenIV\s+(\d+)`)
	type1Subr    = regexp.MustCompile(`^dup\s+(\d+)\s+(\d+)\s+(\S+) `)
	type1Glyph   = regexp.MustCompile(`^/(\S+)\s+(\d+)\s+(\S+) `)
)

func parseType1(r *run, data []byte) *program {
	data = withoutSections(data)
	clear, secret, ok := bytes.Cut(data, []byte("eexec"))
	if !ok {
		return nil
	}
	secret = bytes.TrimLeft(secret, " \t\r\n")
	if len(secret) < 4 {
		return nil
	}
	if _, err := hex.Decode(make([]byte, 2), secret[:4]); err == nil {
		secret = unhex(secret)
	}
	private := decrypted(secret, 55665, 4)
	f := &type1Font{names: map[string]int{}, scale: 0.001}
	if found := type1Matrix.FindSubmatch(clear); found != nil {
		if scale, err := strconv.ParseFloat(string(found[1]), 64); err == nil && scale > 0 {
			f.scale = scale
		}
	}
	skipped := 4
	if found := type1Skipped.FindSubmatch(private); found != nil {
		skipped, _ = strconv.Atoi(string(found[1]))
	}
	f.clear, f.private = clear, private
	listAt := bytes.Index(private, []byte("/CharStrings"))
	if listAt < 0 {
		return nil
	}
	if at := bytes.Index(private[:listAt], []byte("/Subrs")); at >= 0 {
		for _, s := range spans(r, private[:listAt], at, "dup", type1Subr) {
			index, err := strconv.Atoi(s.name)
			if err != nil || index > 65535 {
				continue
			}
			for len(f.subrs) <= index {
				f.subrs = append(f.subrs, nil)
			}
			f.subrs[index] = decrypted(private[s.data:s.to], 4330, skipped)
		}
	}
	for _, s := range spans(r, private, listAt+len("/CharStrings"), "/", type1Glyph) {
		f.names[s.name] = len(f.glyphs)
		f.glyphs = append(f.glyphs, decrypted(private[s.data:s.to], 4330, skipped))
	}
	if len(f.glyphs) == 0 {
		return nil
	}
	// The first glyph stands for unknown characters.
	if missing := f.names[".notdef"]; missing != 0 {
		f.glyphs[0], f.glyphs[missing] = f.glyphs[missing], f.glyphs[0]
		for name, index := range f.names {
			switch index {
			case 0:
				f.names[name] = missing
			case missing:
				f.names[name] = 0
			}
		}
	}
	p := &program{outline: f.box, shape: f.shape, type1: f, byName: f.names, builtIn: map[int]int{}}
	codes := standard().std
	if found := type1Code.FindAllSubmatch(clear, 1000); found != nil {
		codes = [256]string{}
		for _, entry := range found {
			if code, err := strconv.ParseUint(string(entry[1]), 10, 8); err == nil {
				codes[code] = string(entry[2])
			}
		}
	}
	for code, name := range codes {
		if index, ok := f.names[name]; ok && name != "" {
			p.builtIn[code] = index
		}
	}
	return p
}

// withoutSections removes the headers that the parts of a font have in some files.
func withoutSections(data []byte) []byte {
	if data[0] != 0x80 {
		return data
	}
	var out []byte
	for len(data) >= 6 && data[0] == 0x80 && data[1] != 3 {
		length := int(data[2]) | int(data[3])<<8 | int(data[4])<<16 | int(data[5])<<24
		end := min(6+length, len(data))
		out = append(out, data[6:end]...)
		data = data[end:]
	}
	return out
}

func unhex(data []byte) []byte {
	digits := make([]byte, 0, len(data))
	for _, c := range data {
		if !isSpace(c) {
			digits = append(digits, c)
		}
	}
	out := make([]byte, len(digits)/2)
	n, _ := hex.Decode(out, digits[:len(out)*2]) // the zeros at the end are followed by other text
	return out[:n]
}

// decrypted undoes what Type 1 fonts are obscured with, and leaves out the random bytes at the start.
func decrypted(data []byte, key uint16, skipped int) []byte {
	out := make([]byte, len(data))
	for i, c := range data {
		out[i] = c ^ byte(key>>8)
		key = (uint16(c)+key)*52845 + 22719
	}
	return out[min(skipped, len(out)):]
}

func (f *type1Font) box(r *run, index int) (rect, error) {
	if index < 0 || index >= len(f.glyphs) {
		return nowhere, nil
	}
	box, err := outlined(r, f.glyphs[index], f.subrs, nil, true, f.accent, nil)
	return box.times(f.scale), err
}

func (f *type1Font) shape(r *run, index int, to func(...float64)) error {
	if index < 0 || index >= len(f.glyphs) {
		return nil
	}
	_, err := outlined(r, f.glyphs[index], f.subrs, nil, true, f.accent, scaled(to, f.scale))
	return err
}

func (f *type1Font) accent(code int) ([]byte, bool) {
	index, ok := accentOf(f.names, code)
	if !ok {
		return nil, false
	}
	return f.glyphs[index], true
}

// accentOf finds a part of a glyph that is made of two others.
func accentOf(names map[string]int, code int) (index int, ok bool) {
	if code < 0 || code > 255 || standard().std[code] == "" {
		return 0, false
	}
	index, ok = names[standard().std[code]]
	return index, ok
}
