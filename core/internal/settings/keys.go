package settings

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
)

const (
	Tab    = "tab"
	Window = "window"
)

const maxAuthor = 200

type key struct {
	fallback any
	// what is stored for a value from JSON
	read func(value any) (any, bool)
	// what it takes, for an error message
	takes string
}

// The window reads the file itself and checks the same values, in quickshell/Common/OwnSettings.js.
var keys = map[string]key{
	// the default is the account's name, see Store
	"author": {"", func(value any) (any, bool) {
		name, ok := value.(string)
		return clean(name), ok
	}, "a text"},
	"openIn":       oneOf(Tab, Window),
	"fit":          oneOf("page", "width"),
	"theme":        oneOf("auto", "light", "dark"),
	"colorSource":  oneOf("auto", "preset"),
	"preset":       oneOf("purple", "blue", "green", "orange", "red", "cyan", "pink", "amber", "coral", "monochrome"),
	"font":         oneOf("auto", "system", "builtin"),
	"fontWeight":   whole(400, 100, 900),
	"fontScale":    number(1, 0.75, 1.5),
	"corners":      oneOf("auto", "custom"),
	"radius":       whole(50, 0, 100),
	"motion":       oneOf("auto", "custom"),
	"reduceMotion": flag(false),
	"duration":     whole(2, -1, 4),
	"spring":       whole(1, 0, 2),
	"ripple":       flag(true),
}

// The first one is the default.
func oneOf(values ...any) key {
	names := make([]string, len(values))
	for i, value := range values {
		names[i] = value.(string)
	}
	return key{values[0], func(value any) (any, bool) {
		name, ok := value.(string)
		return name, ok && slices.Contains(names, name)
	}, "one of " + strings.Join(names, ", ")}
}

func number(fallback, least, most float64) key {
	return key{fallback, func(value any) (any, bool) {
		n, ok := value.(float64)
		return n, ok && n >= least && n <= most
	}, fmt.Sprintf("a number from %g to %g", least, most)}
}

func whole(fallback, least, most int) key {
	in := number(0, float64(least), float64(most)).read
	return key{fallback, func(value any) (any, bool) {
		n, ok := in(value)
		return int(n.(float64)), ok && n == math.Trunc(n.(float64))
	}, fmt.Sprintf("a whole number from %d to %d", least, most)}
}

func flag(fallback bool) key {
	return key{fallback, func(value any) (any, bool) {
		on, ok := value.(bool)
		return on, ok
	}, "true or false"}
}

func clean(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, "")))
	if runes := []rune(name); len(runes) > maxAuthor {
		name = strings.TrimSpace(string(runes[:maxAuthor]))
	}
	return name
}
