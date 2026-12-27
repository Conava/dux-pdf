package forms

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

func TestTheStandardCalculationsAreRead(t *testing.T) {
	for script, want := range map[string]struct {
		function doc.Function
		names    []string
	}{
		`AFSimple_Calculate("SUM", new Array ("Text1", "Text2"));`:    {doc.Sum, []string{"Text1", "Text2"}},
		`AFSimple_Calculate("PRD",new Array("a"))`:                    {doc.Product, []string{"a"}},
		"\r\n AFSimple_Calculate ( 'AVG' , [ 'a' ,\t'b' ] ) ; \r\n":   {doc.Average, []string{"a", "b"}},
		`AFSimple_Calculate("MIN", "a, b,c");`:                        {doc.Smallest, []string{"a", "b", "c"}},
		`AFSimple_Calculate("MAX", "Rechnung.Betrag")`:                {doc.Largest, []string{"Rechnung.Betrag"}},
		`AFSimple_Calculate("SUM", ["Stra\u00dfe \"1\"", '\x41\\']);`: {doc.Sum, []string{`Straße "1"`, `A\`}},
		`AFSimple_Calculate("SUM", ["a, b"]);`:                        {doc.Sum, []string{"a, b"}},
		`AFSimple_Calculate("SUM", ["Größe"]);`:                       {doc.Sum, []string{"Größe"}},
		`AFSimple_Calculate("SUM", ["\ud83d\ude00"]);`:                {doc.Sum, []string{"😀"}},
		`AFSimple_Calculate("SUM", []);`:                              {doc.Sum, nil},
	} {
		function, names, ok := Calculation(script)
		require.True(t, ok, script)
		assert.Equal(t, want.function, function, script)
		assert.Equal(t, want.names, names, script)
	}
}

func TestAnyOtherCalculationIsUnknown(t *testing.T) {
	for _, script := range []string{
		"",
		`event.value = 1`,
		`AFSimple_Calculate("SUM", ["a"]); event.value = 1`,
		`event.value = 1; AFSimple_Calculate("SUM", ["a"]);`,
		`if (x) AFSimple_Calculate("SUM", ["a"]);`,
		`AFSimple_Calculate("SUM", ["a"]) + 1`,
		`AFSimple_Calculate("SUM", ["a" + "b"])`,
		`AFSimple_Calculate("SUM", names)`,
		`AFSimple_Calculate("SUM", getNames())`,
		`AFSimple_Calculate("SUM", ["a"], 1)`,
		`AFSimple_Calculate("SUM")`,
		`AFSimple_Calculate("SUM", [1])`,
		`AFSimple_Calculate("SUM", new Array(3))`,
		`AFSimple_Calculate("SUM", new Date("a"))`,
		`AFSimple_Calculate("SUM", newArray("a"))`,
		`AFSimple_Calculate("SUM", [["a"]])`,
		`AFSimple_Calculate("SUM", ["a",])`,
		`AFSimple_Calculate("sum", ["a"])`,
		`AFSimple_Calculate("SUM", ["a"]`,
		`AFSimple_Calculate("SUM", ["a)`,
		"AFSimple_Calculate(\"SUM\", [\"a\nb\"])",
		`AFSimple_Calculate("SUM", ["\u12"])`,
		`AFSimple_Calculate("SUM", ["\x4"])`,
		`AFSimple_Calculate("SUM", ["\101"])`,
		`AFSimple_Calculate(1, ["a"])`,
		`AFSimple_Calculate2("SUM", ["a"])`,
		`this.AFSimple_Calculate("SUM", ["a"])`,
		`AFSimple_Calculate("SUM", ["a"]) // more`,
		`AFSimple_Calculate("SUM", ["` + strings.Repeat("a", MaxScript) + `"])`,
	} {
		_, _, ok := Calculation(script)
		assert.False(t, ok, script)
	}
}

func TestTheStandardNumberFormatIsRead(t *testing.T) {
	for script, want := range map[string]doc.NumberFormat{
		`AFNumber_Format(2, 0, 0, 0, "", true);`:        {Decimals: 2, Thousands: ",", Decimal: ".", CurrencyBefore: true},
		`AFNumber_Format(0, 1, 1, 0, "$", true)`:        {Decimal: ".", Red: true, Currency: "$", CurrencyBefore: true},
		`AFNumber_Format(2, 2, 2, 0, " \u20ac", false)`: {Decimals: 2, Thousands: ".", Decimal: ",", Parentheses: true, Currency: " €"},
		`AFNumber_Format( 3 ,3,3,0,'', 0 );`:            {Decimals: 3, Decimal: ",", Red: true, Parentheses: true},
		`AFNumber_Format(1, 4, 0, 0, "CHF ", 1);`:       {Decimals: 1, Thousands: "'", Decimal: ".", Currency: "CHF ", CurrencyBefore: true},
	} {
		got, ok := Number(script)
		require.True(t, ok, script)
		assert.Equal(t, want, got, script)
	}
	for _, script := range []string{
		"",
		`AFNumber_Keystroke(2, 0, 0, 0, "", true);`,
		`AFPercent_Format(2, 0);`,
		`AFNumber_Format(2, 0, 0, 0, "");`,
		`AFNumber_Format(2, 0, 0, 0, "", true, 1);`,
		`AFNumber_Format(decimals, 0, 0, 0, "", true);`,
		`AFNumber_Format(2, 5, 0, 0, "", true);`,
		`AFNumber_Format(2, 0, 4, 0, "", true);`,
		`AFNumber_Format(-1, 0, 0, 0, "", true);`,
		`AFNumber_Format(99999999999999999999, 0, 0, 0, "", true);`,
		`AFNumber_Format(2.5, 0, 0, 0, "", true);`,
		`AFNumber_Format("2", 0, 0, 0, "", true);`,
		`AFNumber_Format(2, 0, 0, 0, 1, true);`,
		`AFNumber_Format(2, 0, 0, 0, "", "yes");`,
	} {
		_, ok := Number(script)
		assert.False(t, ok, script)
	}
}

func FuzzScripts(f *testing.F) {
	f.Add(`AFSimple_Calculate("SUM", new Array ("Text1", "\u00e4\ud83d"));`)
	f.Add(`AFSimple_Calculate('AVG', ['a', "b\\"]) ;`)
	f.Add(`AFNumber_Format(2, 0, 0, 0, "\x24", true);`)
	f.Fuzz(func(t *testing.T, script string) {
		if _, names, ok := Calculation(script); ok {
			for _, name := range names {
				if utf8.ValidString(script) && !utf8.ValidString(name) {
					t.Errorf("%q gives a name that is no text: %q", script, name)
				}
			}
			if _, _, again := Calculation(script + "x"); again {
				t.Errorf("%q is read with more behind it", script)
			}
		}
		if n, ok := Number(script); ok && (n.Decimals < 0 || n.Decimals > maxDecimals || n.Decimal == "") {
			t.Errorf("%q gives %+v", script, n)
		}
	})
}
