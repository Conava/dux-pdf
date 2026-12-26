package pdfwrite

import (
	"testing"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/stretchr/testify/assert"
)

// These are written into saved files. A changed one loses what the app knows about annotations it saved earlier.
func TestNamesStoredInFilesStay(t *testing.T) {
	assert.Equal(t, "dux-pdf-", doc.NamePrefix)
	assert.Equal(t, "DuxPDFInsets", engine.InsetsKey)
	assert.Equal(t, "DuxPDFBorderColor", engine.BorderColorKey)
	assert.Equal(t, "DuxPDFUpright", engine.UprightKey)
	assert.Equal(t, "DuxPDFTip", engine.TipKey)
	assert.Equal(t, "DuxPDFTaken", takenKey)
}
