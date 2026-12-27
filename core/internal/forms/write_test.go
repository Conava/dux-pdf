package forms

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

func TestAWrittenScriptIsReadAgain(t *testing.T) {
	for word, function := range functions {
		for _, names := range [][]string{{"a"}, {"a.b (2)", `quote " and \`, "Größe 愛 😀\n"}, {"3"}} {
			script := CalculationScript(function, names)
			assert.Contains(t, script, word)
			got, read, ok := Calculation(script)
			require.True(t, ok, script)
			assert.Equal(t, function, got)
			assert.Equal(t, names, read)
		}
	}
	assert.Empty(t, CalculationScript(doc.Sum, []string{strings.Repeat("x", MaxScript)}))
	for _, separator := range separators {
		for _, both := range []bool{true, false} {
			format := doc.NumberFormat{
				Decimals: 2, Thousands: separator[0], Decimal: separator[1], Red: both, Parentheses: !both, Currency: " \u20ac", CurrencyBefore: both,
			}
			read, ok := Number(NumberScript(format))
			require.True(t, ok)
			assert.Equal(t, format, read)
		}
	}
}
