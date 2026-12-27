package session

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// mark marks areas in user space for redaction.
func mark(t *testing.T, s *Session, page int, areas ...[4]float64) {
	t.Helper()
	snap := s.Snapshot()
	annot := doc.PageAnnot{Page: snap.State.Pages[page].ID, Annot: doc.Annot{Kind: doc.Redact}}
	for _, a := range areas {
		annot.Quads = append(annot.Quads, [8]float64{a[0], a[3], a[2], a[3], a[0], a[1], a[2], a[1]})
	}
	_, err := s.Mutate(t.Context(), Mutation{BaseRev: snap.Rev}, func(env doc.Env) (doc.Operation, error) {
		return doc.NewAnnotAdd(env, []doc.PageAnnot{annot})
	})
	require.NoError(t, err)
}

// apply does what the window does: it checks, and applies with the answer.
func apply(t *testing.T, s *Session) RedactionCheck {
	t.Helper()
	found, err := s.CheckRedaction(t.Context())
	require.NoError(t, err)
	assert.Equal(t, s.Snapshot().Rev, found.Rev)
	var pictures []string
	for _, page := range found.Pages {
		if page.Picture {
			pictures = append(pictures, `"`+page.Page+`"`)
		}
	}
	require.NoError(t, tryEdit(t.Context(), s, `{"type":"redact.apply","picture":[`+strings.Join(pictures, ",")+`]}`, true))
	return found
}

// saveRedacted saves under a new name and returns the document that takes the place of s.
func saveRedacted(t *testing.T, s *Session) *Session {
	t.Helper()
	assert.Equal(t, true, s.Document()["needsName"])
	before := contents(t, s.Snapshot().Path)
	_, err := s.Save(t.Context(), SaveOptions{ConfirmSigned: true})
	require.Equal(t, CodeNeedsName, code(err))
	path := filepath.Join(t.TempDir(), "redacted.pdf")
	saved, err := s.Save(t.Context(), SaveOptions{Path: path, ConfirmSigned: true})
	require.NoError(t, err)
	require.NotNil(t, saved.Redacted)
	assert.Equal(t, before, contents(t, s.Snapshot().Path), "the opened file")
	_, err = s.store.Get(s.ID)
	assert.Equal(t, CodeNoDocument, code(err))
	assert.Equal(t, path, saved.Redacted.Snapshot().Path)
	assert.Equal(t, false, saved.Redacted.Document()["needsName"])
	assert.Equal(t, false, saved.Redacted.Document()["dirty"])
	assert.Equal(t, false, saved.Redacted.Document()["canUndo"])
	return saved.Redacted
}

func hasNone(t *testing.T, data []byte, password string) {
	t.Helper()
	for _, part := range []string{pdftest.SecretWord, pdftest.SecretWord[:6], pdftest.SecretWord[6:]} {
		assert.Empty(t, pdftest.Mentions(t, data, password, part), part)
	}
}

func textOf(t *testing.T, st *Store, src *engine.Source, page int) (lines []string) {
	t.Helper()
	require.NoError(t, st.Engine.With(t.Context(), src, engine.Interactive, func(d engine.Doc) error {
		text, err := d.Text(page)
		lines = strings.FieldsFunc(string(text.Runes), func(r rune) bool { return r == '\n' || r == '\r' })
		return err
	}))
	slices.Sort(lines)
	return lines
}

var staysReadable = []string{pdftest.SharedWord, "So does the next one.", "This line stays readable."}

