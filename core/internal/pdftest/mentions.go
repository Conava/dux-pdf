package pdftest

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/require"
)

// Mentions looks for a word in everything a file holds, in every encoding: its bytes, unpacked streams, names and
// strings. It returns the places.
func Mentions(t testing.TB, data []byte, password, word string) (places []string) {
	t.Helper()
	var wide []byte
	for _, unit := range utf16.Encode([]rune(word)) {
		wide = append(wide, byte(unit>>8), byte(unit))
	}
	var forms [][]byte
	for _, form := range [][]byte{[]byte(word), wide} {
		digits := hex.EncodeToString(form)
		forms = append(forms, form, []byte(digits), []byte(strings.ToUpper(digits)))
	}
	look := func(place string, found []byte) {
		if slices.ContainsFunc(forms, func(form []byte) bool { return bytes.Contains(found, form) }) {
			places = append(places, place)
		}
	}
	look("bytes", data)
	conf := model.NewStatelessConfiguration()
	conf.UserPW, conf.OwnerPW = password, password
	parsed, err := api.ReadContext(t.Context(), bytes.NewReader(data), conf)
	require.NoError(t, err)
	var walk func(place string, o types.Object)
	walk = func(place string, o types.Object) {
		switch o := o.(type) {
		case types.StreamDict:
			look(place, o.Raw)
			if o.DecodeWithLimit(64<<20) == nil {
				look(place, o.Content)
			}
			walk(place, o.Dict)
		case types.Dict:
			for key, value := range o {
				look(place, []byte(key))
				walk(place+"/"+key, value)
			}
		case types.Array:
			for _, entry := range o {
				walk(place, entry)
			}
		case types.StringLiteral:
			raw, err := types.Unescape(o.Value())
			require.NoError(t, err)
			look(place, raw)
		case types.HexLiteral:
			raw, err := o.Bytes()
			require.NoError(t, err)
			look(place, raw)
		case types.Name:
			look(place, []byte(o))
		}
	}
	for number := range parsed.Table {
		o, err := parsed.Dereference(*types.NewIndirectRef(number, 0))
		require.NoError(t, err)
		walk(fmt.Sprint(number), o)
	}
	return places
}
