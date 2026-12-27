package pdfwrite

import (
	"context"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/enginetest"
	removal "github.com/Conava/dux-pdf/core/internal/redact"
)

// strip takes the way of a save for a page that keeps its text.
func strip(t *testing.T, data []byte, password string, areas [][4]float64, annots []int) *redacted {
	t.Helper()
	r := &redacted{t: t, engine: enginetest.Start(t, compiled), original: opening(t, data, password), password: password, areas: areas}
	done, refused, _, err := Strip(t.Context(), r.original.Reader(), password, Stripping{Areas: map[int][][4]float64{0: areas}})
	require.NoError(t, err)
	require.Empty(t, refused)
	redaction := Redaction{Content: done[0], Annots: annots}
	r.prepared, _, err = Prepare(t.Context(), r.original.Reader(), password, Preparation{
		Encrypted: password != "", TakeMetadata: password != "", Redactions: map[int]Redaction{0: redaction},
	})
	require.NoError(t, err)
	r.made = r.writtenAnew(opening(t, everyByte(t, r.prepared), password))
	r.result = r.cleaned(r.made)
	require.NoError(t, r.engine.With(t.Context(), r.original, engine.Interactive, func(d engine.Doc) error {
		boxes, err := d.Pages()
		for page := range boxes {
			r.traced = append(r.traced, Traced{Index: page})
		}
		return err
	}))
	r.traced[0].Redaction = &redaction
	return r
}

func everyByte(t *testing.T, data interface {
	ReadAt(p []byte, at int64) (int, error)
	Size() int64
}) []byte {
	t.Helper()
	all := make([]byte, data.Size())
	_, err := data.ReadAt(all, 0)
	require.NoError(t, err)
	return all
}

func (r *redacted) proof(result []byte) error {
	if err := r.leftovers(result); err != nil {
		return err
	}
	return engine.CheckRemoval(r.t.Context(), r.engine, r.original, 0, opening(r.t, r.made, r.password), opening(r.t, result, r.password), 0, r.areas, r.traced[0].Redaction.Content.Changed, nil)
}

// around is what somebody marks who selects a word.
func (r *redacted) around(data []byte, word string) [4]float64 {
	r.t.Helper()
	var box [4]float64
	require.NoError(r.t, r.engine.With(r.t.Context(), opening(r.t, data, r.password), engine.Interactive, func(d engine.Doc) error {
		text, err := d.Text(0)
		at := strings.Index(string(text.Runes), word)
		require.GreaterOrEqual(r.t, at, 0, word)
		at = len([]rune(string(text.Runes)[:at]))
		box = text.Boxes[at]
		for _, b := range text.Boxes[at : at+len([]rune(word))] {
			box = [4]float64{min(box[0], b[0]), min(box[1], b[1]), max(box[2], b[2]), max(box[3], b[3])}
		}
		return err
	}))
	return box
}

func TestOnlyWhatIsMarkedGoesFromAPageThatKeepsItsText(t *testing.T) {
	data := pdftest.PlainSecrets("/Rotate 90")
	encrypted, err := Encrypt(t.Context(), data, pdftest.UserPassword)
	require.NoError(t, err)
	for name, test := range map[string]struct {
		data     []byte
		password string
	}{"plain": {data, ""}, "protected": {encrypted, pdftest.UserPassword}} {
		t.Run(name, func(t *testing.T) {
			require.NotEmpty(t, mentions(t, test.data, test.password, pdftest.SecretWord))
			r := strip(t, test.data, test.password, [][4]float64{pdftest.SecretArea}, pdftest.SecretAnnots)
			assert.NoError(t, r.proof(r.result))
			assert.Empty(t, mentions(t, r.result, test.password, pdftest.SecretWord))
			assert.ElementsMatch(t, []string{"This line stays readable.", "So does the next one.", pdftest.SharedWord},
				strings.Split(strings.TrimRight(r.text(r.result, 0), "\r\n"), "\r\n"))
			assert.Equal(t, r.text(test.data, 1), r.text(r.result, 1), "the other page has its text")
			assert.Contains(t, r.text(r.result, 0), "stays readable")
		})
	}
}