func TestWhatWasRedactedIsNowhereInTheSavedFile(t *testing.T) {
	const otherPages = 1
	for name, test := range map[string]struct {
		data     []byte
		password string
		picture  bool
		begin    func(t *testing.T, s *Session)
		pages    int // how many show the page with the secrets
	}{
		"keeps its text":       {data: pdftest.PlainSecrets(""), pages: 1},
		"becomes a picture":    {data: pdftest.Secrets(""), picture: true, pages: 1},
		"turned":               {data: pdftest.PlainSecrets("/Rotate 90"), pages: 1},
		"turned, as a picture": {data: pdftest.Secrets("/CropBox[20 30 590 840]/Rotate 270"), picture: true, pages: 1},
		"protected":            {data: encrypted(t, pdftest.PlainSecrets(""), ciphers["AES-256"], "open", model.PermissionsAll), password: "open", pages: 1},
		"protected, a picture": {data: encrypted(t, pdftest.Secrets(""), ciphers["AES-128"], "open", model.PermissionsAll), password: "open", picture: true, pages: 1},
		"something in the way": {data: append([]byte("junk\n"), pdftest.PlainSecrets("")...), pages: 1},
		"turned here and moved": {data: pdftest.PlainSecrets(""), pages: 1, begin: func(t *testing.T, s *Session) {
			edit(t, s, rotateFirst)
			edit(t, s, `{"type":"pages.move","pages":["P0"],"before":null}`)
		}},
		"copied before": {data: pdftest.PlainSecrets(""), pages: 2, begin: func(t *testing.T, s *Session) {
			edit(t, s, copyOp(t, s.Snapshot().State.Pages[1].ID, s.Snapshot().State.Pages[0]))
		}},
		"copied before, as a picture": {data: pdftest.Secrets(""), pages: 2, picture: true, begin: func(t *testing.T, s *Session) {
			edit(t, s, copyOp(t, s.Snapshot().State.Pages[1].ID, s.Snapshot().State.Pages[0]))
		}},
		"with other changes": {data: pdftest.PlainSecrets(""), pages: 1, begin: func(t *testing.T, s *Session) {
			edit(t, s, strings.NewReplacer(",300,", ",500,", ",320,", ",520,", ",320]", ",520]").Replace(addHighlight))
			edit(t, s, `{"type":"meta.set","title":"New title"}`)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			require.NotEmpty(t, pdftest.Mentions(t, bytes.TrimPrefix(test.data, []byte("junk\n")), test.password, pdftest.SecretWord))
			st := saveStore(t)
			s := openEditing(t, st, test.data, test.password)
			if test.begin != nil {
				test.begin(t, s)
			}
			secret := slices.IndexFunc(s.Snapshot().State.Pages, func(p *doc.Page) bool { return p.Index == 0 })
			mark(t, s, secret, pdftest.SecretArea)
			links := pageLinks(t, s, secret)
			found := apply(t, s)
			require.Len(t, found.Pages, test.pages)
			for _, page := range found.Pages {
				assert.Equal(t, test.picture, page.Picture)
			}
			assert.Less(t, len(pageLinks(t, s, secret)), len(links), "the link below the area")

			before := pagePicture(t, st, s, secret)
			next := saveRedacted(t, s)
			data := contents(t, next.Snapshot().Path)
			hasNone(t, data, test.password)
			if !test.picture { // which has other edges
				assert.Less(t, differentColors(before, pagePicture(t, st, next, secret)), 60, "it looks as it did")
			}
			pages := next.Snapshot().State.Pages
			require.Len(t, pages, test.pages+otherPages)
			for i := range pages {
				lines := textOf(t, st, next.Source(next.base), i)
				if slices.Contains(lines, "Second page") {
					continue
				}
				if test.data[0] == '%' && strings.Contains(string(test.data), "CropBox") {
					continue
				}
				assert.Equal(t, staysReadable, lines)
			}
			require.Len(t, pageLinks(t, next, secret), 1)
			other := slices.IndexFunc(pages, func(p *doc.Page) bool {
				return slices.Contains(textOf(t, st, next.Source(next.base), p.Index), "Second page")
			})
			assert.Equal(t, pages[other].ID, pageLinks(t, next, secret)[0].Page)
			annots, err := next.PageInfo(t.Context(), pages[secret].ID)
			require.NoError(t, err)
			if name == "with other changes" {
				require.Len(t, annots.Annots, 1)
				assert.Equal(t, doc.Highlight, annots.Annots[0].Kind)
				assert.Equal(t, "New title", next.Snapshot().State.Meta.Title)
			} else {
				assert.Empty(t, annots.Annots)
			}
		})
	}
}

func pageLinks(t *testing.T, s *Session, page int) []Link {
	t.Helper()
	info, err := s.PageInfo(t.Context(), s.Snapshot().State.Pages[page].ID)
	require.NoError(t, err)
	return info.Links
}

