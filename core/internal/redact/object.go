package redact

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// The objects of a PDF. A number is a float64, a boolean is a bool, and null is nil.
type (
	Name   string // without the slash, and with #20 already decoded
	String []byte // decoded and not encrypted
	Array  []any
	Dict   map[Name]any
	Ref    struct{ Number, Generation int }
	Stream struct {
		Dict Dict
		Data []byte // as its filters left it, not encrypted
	}
)

const (
	maxNesting = 32
	largest    = 1e9 // numbers beyond it are read differently by different programs
)

type keyword string

// lexer reads the words of content streams and of character maps. It accepts only what every program reads the same
// way.
type lexer struct {
	src      []byte
	at       int
	comments int
	joints   []int // sorted
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

func isDelimiter(c byte) bool { return strings.IndexByte("()<>[]{}/%", c) >= 0 }

func (l *lexer) skipSpace() {
	for ; l.at < len(l.src); l.at++ {
		if l.src[l.at] == '%' {
			l.comments++
			for l.at < len(l.src) && l.src[l.at] != '\n' && l.src[l.at] != '\r' {
				l.at++
			}
			if l.at == len(l.src) {
				return
			}
		}
		if !isSpace(l.src[l.at]) {
			return
		}
	}
}

func (l *lexer) word() []byte {
	start := l.at
	for l.at < len(l.src) && !isSpace(l.src[l.at]) && !isDelimiter(l.src[l.at]) {
		l.at++
	}
	return l.src[start:l.at]
}

// next returns an object or a keyword. ok is false at the end.
func (l *lexer) next(depth int) (value any, ok bool, err error) {
	l.skipSpace()
	if l.at == len(l.src) {
		return nil, false, nil
	}
	if depth > maxNesting {
		return nil, false, fmt.Errorf("arrays too deep in each other")
	}
	defer func(start int) {
		// Some programs put a space between two parts of the content and some don't. Words can't be split without an
		// operator that is unknown or has the wrong operands, but a string can.
		i, _ := slices.BinarySearch(l.joints, start)
		if _, isString := value.(String); err == nil && isString && i < len(l.joints) && l.joints[i] < l.at {
			err = fmt.Errorf("a string in two parts of the content")
		}
	}(l.at)
	switch c := l.src[l.at]; {
	case c == '/':
		l.at++
		return l.name()
	case c == '(':
		return l.literal()
	case bytes.HasPrefix(l.src[l.at:], []byte("<<")):
		l.at += 2
		return l.dict(depth)
	case c == '<':
		return l.hexadecimal()
	case c == '[':
		l.at++
		list, err := l.until(']', depth)
		return Array(list), true, err
	case isDelimiter(c):
		return nil, false, fmt.Errorf("a bracket without its other half")
	default:
		return l.plain()
	}
}

func (l *lexer) name() (any, bool, error) {
	word := l.word()
	if bytes.IndexByte(word, '#') < 0 {
		return Name(word), true, nil
	}
	decoded := make([]byte, 0, len(word))
	for i := 0; i < len(word); i++ {
		c := word[i : i+1]
		if word[i] == '#' {
			var one [1]byte
			if i+3 > len(word) {
				return nil, false, fmt.Errorf("a damaged name")
			}
			if _, err := hex.Decode(one[:], word[i+1:i+3]); err != nil {
				return nil, false, fmt.Errorf("a damaged name")
			}
			c, i = one[:], i+2
		}
		decoded = append(decoded, c...)
	}
	return Name(decoded), true, nil
}

func (l *lexer) plain() (any, bool, error) {
	word := l.word()
	if c := word[0]; c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.' {
		number, ok := plainNumber(word)
		if !ok {
			return nil, false, fmt.Errorf("a damaged number")
		}
		return number, true, nil
	}
	switch string(word) {
	case "true":
		return true, true, nil
	case "false":
		return false, true, nil
	case "null":
		return nil, true, nil
	}
	return keyword(word), true, nil
}

func plainNumber(word []byte) (float64, bool) {
	digits, points := 0, 0
	for i, c := range word {
		switch {
		case c >= '0' && c <= '9':
			digits++
		case c == '.':
			points++
		case i > 0 || c != '+' && c != '-':
			return 0, false
		}
	}
	if digits == 0 || points > 1 {
		return 0, false
	}
	number, err := strconv.ParseFloat(string(word), 64)
	return number, err == nil && math.Abs(number) <= largest
}

