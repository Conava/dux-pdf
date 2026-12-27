package redact

import (
	_ "embed"
	"maps"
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
	// The other names that fonts for formulas and for Cyrillic have for their characters.
	//go:embed standard/names.txt
	moreNames string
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
	doc              [256]string // only what is different in texts outside of pages
	unicode          map[string]int
	latin            [6]face
	symbol, dingbats face
	names            map[string]bool // of characters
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
	for start, names := range map[int]string{
		0x18: "breve caron circumflex dotaccent hungarumlaut ogonek ring tilde",
		0x80: "bullet dagger daggerdbl ellipsis emdash endash florin fraction guilsinglleft guilsinglright minus perthousand " +
			"quotedblbase quotedblleft quotedblright quoteleft quoteright quotesinglbase trademark fi fl Lslash OE Scaron " +
			"Ydieresis Zcaron dotlessi lslash oe scaron zcaron",
		0xa0: "Euro",
	} {
		copy(t.doc[start:], strings.Fields(names))
	}
	t.symbol, t.dingbats = coded(symbolTable), coded(dingbatsTable)
	t.names = map[string]bool{}
	for _, name := range slices.Concat(strings.Fields(moreNames), slices.Collect(maps.Keys(t.unicode)), slices.Collect(maps.Keys(t.symbol.widths))) {
		t.names[name] = true
	}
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

// IsStandard says whether every program has the font.
func IsStandard(name string) bool { return !tag.MatchString(name) && standardFace(Name(name)) != nil }

// IsUsual says whether a code stands for this character in one of the encodings that all programs know.
func IsUsual(code int, name string) bool {
	if code < 0 || code > 255 {
		return false
	}
	t := standard()
	return name == t.std[code] || name == t.mac[code] || name == t.win[code] || name == t.doc[code]
}

var (
	codedName = regexp.MustCompile(`^(uni[0-9A-F]{4}|u[0-9A-F]{4,6}|afii\d{5})$`)
	accented  = regexp.MustCompile(`^[A-Za-z]{1,2}(acute|grave|breve|caron|cedilla|circumflex|dieresis|macron|ogonek|tilde|ring|dotaccent|commaaccent|` +
		`hungarumlaut|slash|bar|cross|croat|dotbelow|hookabove|horn)+$`)
	variantOf = regexp.MustCompile(`\.(alt|c2sc|case|cyr|dnom|fina|fitted|init|isol|lf|lnum|medi|new|numr|oldstyle|onum|osf|pnum|sc|small|smcp|sups|swsh|tf|tnum|ts1)$`)
)

// neutral says whether a name is one that fonts have for a character. Any other can be made from a text, or count the
// glyphs.
func neutral(name string) bool {
	parts := strings.Split(variantOf.ReplaceAllString(name, ""), "_")
	const longest = 3 // like f_f_i
	return len(parts) <= longest && !slices.ContainsFunc(parts, func(part string) bool {
		return !standard().names[part] && !codedName.MatchString(part) && !accented.MatchString(part)
	})
}