func TestAPageOfAnotherFileIsRedacted(t *testing.T) {
	for name, data := range map[string][]byte{"keeps its text": pdftest.PlainSecrets(""), "becomes a picture": pdftest.Secrets("")} {
		t.Run(name, func(t *testing.T) {
			st := saveStore(t)
			s := openEditing(t, st, pdftest.Annotations(), "")
			other := filepath.Join(t.TempDir(), "other.pdf")
			require.NoError(t, os.WriteFile(other, data, 0o600))
			edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+other+`"}}`)
			mark(t, s, 1, pdftest.SecretArea)
			// A copy that was made after marking has the mark too.
			edit(t, s, copyOp(t, "", s.Snapshot().State.Pages[1]))
			count := len(s.Snapshot().State.Pages)
			assert.Len(t, apply(t, s).Pages, 2)
			next := saveRedacted(t, s)
			hasNone(t, contents(t, next.Snapshot().Path), "")
			require.Len(t, next.Snapshot().State.Pages, count)
			for _, page := range []int{0, 2} {
				assert.Equal(t, staysReadable, textOf(t, st, next.Source(next.base), page))
			}
			original, _, err := st.Open(t.Context(), s.Snapshot().Path, "")
			require.NoError(t, err)
			assert.Equal(t, textOf(t, st, original.Source(original.base), 0), textOf(t, st, next.Source(next.base), 1))
			assert.Len(t, annotsOf(t, st, next.Source(next.base), 1), len(annotsOf(t, st, original.Source(original.base), 0)))
		})
	}
}

func TestMarksAreAnnotationsUntilTheyAreApplied(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.PlainSecrets(""), "")
	page := s.Snapshot().State.Pages[0].ID
	add := `{"type":"annot.add","annots":[{"page":"P0","kind":"redact","quads":[[40,50,560,50,40,370,560,370]]}]}`
	require.NoError(t, s.SetMode(Browse))
	assert.Equal(t, CodeBrowse, code(tryEdit(t.Context(), s, add, false)))
	require.NoError(t, s.SetMode(Edit))
	assert.Equal(t, "INVALID", code(tryEdit(t.Context(), s, `{"type":"redact.apply"}`, false)), "nothing is marked")
	_, err := s.CheckRedaction(t.Context())
	assert.Equal(t, "INVALID", code(err))
	edit(t, s, add)

	listed := func(s *Session) Annot {
		info, err := s.PageInfo(t.Context(), s.Snapshot().State.Pages[0].ID)
		require.NoError(t, err)
		return info.Annots[len(info.Annots)-1]
	}
	assert.Equal(t, doc.Redact, listed(s).Kind)
	assert.Equal(t, doc.Can{Delete: true}, listed(s).Can)
	assert.Equal(t, "INVALID", code(tryEdit(t.Context(), s, `{"type":"annot.update","id":"`+listed(s).ID+`","text":"a"}`, false)))
	assert.Equal(t, false, s.Document()["needsName"])
	path := save(t, s, SaveOptions{}).Path
	data := string(contents(t, path))
	assert.Contains(t, data, "/Subtype/Redact")
	assert.Contains(t, data, "/IC[0 0 0]")
	assert.NotContains(t, data[len(pdftest.PlainSecrets("")):], "/F 4", "it isn't printed")
	assert.NotEmpty(t, pdftest.Mentions(t, []byte(data), "", pdftest.SecretWord))
	require.NoError(t, st.Close(s.ID, false))

	// Another day, or another program.
	s, _, err = st.Open(t.Context(), path, "")
	require.NoError(t, err)
	require.NoError(t, s.SetMode(Edit))
	assert.NotEqual(t, page, s.Snapshot().State.Pages[0].ID)
	assert.Equal(t, doc.Redact, listed(s).Kind)
	assert.Equal(t, [4]float64{40, 50, 520, 320}, listed(s).Rect)
	apply(t, s)
	hasNone(t, contents(t, saveRedacted(t, s).Snapshot().Path), "")
}

func TestWhatOfAMarkAnotherProgramMadeCountsIsItsArea(t *testing.T) {
	quads := "/QuadPoints[60 710 200 715 60 695 200 700]" // slanted
	page := "/Contents 4 0 R/Resources<</Font<</F1<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>>>>>"
	text := stream("", "BT /F1 12 Tf 60 700 Td (Quavondrel) Tj 0 -40 Td (stays) Tj ET")
	for name, mark := range map[string]string{"with quads": "/Rect[0 0 10 10]" + quads, "only a rect": "/Rect[60 695 200 715]"} {
		t.Run(name, func(t *testing.T) {
			data := written("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
				"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]"+page+"/Annots[5 0 R]>>", text, "<</Type/Annot/Subtype/Redact"+mark+">>")
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			apply(t, s)
			next := saveRedacted(t, s)
			hasNone(t, contents(t, next.Snapshot().Path), "")
			assert.Equal(t, []string{"stays"}, textOf(t, st, next.Source(next.base), 0))
		})
	}
}

