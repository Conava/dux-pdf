package redact

import (
	_ "embed"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Each line has a glyph's name, its Unicode, its codes in StandardEncoding, MacRomanEncoding and WinAnsiEncoding, and
// its widths in Helvetica, Helvetica-Bold, Times-Roman, Times-Bold, Times-Italic and Times-BoldItalic. The other two
// have a code, a width and a name. The numbers are those of Adobe's metrics files for the 14 standard fonts.
var (
	//go:embed standard/latin.txt
	latinTable string
	//go:embed standard/symbol.txt
	symbolTable string
	//go:embed standard/dingbats.txt
	dingbatsTable string
)

type face struct {
	widths map[string]float64
	fixed  float64
	codes  *[256]string // for the two that have an encoding of their own
}

func (f *face) width(name string) (float64, bool) {
	if f.fixed > 0 {
		return f.fixed, true
	}
	width, ok := f.widths[name]
	return width, ok
}

type tables struct {
	std, mac, win    [256]string
	unicode          map[string]int
	latin            [6]face
	symbol, dingbats face
}

var standard = sync.OnceValue(func() *tables {
	t := &tables{unicode: map[string]int{}}
	for i := range t.latin {
		t.latin[i].widths = map[string]float64{}
	}
	for line := range strings.Lines(latinTable) {
		fields := strings.Fields(line)
		for i, codes := range []*[256]string{&t.std, &t.mac, &t.win} {
			if code, err := strconv.ParseUint(fields[2+i], 16, 8); err == nil {
				codes[code] = fields[0]
			}
		}
		if code, err := strconv.ParseInt(fields[1], 16, 32); err == nil {
			t.unicode[fields[0]] = int(code)
		}
		for i, width := range fields[5:] {
			t.latin[i].widths[fields[0]], _ = strconv.ParseFloat(width, 64)
		}
	}
	t.mac[0xca], t.win[0xa0], t.win[0xad] = "space", "space", "hyphen"
	for i := 0x7f; i < 0xa0; i++ {
		if t.win[i] == "" {
			t.win[i] = "bullet"
		}
	}
	t.symbol, t.dingbats = coded(symbolTable), coded(dingbatsTable)
	return t
})

func coded(table string) face {
	f := face{widths: map[string]float64{}, codes: &[256]string{}}
	for line := range strings.Lines(table) {
		fields := strings.Fields(line)
		code, _ := strconv.ParseUint(fields[0], 16, 8)
		f.codes[code] = fields[2]
		f.widths[fields[2]], _ = strconv.ParseFloat(fields[1], 64)
	}
	return f
}

var standardName = regexp.MustCompile(`^(?:[A-Z]{6}\+)?(?i:(courier|helvetica|arial|times|symbol|zapfdingbats)(?:new)?(?:roman)?(?:ps)?(?:mt)?[-,]?` +
	`(?:roman|regular)?(bold)?(italic|oblique)?(?:mt)?)$`)

// standardFace returns nil for a font that isn't one of the 14 that every viewer has.
func standardFace(name Name) *face {
	parts := standardName.FindStringSubmatch(strings.ReplaceAll(string(name), " ", ""))
	if parts == nil {
		return nil
	}
	t := standard()
	style := 0
	if parts[2] != "" {
		style = 1
	}
	switch strings.ToLower(parts[1]) {
	case "courier":
		return &face{fixed: 600}
	case "symbol":
		return &t.symbol
	case "zapfdingbats":
		return &t.dingbats
	case "times":
		if parts[3] != "" {
			style += 2
		}
		return &t.latin[2+style]
	}
	return &t.latin[style]
}

// unicodeOf returns 0 for a name that isn't known.
func unicodeOf(name string) int {
	if code, ok := standard().unicode[name]; ok {
		return code
	}
	for _, prefix := range []string{"uni", "u"} {
		if digits, ok := strings.CutPrefix(name, prefix); ok && len(digits) >= 4 {
			if code, err := strconv.ParseInt(digits, 16, 32); err == nil {
				return int(code)
			}
		}
	}
	return 0
}

func macCode(name string) int { return slices.Index(standard().mac[:], name) }
