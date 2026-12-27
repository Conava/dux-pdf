package pdfwrite

import (
	"bytes"
	"context"
	"crypto/sha256"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// Some programs write a scanned page in just the way that a page is written here when it becomes a picture.
func TestAPageLikeAPictureOfOursIsRedacted(t *testing.T) {
	const content = "q\n200 0 0 100 0 0 cm\n/Im0 Do\nQ\n"
	page := "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 100]/Resources<</XObject<</Im0 6 0 R>>>>/Contents 5 0 R>>"
	data := pdfOf("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 2/Kids[3 0 R 4 0 R]>>", page, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 100]>>",
		pdfStreamOf("", content), pdfStreamOf("/Type/XObject/Subtype/Image/Width 40/Height 20/ColorSpace/DeviceGray/BitsPerComponent 8", string(bytes.Repeat([]byte("ab"), 400))))
	encrypted, err := Encrypt(t.Context(), data, pdftest.UserPassword)
	require.NoError(t, err)
	for password, data := range map[string][]byte{"": data, pdftest.UserPassword: encrypted} {
		r := redact(t, data, password, [][4]float64{{20, 20, 60, 40}}, nil)
		require.Equal(t, content, string(newDrawing(r.traced[0].Redaction.Picture).content))
		require.NoError(t, r.leftovers(r.result))

		assert.ErrorIs(t, r.leftovers(r.changed(func(r *restorer) {
			r.page(1)["Contents"] = r.copied(r.original()["Contents"])
		})), ErrLeftover, "the old content is known by its number")
	}
}

// A stream with the same bytes as an old one is only allowed at the place where this save wrote it.
func TestOnlyStreamsOfThisSaveMayBeLikeOldOnes(t *testing.T) {
	const table = "the table of an old font"
	data := pdfOf("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>", "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 100]>>", pdfStreamOf("", table))
	_, err := alone(t.Context(), func(ctx context.Context) (struct{}, error) {
		f, err := read(ctx, section(data), "", model.LISTINFO)
		require.NoError(t, err)
		print := sha256.Sum256([]byte(table))
		old := prints{print: true}
		assert.NoError(t, f.noneOf(old, nil, Wrote{4: print}))
		assert.NoError(t, f.noneOf(prints{}, nil, nil))
		assert.ErrorIs(t, f.noneOf(old, nil, nil), ErrLeftover)
		assert.ErrorIs(t, f.noneOf(old, nil, Wrote{5: print}), ErrLeftover, "it was written somewhere else")
		assert.ErrorIs(t, f.noneOf(old, nil, Wrote{4: sha256.Sum256([]byte("new"))}), ErrLeftover, "something else was written there")
		return struct{}{}, nil
	})
	require.NoError(t, err)
}
