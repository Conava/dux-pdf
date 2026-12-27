package forms

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

// CalculationScript is what Calculation reads. It is empty when the script would be too long.
func CalculationScript(function doc.Function, names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = quote(name)
	}
	for word, known := range functions {
		script := fmt.Sprintf(`AFSimple_Calculate("%s", new Array (%s));`, word, strings.Join(quoted, ", "))
		// One name alone would be the length of the array.
		if len(names) == 1 {
			script = fmt.Sprintf(`AFSimple_Calculate("%s", [%s]);`, word, quoted[0])
		}
		if known == function && len(script) <= MaxScript {
			return script
		}
	}
	return ""
}

// NumberScript is what Number reads.
func NumberScript(n doc.NumberFormat) string {
	negative := 0
	if n.Red {
		negative |= 1
	}
	if n.Parentheses {
		negative |= 2
	}
	style := max(slices.Index(separators[:], [2]string{n.Thousands, n.Decimal}), 0)
	return fmt.Sprintf("AFNumber_Format(%d, %d, %d, 0, %s, %t);", n.Decimals, style, negative, quote(n.Currency), n.CurrencyBefore)
}

func quote(s string) string {
	var b strings.Builder
	for _, unit := range utf16.Encode([]rune(s)) {
		if unit < ' ' || unit > '~' || unit == '"' || unit == '\\' {
			fmt.Fprintf(&b, `\u%04x`, unit)
		} else {
			b.WriteByte(byte(unit))
		}
	}
	return `"` + b.String() + `"`
}
