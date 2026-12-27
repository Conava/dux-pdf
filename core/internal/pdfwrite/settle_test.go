package pdfwrite

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// Whoever asks for this need not write new looks and values afterwards.
func TestAPreparedFileHasNeitherTheValuesNorTheirLooks(t *testing.T) {
	data := section(pdftest.SecretForm())
	form, err := ReadForm(t.Context(), data, "")
	require.NoError(t, err)
	var fields []doc.Settled
	for _, f := range form.Fields {
		if f.Type != doc.PushButton {
			fields = append(fields, doc.Settled{Page: f.Places[0].Page, Index: f.Places[0].Index, KeepsValue: f.Name == "total"})
		}
	}
	prepared, _, err := Prepare(t.Context(), data, "", Preparation{Redacted: true, Fields: fields})
	require.NoError(t, err)
	after, err := ReadForm(t.Context(), prepared, "")
	require.NoError(t, err)
	require.Len(t, after.Fields, len(form.Fields))
	for i, f := range after.Fields {
		assert.Equal(t, form.Fields[i].Name, f.Name)
		assert.Equal(t, form.Fields[i].Type, f.Type)
		assert.False(t, f.Calculated, f.Name)
		if f.Name == "total" {
			assert.Equal(t, []string{pdftest.SecretTotal}, f.Values)
			assert.True(t, f.Places[0].Drawn)
			continue
		}
		assert.Empty(t, f.Values, f.Name)
		for _, p := range f.Places {
			assert.Equal(t, f.Type == doc.PushButton, p.Drawn, f.Name)
		}
	}
	assert.Empty(t, after.Order)
}

func TestAFieldThatIsNotWhereItWasIsNotPrepared(t *testing.T) {
	for name, field := range map[string]doc.Settled{
		"no such page":   {Page: 9},
		"no such place":  {Page: 1, Index: 900},
		"no such option": {Page: 0, Index: 2, Options: []int{3}},
	} {
		_, _, err := Prepare(t.Context(), section(pdftest.SecretForm()), "", Preparation{Redacted: true, Fields: []doc.Settled{field}})
		assert.Error(t, err, name)
	}
}
