package doc

import (
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Some fields hold numbers. Their value is a plain number like -1234.5, which every program reads alike, and what is
// shown is that number in the format of the field.

// maxNumber is in bytes. The results of a calculation are never longer, and anything longer is just text: the time to
// format a number grows with the square of its digits.
const maxNumber = 400

// number reads what somebody typed and gives it as a plain number. n is nil for a field without a format.
func (n *NumberFormat) number(text string) (plain string, ok bool) {
	if len(text) > maxNumber {
		return "", false
	}
	around := func(r rune) bool { return unicode.IsSpace(r) || unicode.Is(unicode.Sc, r) }
	trim := func() {
		text = strings.TrimSpace(text)
		if n != nil {
			currency := strings.TrimSpace(n.Currency)
			text = strings.TrimSuffix(strings.TrimPrefix(text, currency), currency)
		}
		text = strings.TrimFunc(text, around)
	}
	trim()
	negative := strings.HasPrefix(text, "(") && strings.HasSuffix(text, ")") && len(text) > 1
	if negative {
		text = text[1 : len(text)-1]
	} else if rest, minus := cutSign(text); rest != text {
		text, negative = rest, minus
	}
	trim()
	if rest, minus := cutSign(text); rest != text && !negative {
		text, negative = rest, minus
	}
	whole, fraction := n.split(text)
	groups := strings.FieldsFunc(whole, separates)
	if strings.Count(whole, "")-1 != len(strings.Join(groups, ""))+max(len(groups)-1, 0) {
		return "", false // a separator at an end, or two of them
	}
	for i, group := range groups {
		if len(groups) > 1 && (i == 0 && len(group) > 3 || i > 0 && len(group) != 3) {
			return "", false
		}
	}
	whole = strings.Join(groups, "")
	if whole+fraction == "" || strings.Trim(whole+fraction, "0123456789") != "" {
		return "", false
	}
	plain = strings.TrimLeft(whole, "0")
	if plain == "" {
		plain = "0"
	}
	if fraction = strings.TrimRight(fraction, "0"); fraction != "" {
		plain += "." + fraction
	}
	if negative && plain != "0" {
		plain = "-" + plain
	}
	return plain, true
}

func cutSign(text string) (rest string, minus bool) {
	for _, sign := range []string{"-", "\u2212"} {
		if rest, found := strings.CutPrefix(text, sign); found {
			return rest, true
		}
	}
	return strings.TrimPrefix(text, "+"), false
}

func separates(r rune) bool { return strings.ContainsRune(".,'\u2019", r) || unicode.IsSpace(r) }

// split finds the decimal separator. A single point or comma is one, unless the format groups digits with it and it
// stands where it would.
func (n *NumberFormat) split(text string) (whole, fraction string) {
	last := strings.LastIndexAny(text, ".,")
	if last < 0 {
		return text, ""
	}
	mark, other := text[last:last+1], "."
	if mark == "." {
		other = ","
	}
	switch count := strings.Count(text, mark); {
	case count > 1:
		return text, ""
	case !strings.Contains(text, other) && n != nil && n.Thousands == mark &&
		last > 0 && last <= 3 && text[0] != '0' && len(text) == last+4:
		return text, ""
	}
	return text[:last], text[last+1:]
}

func isPlain(text string) bool {
	whole, fraction, pointed := strings.Cut(strings.TrimPrefix(text, "-"), ".")
	return whole != "" && pointed == (fraction != "") && strings.Trim(whole+fraction, "0123456789") == ""
}

// stored reads the value of a field, which is a plain number in nearly every file.
func (n *NumberFormat) stored(value string) (plain string, ok bool) {
	if len(value) <= maxNumber && isPlain(value) {
		n = &NumberFormat{Decimal: "."}
	}
	return n.number(value)
}

func (n *NumberFormat) show(plain string) (text string, red bool) {
	number, ok := new(big.Rat).SetString(plain)
	if !ok {
		return plain, false
	}
	digits := new(big.Rat).Abs(number).FloatString(n.Decimals)
	negative := number.Sign() < 0 && strings.Trim(digits, "0.") != ""
	whole, fraction, _ := strings.Cut(digits, ".")
	if n.Thousands != "" {
		var groups []string
		for ; len(whole) > 3; whole = whole[:len(whole)-3] {
			groups = append(groups, whole[len(whole)-3:])
		}
		groups = append(groups, whole)
		slices.Reverse(groups)
		whole = strings.Join(groups, n.Thousands)
	}
	if text = whole; n.Decimals > 0 {
		text += n.Decimal + fraction
	}
	if n.CurrencyBefore {
		text = n.Currency + text
	} else {
		text += n.Currency
	}
	switch {
	case negative && n.Parentheses:
		text = "(" + text + ")"
	case negative && !n.Red:
		text = "-" + text
	}
	return text, negative && n.Red
}

// shown is the text of a value in the format of the field, empty when that is the value itself.
func (f *FormField) shown(values []string) (text string, red bool) {
	if f.Type != TextField || f.Format == nil || len(values) == 0 {
		return "", false
	}
	plain, ok := f.Format.stored(values[0])
	if !ok {
		return "", false
	}
	return f.Format.show(plain)
}

// Reads are the texts that a look of the field may show for its values.
func (f *FormField) Reads() []string {
	if len(f.Values) == 0 {
		return []string{""}
	}
	reads := []string{f.Values[0]}
	if text, _ := f.shown(f.Values); text != "" {
		reads = append(reads, text)
	}
	for _, o := range f.Options {
		if o.Export == f.Values[0] {
			reads = append(reads, o.Label)
		}
	}
	return reads
}

// Typed is a value as the user would type it.
func (f *FormField) Typed(value string) string {
	if f.Type != TextField || f.Format == nil {
		return value
	}
	plain, ok := f.Format.stored(value)
	if !ok {
		return value
	}
	return strings.Replace(plain, ".", f.Format.Decimal, 1)
}

// sameValue compares two values of the field, which different programs may have written.
func (f *FormField) sameValue(a, b string) bool {
	if a == b || a == CleanText(b) {
		return true
	}
	if f.Type != TextField || f.Format == nil && f.Formula == nil {
		return false
	}
	one, ok := f.Format.stored(a)
	other, also := f.Format.stored(b)
	return ok && also && one == other
}

// amount is what a field counts as in a calculation, 0 for what is no number.
func (f *FormField) amount(values []string) float64 {
	if len(values) == 0 {
		return 0
	}
	value := values[0]
	if f.Type == Checkbox || f.Type == Radio {
		if i := slices.IndexFunc(f.Places, func(p Place) bool { return p.On == value }); i >= 0 {
			value = f.Places[i].Export
		}
	}
	plain, ok := f.Format.stored(value)
	if !ok {
		return 0
	}
	amount, _ := strconv.ParseFloat(plain, 64)
	return amount
}

// calculate gives the results of all formulas in the order the form asks for. Each is worked out once, so a loop of
// fields ends. value says for a field whether it is still in the document.
func (f *Form) calculate(value func(field int) (values []string, there bool)) map[int]string {
	results := map[int]string{}
	type amount struct {
		number float64
		there  bool
	}
	// Thousands of inputs can be the same field, and its value or its places can be long.
	known := map[int]amount{}
	amountOf := func(field int) amount {
		a, ok := known[field]
		if !ok {
			var values []string
			if values, a.there = value(field); a.there {
				if result, calculated := results[field]; calculated {
					values = []string{result}
				}
				a.number = f.Fields[field].amount(values)
			}
			known[field] = a
		}
		return a
	}
	for _, field := range f.Order {
		formula := f.Fields[field].Formula
		if formula == nil {
			continue
		}
		var amounts []float64
		missing := false
		for _, input := range formula.Inputs {
			if a := amountOf(input); a.there {
				amounts = append(amounts, a.number)
			} else if !f.Fields[input].gone {
				missing = true
			}
		}
		// A total is only worked out when all its inputs are in the document, since it would be wrong without one.
		// Redacted inputs count as nothing, so that the total doesn't keep what was in them.
		if missing {
			continue
		}
		if result := formula.Function.of(amounts); !math.IsInf(result, 0) && !math.IsNaN(result) {
			results[field] = plainNumber(result)
			delete(known, field)
		}
	}
	return results
}

func (f Function) of(amounts []float64) float64 {
	if len(amounts) == 0 {
		return 0
	}
	sum, product := 0.0, 1.0
	for _, amount := range amounts {
		sum += amount
		product *= amount
	}
	switch f {
	case Sum:
		return sum
	case Product:
		return product
	case Average:
		return sum / float64(len(amounts))
	case Smallest:
		return slices.Min(amounts)
	case Largest:
		return slices.Max(amounts)
	}
	return math.NaN()
}

// plainNumber leaves out the last digits of a float64, where 0.1 and 0.2 add up to a little more than 0.3.
func plainNumber(number float64) string {
	rounded, err := strconv.ParseFloat(strconv.FormatFloat(number, 'g', 15, 64), 64)
	if err != nil || rounded == 0 {
		return "0"
	}
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}
