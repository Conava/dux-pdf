package engine

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func TestButtonsAreDrawnInAnotherStateForAMoment(t *testing.T) {
	e := New(pdftest.CompileCache(t.TempDir()))
	t.Cleanup(func() { assert.NoError(t, e.Close()) })
	looks := map[string]pdftest.Look{}
	for _, look := range pdftest.FormLooks() {
		looks[look.Name] = look
	}
	// Only the state says that this box is ticked.
	src := formSource(t, bytes.Replace(pdftest.Form(), []byte("/T(ticked)/V/Yes"), []byte("/T(ticked)      "), 1))
	// With a size nothing else is asked about the page in between.
	page := RenderRequest{W: 595, H: 842, Width: 595, Height: 842}
	require.NoError(t, e.With(context.Background(), src, Interactive, func(d Doc) error {
		asInFile := drawForm(t, d, page)
		// The list of the page starts with an entry that is no annotation, so the box is at 2 and the buttons from 4.
		other := page
		other.States = []ButtonState{{2, ""}, {4, ""}, {5, "b"}}
		black := [3]byte{}
		for range 2 {
			drawn := drawForm(t, d, other)
			for _, name := range []string{"ticked", "radio chosen", "radio other"} {
				assert.Equal(t, black, drawn.at(looks[name]), "%s has its other look", name)
			}
			assert.Equal(t, looks["unticked"].Color, drawn.at(looks["unticked"]))
			assert.Equal(t, asInFile, drawForm(t, d, page))
		}
		return nil
	}))
}