// withLeftover puts the word where nothing refers to it: between the last object and the table.
func withLeftover(data []byte) []byte {
	table := bytes.LastIndex(data, []byte("\nxref")) + 1
	head, number, _ := bytes.Cut(data[table:], []byte("startxref"))
	start, err := strconv.Atoi(strings.Fields(string(number))[0])
	if err != nil || start != table {
		panic("no table")
	}
	word := "%" + pdftest.SecretWord + "\n"
	return slices.Concat(data[:table], []byte(word), head, fmt.Appendf(nil, "startxref\n%d\n%%%%EOF\n", start+len(word)))
}

// applyWithLeftover has the check refuse a file with something put back. Then it applies the marks as if nothing were
// wrong, and leaves a document whose next save has to make the file itself, again with something put back.
func applyWithLeftover(t *testing.T, s *Session, putBack func(data []byte) []byte) {
	t.Helper()
	beforeProof = putBack
	_, err := s.CheckRedaction(t.Context())
	require.Equal(t, CodeRedact, code(err), "the check")
	assert.NotContains(t, err.Error(), pdftest.SecretWord)
	require.Nil(t, s.proven, "no save may take a refused file")
	beforeProof = func(data []byte) []byte { return data }
	apply(t, s)
	require.NotNil(t, s.proven)
	s.StopRedactionCheck()
	require.Nil(t, s.proven)
	beforeProof = putBack
}

func TestNothingIsWrittenWhenSomethingIsLeft(t *testing.T) {
	t.Cleanup(func() { beforeProof = func(data []byte) []byte { return data } })
	for name, data := range map[string][]byte{"keeps its text": pdftest.PlainSecrets(""), "becomes a picture": pdftest.Secrets("")} {
		t.Run(name, func(t *testing.T) {
			beforeProof = func(data []byte) []byte { return data }
			st := saveStore(t)
			s := openEditing(t, st, data, "")
			mark(t, s, 0, pdftest.SecretArea)
			applyWithLeftover(t, s, withLeftover)
			own, other := s.Snapshot().Path, filepath.Join(t.TempDir(), "new.pdf")
			for _, path := range []string{own, other} {
				_, err := s.Save(t.Context(), SaveOptions{Path: path})
				require.Equal(t, CodeRedact, code(err))
				assert.NotContains(t, err.Error(), pdftest.SecretWord)
			}
			assert.Equal(t, data, contents(t, own))
			assert.NoFileExists(t, other)
			assert.Empty(t, leftovers(t, own))
			_, err := s.printed(t.Context(), s.Snapshot().State, engine.Sheet{Pages: []int{0}})
			assert.Equal(t, CodeRedact, code(err), "nor is it printed")
			_, err = s.Undo(s.Snapshot().Rev)
			assert.NoError(t, err, "the document goes on")
		})
	}
}

func TestAPageWhoseProofFailsBecomesAPicture(t *testing.T) {
	t.Cleanup(func() { beforeProof = func(data []byte) []byte { return data } })
	st := saveStore(t)
	s := openEditing(t, st, pdftest.PlainSecrets(""), "")
	mark(t, s, 0, pdftest.SecretArea)
	times := 0
	beforeProof = func(data []byte) []byte {
		if times++; times > 1 {
			return data
		}
		return withLeftover(data)
	}
	assert.True(t, apply(t, s).Pages[0].Picture)
	assert.Equal(t, 2, times)
	hasNone(t, contents(t, saveRedacted(t, s).Snapshot().Path), "")
}

func TestUndoBringsBackWhatWasRedactedUntilItIsSaved(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.PlainSecrets(""), "")
	mark(t, s, 0, pdftest.SecretArea)
	before := firstPage(t, st, s)
	links := len(pageLinks(t, s, 0))
	apply(t, s)
	black := firstPage(t, st, s)
	assert.Greater(t, differentColors(before, black), 10_000)
	for _, corner := range [][2]int{{45, 55}, {555, 365}, {300, 200}} {
		at := 4 * (corner[1]*600 + corner[0])
		assert.Equal(t, []byte{0, 0, 0}, black[at:at+3])
	}
	_, err := s.Undo(s.Snapshot().Rev)
	require.NoError(t, err)
	assert.Equal(t, before, firstPage(t, st, s))
	assert.Len(t, pageLinks(t, s, 0), links)
	assert.Equal(t, false, s.Document()["needsName"])
	_, err = s.Redo(s.Snapshot().Rev)
	require.NoError(t, err)
	assert.Equal(t, black, firstPage(t, st, s))
	next := saveRedacted(t, s)
	_, err = next.Undo(next.Snapshot().Rev)
	assert.Equal(t, CodeInvalid, code(err))
}

