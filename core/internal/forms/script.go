// Package forms knows the calculations and formats that programs commonly put into form fields. Such a script is only
// compared with the few calls known here. It never runs.
package forms

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

const (
	// MaxScript is the longest script that is read, in bytes. A sum over a long table names every field in it.
	MaxScript   = 64 << 10
	maxDecimals = 15
)

var functions = map[string]doc.Function{
	"SUM": doc.Sum, "PRD": doc.Product, "AVG": doc.Average, "MIN": doc.Smallest, "MAX": doc.Largest,
}

// Calculation reads AFSimple_Calculate("SUM", ["a", "b"]) and returns the names of the fields.
func Calculation(script string) (function doc.Function, names []string, ok bool) {
	args, ok := call(script, "AFSimple_Calculate")
	if !ok || len(args) != 2 {
		return "", nil, false
	}
	name, _ := args[0].(string)
	function, ok = functions[name]
	if !ok {
		return "", nil, false
	}
	switch list := args[1].(type) {
	case []string:
		return function, list, true
	case string:
		if list == "" {
			return function, nil, true
		}
		names = strings.Split(list, ",")
		for i := range names[1:] {
			names[i+1] = strings.TrimPrefix(names[i+1], " ")
		}
		return function, names, true
	}
	return "", nil, false
}

// separators are those between thousands and before decimals, by their number in AFNumber_Format.
var separators = [5][2]string{{",", "."}, {"", "."}, {".", ","}, {"", ","}, {"'", "."}}

// Number reads AFNumber_Format(decimals, separators, negative, unused, currency, currency before).
func Number(script string) (format doc.NumberFormat, ok bool) {
	args, ok := call(script, "AFNumber_Format")
	if !ok || len(args) != 6 {
		return doc.NumberFormat{}, false
	}
	var numbers [3]int
	for i, most := range [3]float64{maxDecimals, 4, 3} {
		n, ok := args[i].(float64)
		if !ok || n != math.Trunc(n) || n < 0 || n > most {
			return doc.NumberFormat{}, false
		}
		numbers[i] = int(n)
	}
	currency, ok := args[4].(string)
	if !ok {
		return doc.NumberFormat{}, false
	}
	before := false
	switch value := args[5].(type) {
	case bool:
		before = value
	case float64:
		before = value != 0
	default:
		return doc.NumberFormat{}, false
	}
	return doc.NumberFormat{
		Decimals: numbers[0], Thousands: separators[numbers[1]][0], Decimal: separators[numbers[1]][1],
		Red: numbers[2]&1 != 0, Parentheses: numbers[2]&2 != 0, Currency: currency, CurrencyBefore: before,
	}, true
}

// call reads a script that is nothing but one call of this function with constant arguments: a string, a float64, a
// bool or a []string each.
func call(script, function string) (args []any, ok bool) {
	if len(script) > MaxScript {
		return nil, false
	}
	r := &reader{script}
	if !r.take(function) || !r.take("(") {
		return nil, false
	}
	for more := true; more; more = r.take(",") {
		arg, ok := r.value()
		if !ok {
			return nil, false
		}
		args = append(args, arg)
	}
	if !r.take(")") {
		return nil, false
	}
	for r.take(";") {
	}
	return args, r.rest == ""
}

type reader struct{ rest string }

// take also skips the space around what it takes.
func (r *reader) take(token string) bool {
	const spaces = " \t\r\n\v\f\u00a0\ufeff"
	rest, ok := strings.CutPrefix(strings.TrimLeft(r.rest, spaces), token)
	if ok {
		r.rest = strings.TrimLeft(rest, spaces)
	}
	return ok
}

func (r *reader) value() (any, bool) {
	switch {
	case r.take("true"):
		return true, true
	case r.take("false"):
		return false, true
	case r.take("["):
		return r.list("]")
	case strings.HasPrefix(r.rest, "new"):
		word := r.rest
		// The space between the two words is needed.
		if !r.take("new") || strings.HasPrefix(word, "newArray") || !r.take("Array") || !r.take("(") {
			return nil, false
		}
		return r.list(")")
	case strings.HasPrefix(r.rest, `"`), strings.HasPrefix(r.rest, "'"):
		return r.text()
	}
	end := strings.IndexFunc(r.rest, func(c rune) bool { return !strings.ContainsRune("0123456789.-", c) })
	if end <= 0 {
		return nil, false
	}
	n, err := strconv.ParseFloat(r.rest[:end], 64)
	r.rest = r.rest[end:]
	r.take("")
	return n, err == nil
}

func (r *reader) list(end string) (list []string, ok bool) {
	if r.take(end) {
		return nil, true
	}
	for more := true; more; more = r.take(",") {
		s, ok := r.text()
		if !ok {
			return nil, false
		}
		list = append(list, s)
	}
	return list, r.take(end)
}

var escapes = map[byte]uint16{'n': '\n', 'r': '\r', 't': '\t', 'b': '\b', 'f': '\f', 'v': '\v'}

func (r *reader) text() (string, bool) {
	if r.rest == "" || r.rest[0] != '"' && r.rest[0] != '\'' {
		return "", false
	}
	quote, rest := rune(r.rest[0]), r.rest[1:]
	// Escapes can give the two halves of a character apart.
	var units []uint16
	for {
		c, size := utf8.DecodeRuneInString(rest)
		rest = rest[size:]
		switch {
		case size == 0, c == '\n', c == '\r':
			return "", false
		case c == quote:
			r.rest = rest
			r.take("")
			return string(utf16.Decode(units)), true
		case c != '\\':
			units = utf16.AppendRune(units, c)
			continue
		}
		c, size = utf8.DecodeRuneInString(rest)
		rest = rest[size:]
		digits := 0
		switch {
		case size == 0, c == '\n', c == '\r', c >= '0' && c <= '9':
			return "", false
		case c == 'u':
			digits = 4
		case c == 'x':
			digits = 2
		case c < utf8.RuneSelf && escapes[byte(c)] != 0:
			units = append(units, escapes[byte(c)])
			continue
		default:
			units = utf16.AppendRune(units, c)
			continue
		}
		if len(rest) < digits {
			return "", false
		}
		unit, err := strconv.ParseUint(rest[:digits], 16, 16)
		if err != nil {
			return "", false
		}
		units, rest = append(units, uint16(unit)), rest[digits:]
	}
}
