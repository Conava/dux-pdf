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
}

var (
	type1Matrix  = regexp.MustCompile(`/FontMatrix\s*\[\s*([-+.\deE]+)`)
	type1Code    = regexp.MustCompile(`dup\s+(\d+)\s*/([^\s/]+)\s+put`)
	type1Skipped = regexp.MustCompile(`/lenIV\s+(\d+)`)
	type1Subr    = regexp.MustCompile(`^dup\s+(\d+)\s+(\d+)\s+\S+ `)
	type1Glyph   = regexp.MustCompile(`^/(\S+)\s+(\d+)\s+\S+ `)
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
	subrs, glyphs, ok := bytes.Cut(private, []byte("/CharStrings"))
	if !ok {
		return nil
	}
	if _, list, ok := bytes.Cut(subrs, []byte("/Subrs")); ok {
		type1Entries(r, list, "dup", type1Subr, func(name string, data []byte) {
			index, err := strconv.Atoi(name)
			if err != nil || index > 65535 {
				return
			}
			for len(f.subrs) <= index {
				f.subrs = append(f.subrs, nil)
			}
			f.subrs[index] = decrypted(data, 4330, skipped)
		})
	}
	type1Entries(r, glyphs, "/", type1Glyph, func(name string, data []byte) {
		f.names[name] = len(f.glyphs)
		f.glyphs = append(f.glyphs, decrypted(data, 4330, skipped))
	})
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
	p := &program{outline: f.box, byName: f.names, builtIn: map[int]int{}}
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

// type1Entries calls each for entries like "/A 120 RD " with that many bytes behind them.
func type1Entries(r *run, data []byte, start string, entry *regexp.Regexp, each func(name string, data []byte)) {
	for {
		at := bytes.Index(data, []byte(start))
		if at < 0 {
			return
		}
		r.spend(20)
		data = data[at:]
		found := entry.FindSubmatch(data[:min(len(data), 200)])
		if found == nil {
			data = data[len(start):]
			continue
		}
		length, err := strconv.Atoi(string(found[2]))
		from := len(found[0])
		if err != nil || length > len(data)-from {
			return
		}
		each(string(found[1]), data[from:from+length])
		data = data[from+length:]
	}
}

func (f *type1Font) box(r *run, index int) (rect, error) {
	if index < 0 || index >= len(f.glyphs) {
		return nowhere, nil
	}
	box, err := outlined(r, f.glyphs[index], f.subrs, nil, true, func(code int) ([]byte, bool) {
		if code < 0 || code > 255 {
			return nil, false
		}
		index, ok := f.names[standard().std[code]]
		if !ok {
			return nil, false
		}
		return f.glyphs[index], true
	})
	return box.times(f.scale), err
}