func TestAreasOfSeveralRedactionsAddUp(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.PlainSecrets(""), "")
	mark(t, s, 0, pdftest.SecretArea)
	apply(t, s)
	mark(t, s, 0, [4]float64{40, 395, 560, 412})
	edit(t, s, addHighlight)
	found := apply(t, s)
	assert.False(t, found.Pages[0].Picture)
	// A page that was redacted and then copied is redacted twice.
	edit(t, s, copyOp(t, "", s.Snapshot().State.Pages[0]))
	next := saveRedacted(t, s)
	hasNone(t, contents(t, next.Snapshot().Path), "")
	for page := range 2 {
		assert.Equal(t, []string{pdftest.SharedWord, "This line stays readable."}, textOf(t, st, next.Source(next.base), page))
		assert.Len(t, annotsOf(t, st, next.Source(next.base), page), 2, "the highlight and the link")
	}
}

func TestCopiesOfAPageCanBeRedactedDifferently(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.PlainSecrets(""), "")
	mark(t, s, 0, pdftest.SecretArea)
	apply(t, s)
	edit(t, s, copyOp(t, "", s.Snapshot().State.Pages[0]))
	redacted := s.Snapshot().State.Pages[0]
	edit(t, s, copyOp(t, "", redacted))
	// The app itself redacts all of them alike, but a record of another version may not.
	mark(t, s, 1, [4]float64{40, 395, 560, 412})
	snap := s.Snapshot()
	_, err := s.Mutate(t.Context(), Mutation{BaseRev: snap.Rev}, func(doc.Env) (doc.Operation, error) {
		return &doc.RedactApply{Pages: []doc.RedactedPage{{
			Page: snap.State.Pages[1].ID, Redacted: doc.Redacted{Areas: [][4]float64{{40, 395, 560, 412}}}, Annots: []string{snap.State.Pages[1].Added[0].ID},
		}}}, nil
	})
	require.NoError(t, err)
	next := saveRedacted(t, s)
	hasNone(t, contents(t, next.Snapshot().Path), "")
	assert.Equal(t, []string{pdftest.SharedWord, "This line stays readable."}, textOf(t, st, next.Source(next.base), 1))
	assert.Equal(t, staysReadable, textOf(t, st, next.Source(next.base), 0))
	assert.Equal(t, staysReadable, textOf(t, st, next.Source(next.base), 2))
}

func TestARedactionComesBackAfterACrash(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openEditing(t, st, pdftest.Secrets(""), "")
	mark(t, s, 0, pdftest.SecretArea)
	apply(t, s)
	edit(t, s, copyOp(t, "", s.Snapshot().State.Pages[0]))
	s, _ = cameBack(t, st, root)
	next := saveRedacted(t, s)
	hasNone(t, contents(t, next.Snapshot().Path), "")
	assert.Empty(t, filesIn(t, root), "the copy for a crash is gone with the document")
}

func TestARedactedDocumentIsPrintedWithoutWhatIsGone(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.PlainSecrets(""), "")
	mark(t, s, 0, pdftest.SecretArea)
	marked, err := s.printed(t.Context(), s.Snapshot().State, engine.Sheet{Pages: []int{0}})
	require.NoError(t, err)
	assert.NotEmpty(t, pdftest.Mentions(t, marked, "", pdftest.SecretWord), "a mark alone removes nothing")
	apply(t, s)
	printed, err := s.printed(t.Context(), s.Snapshot().State, engine.Sheet{Pages: []int{0}})
	require.NoError(t, err)
	hasNone(t, printed, "")
	assert.Equal(t, staysReadable, textOf(t, st, openedSource(t, printed, ""), 0))
}