func TestAPageThatCanNotKeepItsTextIsRefusedWithoutAnyOfIt(t *testing.T) {
	data := section(pdftest.Secrets(""))
	done, refused, _, err := Strip(t.Context(), data, "", Stripping{Areas: map[int][][4]float64{0: {pdftest.SecretArea}, 1: corner}})
	require.NoError(t, err)
	assert.Contains(t, done, 1)
	assert.NotContains(t, done, 0)
	require.ErrorIs(t, refused[0], removal.ErrUnsure)
	assert.NotContains(t, refused[0].Error(), pdftest.SecretWord)
	_, _, _, err = Strip(t.Context(), data, "", Stripping{Areas: map[int][][4]float64{7: corner}})
	assert.Error(t, err, "no such page")
}

func TestWhatStrippingLeavesBehindIsFound(t *testing.T) {
	t.Cleanup(func() { stripPage = removal.Strip })
	data := pdftest.Text(1)
	looking := &redacted{t: t, engine: enginetest.Start(t, compiled), original: opening(t, data, "")}
	area := looking.around(data, "phrase")
	narrow := removal.Box(area[0], area[1], area[2]-8, area[3])

	stripPage = func(ctx context.Context, page removal.Page, areas []removal.Area) (removal.Result, error) {
		return removal.Strip(ctx, page, []removal.Area{narrow})
	}
	r := strip(t, data, "", [][4]float64{area}, nil)
	assert.ErrorContains(t, r.proof(r.result), "a character is left")

	stripPage = func(ctx context.Context, page removal.Page, areas []removal.Area) (removal.Result, error) {
		result, err := removal.Strip(ctx, page, append(areas, removal.Box(area[0], area[1]-60, area[2], area[1]-30)))
		result.Changed = nil
		return result, err
	}
	r = strip(t, data, "", [][4]float64{area}, nil)
	assert.ErrorContains(t, r.proof(r.result), "outside of the redacted areas is gone")

	stripPage = removal.Strip
	r = strip(t, data, "", [][4]float64{area}, nil)
	require.NoError(t, r.proof(r.result))
	for name, put := range map[string]func(*restorer){
		"the old content": func(p *restorer) {
			page := p.page(0)
			page["Contents"] = types.Array{page["Contents"], p.copied(p.original()["Contents"])}
		},
		"something else": func(p *restorer) {
			other, err := p.now.stream([]byte("0 0 1 rg 10 10 20 20 re f"), types.Dict{})
			require.NoError(t, err)
			page := p.page(0)
			page["Contents"] = types.Array{page["Contents"], other}
		},
	} {
		assert.ErrorIs(t, r.leftovers(r.changed(put)), ErrLeftover, name)
	}
}

func TestAFormThatStaysLosesWhatItListsWithoutShowingIt(t *testing.T) {
	const font = "/Font<</F1<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>>>"
	data := pdfOf("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 300 400]/Resources 4 0 R/Contents 5 0 R>>",
		"<<"+font+"/XObject<</Stays 6 0 R/Unused 7 0 R>>>>",
		pdfStreamOf("", "BT /F1 12 Tf 20 300 Td (Marked) Tj ET q 1 0 0 1 20 100 cm /Stays Do Q"),
		pdfStreamOf("/Type/XObject/Subtype/Form/BBox[0 0 200 30]/Resources 4 0 R", "BT /F1 12 Tf 0 10 Td (Shown by a form) Tj ET"),
		pdfStreamOf("/Type/XObject/Subtype/Form/BBox[0 0 200 30]/Resources<<"+font+">>", "BT /F1 12 Tf 0 10 Td ("+pdftest.SecretWord+") Tj ET"))
	r := strip(t, data, "", [][4]float64{{15, 290, 100, 315}}, nil)
	assert.NoError(t, r.proof(r.result))
	assert.Empty(t, mentions(t, r.result, "", pdftest.SecretWord))
	assert.Equal(t, "Shown by a form", r.text(r.result, 0))
}

// Moves that nothing is shown after tell where the removed letters were.
func TestAPageWithTracesOfWhatWasRemovedIsRefused(t *testing.T) {
	before := stripPage
	t.Cleanup(func() { stripPage = before })
	for traces, fine := range map[string]bool{"": true, "BT 7 0 Td 6 0 Td ET\n": false} {
		stripPage = func(ctx context.Context, page removal.Page, areas []removal.Area) (removal.Result, error) {
			result, err := before(ctx, page, areas)
			result.Content = append(result.Content, traces...)
			return result, err
		}
		done, refused, _, err := Strip(t.Context(), section(pdftest.PlainSecrets("")), "", Stripping{Areas: map[int][][4]float64{0: {pdftest.SecretArea}}})
		require.NoError(t, err)
		assert.Equal(t, fine, done[0] != nil)
		assert.Equal(t, fine, refused[0] == nil)
	}
}
