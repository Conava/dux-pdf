package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func TestAFileWithMillionsOfObjectsIsRefusedBeforeItIsOpened(t *testing.T) {
	st, _ := testStore(t)
	path := filepath.Join(t.TempDir(), "free.pdf")
	require.NoError(t, os.WriteFile(path, pdftest.FreeEntries(4_000_000), 0o600))

	_, _, err := st.Open(t.Context(), path, "")
	assert.Equal(t, engine.CodeTooLarge, code(err), "open: %v", err)
	_, err = st.Inspect(t.Context(), path, "")
	assert.Equal(t, engine.CodeTooLarge, code(err), "inspect: %v", err)

	s := openData(t, st, pdftest.Text(1))
	_, err = s.insert(t.Context(), doc.InsertFrom{Kind: doc.KindFile, Path: path})
	assert.Equal(t, engine.CodeTooLarge, code(err), "insert: %v", err)
}