func TestTheCheckSaysWhatStays(t *testing.T) {
	st, sent := testStore(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	s := openEditing(t, st, pdftest.Secrets(""), "")
	mark(t, s, 0, pdftest.SecretArea)
	found, err := s.CheckRedaction(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []CheckedPage{{s.Snapshot().State.Pages[0].ID, true}}, found.Pages)
	assert.Equal(t, Stays{Properties: true, Found: []string{}, Pages: []string{}}, found.Stays, "the layer was only on the redacted page")
	assert.Equal(t, 2, s.Snapshot().Rev, "it changes nothing")
	assert.True(t, slices.ContainsFunc(sent.all(), func(event map[string]any) bool {
		return event["topic"] == "redact" && event["docId"] == s.ID && event["pages"] == 1
	}))

	edit(t, s, `{"type":"meta.set","title":"About `+strings.ToUpper(pdftest.SecretWord)+`"}`)
	found, err = s.CheckRedaction(t.Context())
	require.NoError(t, err)
	assert.Equal(t, Stays{Properties: true, Found: []string{"properties"}, Pages: []string{}}, found.Stays)
}

func TestACheckCanBeStopped(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.PlainSecrets(""), "")
	mark(t, s, 0, pdftest.SecretArea)
	st.Engine = replacedEngine{Engine: st.Engine, assemble: func(ctx context.Context, _ engine.Assembly, _ io.Writer) error {
		s.StopRedactionCheck()
		<-ctx.Done()
		return ctx.Err()
	}}
	_, err := s.CheckRedaction(t.Context())
	assert.ErrorIs(t, err, context.Canceled)
	s.StopRedactionCheck()
}

func TestNothingChangesWhileARedactedDocumentIsSaved(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, pdftest.PlainSecrets(""), "")
	mark(t, s, 0, pdftest.SecretArea)
	apply(t, s)
	real := st.Engine
	st.Engine = replacedEngine{Engine: real, assemble: func(ctx context.Context, plan engine.Assembly, w io.Writer) error {
		assert.Equal(t, CodeBusy, code(tryEdit(ctx, s, rotateFirst, false)))
		_, err := s.Undo(s.Snapshot().Rev)
		assert.Equal(t, CodeBusy, code(err))
		return real.Assemble(ctx, plan, w)
	}}
	saveRedacted(t, s)
}

func TestRedactingASignedFileAsks(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, signedFile(t), "")
	mark(t, s, 0, [4]float64{50, 700, 300, 800})
	apply := `{"type":"redact.apply"}`
	assert.Equal(t, CodeSigned, code(tryEdit(t.Context(), s, apply, false)))
	require.NoError(t, tryEdit(t.Context(), s, apply, true))
	assert.Nil(t, saveRedacted(t, s).Document()["signed"])
}

func TestARedactedDocumentIsSavedBeforeItsRestrictionsGo(t *testing.T) {
	st := saveStore(t)
	data := encrypted(t, pdftest.PlainSecrets(""), ciphers["AES-256"], "", model.PermissionsAll&^model.PermissionPrintRev2)
	s := openEditing(t, st, data, "")
	mark(t, s, 0, pdftest.SecretArea)
	apply(t, s)
	_, _, err := st.Unlock(t.Context(), s.ID, UnlockOptions{Copy: true})
	assert.Equal(t, CodeUnsaved, code(err))
	entries, err := os.ReadDir(filepath.Dir(s.Snapshot().Path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no copy")
}

func TestTheOpenedFileLosesItsCopiesWhenOnlyAnotherIsRedacted(t *testing.T) {
	st := saveStore(t)
	s := openEditing(t, st, described("Publisher"), "")
	other := filepath.Join(t.TempDir(), "other.pdf")
	require.NoError(t, os.WriteFile(other, pdftest.PlainSecrets(""), 0o600))
	edit(t, s, `{"type":"pages.insert","after":"P0","from":{"kind":"file","path":"`+other+`"}}`)
	mark(t, s, 1, pdftest.SecretArea)
	apply(t, s)
	data := contents(t, saveRedacted(t, s).Snapshot().Path)
	hasNone(t, data, "")
	assert.NotContains(t, string(data), "Publisher", "a description could tell something as well")
}

func TestADamagedFileIsPutTogetherBeforeItIsRedacted(t *testing.T) {
	st := saveStore(t)
	broken := pdftest.PlainSecrets("")
	at := bytes.LastIndex(broken, []byte("startxref\n")) + len("startxref\n")
	s := openEditing(t, st, slices.Concat(broken[:at], []byte("9"), broken[at:]), "")
	mark(t, s, 0, pdftest.SecretArea)
	apply(t, s)
	next := saveRedacted(t, s)
	hasNone(t, contents(t, next.Snapshot().Path), "")
	assert.Equal(t, staysReadable, textOf(t, st, next.Source(next.base), 0))

	// Without a second reader there is no proof.
	s = openEditing(t, st, written("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 1/Kids[3 0 R]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 600 850]/Annots 5/Contents 4 0 R>>", stream("", "0 0 100 100 re f")), "")
	mark(t, s, 0, pdftest.SecretArea)
	_, err := s.CheckRedaction(t.Context())
	assert.Equal(t, CodeRedact, code(err))
}
