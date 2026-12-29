package pdfwrite

import (
	"bytes"
	"io"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// Unpacking it for each place would take minutes with a few thousand of them.
func TestALookThatManyPlacesShareIsReadOnce(t *testing.T) {
	const places, size = 500, 500_000
	data := pdftest.SharedLook(places, size)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	form, err := ReadForm(t.Context(), io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data))), "")
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	require.Len(t, form.Fields[0].Places, places)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(places*size/2))
}

// A reset puts the default into the field, which mustn't tick a box whose default is written "No" or that has none.
func TestTheDefaultOfABoxTicksItOnlyWhereTheFileSaysSo(t *testing.T) {
	data := pdftest.Needed()
	form, err := ReadForm(t.Context(), io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data))), "")
	require.NoError(t, err)
	defaults := map[string][]string{}
	for _, f := range form.Fields {
		defaults[f.Name] = f.Default
	}
	assert.NotEqual(t, []string{"Yes"}, defaults["no"])
	assert.Empty(t, defaults["unsaid"])
	assert.Equal(t, []string{"on"}, defaults["tick"])
}
