package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// Making and proving the file takes seconds for a long document, so a save takes that of the check when nothing is new.
func TestASaveTakesTheFileOfTheCheck(t *testing.T) {
	t.Cleanup(func() { beforeProof = func(data []byte) []byte { return data } })
	var made [][]byte
	beforeProof = func(data []byte) []byte {
		made = append(made, data)
		return data
	}
	other := [4]float64{60, 600, 200, 640}
	edit := func(t *testing.T, s *Session, op string) {
		require.NoError(t, tryEdit(t.Context(), s, op, true))
	}
	turn := func(t *testing.T, s *Session) {
		edit(t, s, `{"type":"pages.rotate","pages":["`+s.Snapshot().State.Pages[1].ID+`"],"by":90}`)
	}
	for name, test := range map[string]struct {
		between func(t *testing.T, s *Session)
		again   bool
	}{
		"nothing": {func(*testing.T, *Session) {}, false},
		"a question for the name": {func(t *testing.T, s *Session) {
			_, err := s.Save(t.Context(), SaveOptions{})
			require.Equal(t, CodeNeedsName, code(err))
		}, false},
		"a change": {turn, true},
		"a change that is undone": {func(t *testing.T, s *Session) {
			turn(t, s)
			_, err := s.Undo(s.Snapshot().Rev)
			require.NoError(t, err)
		}, true},
		"undone and done again": {func(t *testing.T, s *Session) {
			_, err := s.Undo(s.Snapshot().Rev)
			require.NoError(t, err)
			_, err = s.Redo(s.Snapshot().Rev)
			require.NoError(t, err)
		}, true},
		"another area": {func(t *testing.T, s *Session) {
			mark(t, s, 0, other)
			edit(t, s, `{"type":"redact.apply","picture":[]}`)
		}, true},
		"another title": {func(t *testing.T, s *Session) {
			edit(t, s, `{"type":"meta.set","title":"new"}`)
		}, true},
		"a check that was called off": {func(_ *testing.T, s *Session) { s.StopRedactionCheck() }, true},
		"a save that failed": {func(t *testing.T, s *Session) {
			_, err := s.Save(t.Context(), SaveOptions{Path: filepath.Join(t.TempDir(), "missing", "x.pdf")})
			require.Error(t, err)
			made = made[:1]
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			made = nil
			s := openEditing(t, saveStore(t), pdftest.PlainSecrets(""), "")
			mark(t, s, 0, pdftest.SecretArea)
			apply(t, s)
			require.Len(t, made, 1)
			test.between(t, s)
			path := filepath.Join(t.TempDir(), "redacted.pdf")
			_, err := s.Save(t.Context(), SaveOptions{Path: path})
			require.NoError(t, err)
			written := contents(t, path)
			hasNone(t, written, "")
			if test.again {
				require.Len(t, made, 2)
				assert.NotEqual(t, made[0], written)
			} else {
				require.Len(t, made, 1)
				assert.Equal(t, made[0], written, "the proven file itself")
			}
			assert.Nil(t, s.proven, "it doesn't stay in memory")
		})
	}
}

func TestAProvenFileIsNotTakenWithoutTheQuestionsOfASave(t *testing.T) {
	t.Run("another program wrote into the opened file", func(t *testing.T) {
		inMemory(t, 1000)
		s := openEditing(t, saveStore(t), pdftest.PlainSecrets(""), "")
		mark(t, s, 0, pdftest.SecretArea)
		apply(t, s)
		require.NotNil(t, s.proven)
		path := s.Snapshot().Path
		data := contents(t, path)
		data[len(data)/2]++
		file, err := os.OpenFile(path, os.O_WRONLY, 0)
		require.NoError(t, err)
		_, err = file.WriteAt(data, 0)
		require.NoError(t, err)
		require.NoError(t, file.Close())
		_, err = s.Save(t.Context(), SaveOptions{Path: filepath.Join(t.TempDir(), "x.pdf")})
		assert.Equal(t, CodeReopen, code(err))
		assert.Nil(t, s.proven)
	})
	t.Run("the signature", func(t *testing.T) {
		s := openEditing(t, saveStore(t), signedFile(t), "")
		mark(t, s, 0, [4]float64{50, 700, 300, 800})
		apply(t, s)
		require.NotNil(t, s.proven)
		s.mu.Lock()
		s.agreed = false
		s.mu.Unlock()
		_, err := s.Save(t.Context(), SaveOptions{Path: s.Snapshot().Path})
		assert.Equal(t, CodeSigned, code(err))
	})
	t.Run("a file that is too large", func(t *testing.T) {
		t.Cleanup(func() { mostProven = 256 << 20 })
		mostProven = 100
		s := openEditing(t, saveStore(t), pdftest.PlainSecrets(""), "")
		mark(t, s, 0, pdftest.SecretArea)
		apply(t, s)
		assert.Nil(t, s.proven)
	})
	t.Run("a document that is closed", func(t *testing.T) {
		s := openEditing(t, saveStore(t), pdftest.PlainSecrets(""), "")
		mark(t, s, 0, pdftest.SecretArea)
		apply(t, s)
		require.NoError(t, s.store.Close(s.ID, true))
		assert.Nil(t, s.proven)
	})
}