func (l *lexer) literal() (any, bool, error) {
	l.at++
	var out String
	for open := 1; l.at < len(l.src); l.at++ {
		c := l.src[l.at]
		switch c {
		case '(':
			open++
		case ')':
			if open--; open == 0 {
				l.at++
				return out, true, nil
			}
		case '\r':
			if l.at+1 < len(l.src) && l.src[l.at+1] == '\n' {
				l.at++
			}
			c = '\n'
		case '\\':
			l.at++
			if l.at == len(l.src) {
				return nil, false, fmt.Errorf("a string without an end")
			}
			var skip bool
			if c, skip = l.escaped(); skip {
				continue
			}
		}
		out = append(out, c)
	}
	return nil, false, fmt.Errorf("a string without an end")
}

// escaped reads what is behind a backslash and stays on its last byte.
func (l *lexer) escaped() (c byte, skip bool) {
	switch c = l.src[l.at]; c {
	case 'n':
		return '\n', false
	case 'r':
		return '\r', false
	case 't':
		return '\t', false
	case 'b':
		return '\b', false
	case 'f':
		return '\f', false
	case '\n':
		return 0, true
	case '\r':
		if l.at+1 < len(l.src) && l.src[l.at+1] == '\n' {
			l.at++
		}
		return 0, true
	}
	if c < '0' || c > '7' {
		return c, false
	}
	value := int(c - '0')
	for range 2 {
		if l.at+1 == len(l.src) || l.src[l.at+1] < '0' || l.src[l.at+1] > '7' {
			break
		}
		l.at++
		value = value*8 + int(l.src[l.at]-'0')
	}
	return byte(value), false
}

func (l *lexer) hexadecimal() (any, bool, error) {
	end := bytes.IndexByte(l.src[l.at:], '>')
	if end < 0 {
		return nil, false, fmt.Errorf("a string without an end")
	}
	digits := make([]byte, 0, end+1)
	for _, c := range l.src[l.at+1 : l.at+end] {
		if !isSpace(c) {
			digits = append(digits, c)
		}
	}
	l.at += end + 1
	if len(digits)%2 == 1 {
		digits = append(digits, '0')
	}
	out := make(String, len(digits)/2)
	if _, err := hex.Decode(out, digits); err != nil {
		return nil, false, fmt.Errorf("a damaged string")
	}
	return out, true, nil
}

func (l *lexer) until(end byte, depth int) (list []any, err error) {
	for {
		l.skipSpace()
		if l.at < len(l.src) && l.src[l.at] == end {
			l.at++
			return list, nil
		}
		value, ok, err := l.next(depth + 1)
		if err != nil {
			return nil, err
		}
		if _, isKeyword := value.(keyword); isKeyword || !ok {
			return nil, fmt.Errorf("an array without an end")
		}
		list = append(list, value)
	}
}

func (l *lexer) dict(depth int) (any, bool, error) {
	list, err := l.until('>', depth)
	if err != nil {
		return nil, false, err
	}
	if l.at == len(l.src) || l.src[l.at] != '>' || len(list)%2 == 1 {
		return nil, false, fmt.Errorf("a damaged dictionary")
	}
	l.at++
	d := Dict{}
	for i := 0; i < len(list); i += 2 {
		key, ok := list[i].(Name)
		if _, twice := d[key]; !ok || twice {
			return nil, false, fmt.Errorf("a damaged dictionary")
		}
		d[key] = list[i+1]
	}
	return d, true, nil
}

func appendValue(out []byte, value any) []byte {
	switch v := value.(type) {
	case nil:
		return append(out, "null"...)
	case bool:
		return strconv.AppendBool(out, v)
	case float64:
		return appendNumber(out, v, 6)
	case Name:
		out = append(out, '/')
		for i := range len(v) {
			if c := v[i]; c <= ' ' || c > '~' || c == '#' || isDelimiter(c) {
				out = fmt.Appendf(out, "#%02X", c)
			} else {
				out = append(out, c)
			}
		}
		return out
	case String:
		return append(hex.AppendEncode(append(out, '<'), v), '>')
	case Array:
		out = append(out, '[')
		for i, entry := range v {
			if i > 0 {
				out = append(out, ' ')
			}
			out = appendValue(out, entry)
		}
		return append(out, ']')
	case Dict:
		out = append(out, "<<"...)
		for _, key := range sortedKeys(v) {
			out = append(appendValue(append(appendValue(out, key), ' '), v[key]), ' ')
		}
		return append(out, ">>"...)
	}
	unsure("a reference where none is allowed")
	return nil
}

func appendNumber(out []byte, number float64, decimals int) []byte {
	if math.IsNaN(number) || math.Abs(number) > largest {
		unsure("a number out of range")
	}
	start := len(out)
	out = strconv.AppendFloat(out, number, 'f', decimals, 64)
	if bytes.IndexByte(out[start:], '.') >= 0 {
		out = bytes.TrimRight(out, "0")
		out = bytes.TrimSuffix(out, []byte("."))
	}
	if string(out[start:]) == "-0" {
		out = append(out[:start], '0')
	}
	return out
}
