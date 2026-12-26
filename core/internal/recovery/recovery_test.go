package recovery

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

const (
	secretText = "typed by the user"
	secretFile = "letter-to-the-bank.pdf"
	secretPDF  = "%PDF-1.7 what is in the inserted file"
	basePDF    = "%PDF-1.7 the file that was opened"
)

func inMemory(data string) Source {
	return Source{Reader: strings.NewReader(data), Size: int64(len(data))}
}

func sumOf(data []byte) Sum {
	hash := sha256.Sum256(data)
	return Sum{Size: int64(len(data)), SHA256: hex.EncodeToString(hash[:])}
}

func testStart() Start {
	return Start{Path: "/home/me/a.pdf", Identity: "1:2:3:4", Pages: []string{"p7", "p8"}, Meta: doc.Meta{Title: "Old title"}}
}

func title(text string) Entry {
	return Entry{Record: doc.Record{Action: doc.ActionApply, Op: &doc.MetaSet{Title: &text}}}
}

func insertion(source, page string) Entry {
	return Entry{Record: doc.Record{Action: doc.ActionApply, Op: &doc.PagesInsert{
		After: "p7", Source: source, Origin: doc.Origin{Kind: doc.KindFile, Path: "/home/me/" + secretFile, SHA256: "ab"},
		Pages: []doc.InsertedPage{{ID: page, SourcePage: doc.SourcePage{Box: doc.A4}}},
	}}}
}

func undo() Entry { return Entry{Record: doc.Record{Action: doc.ActionUndo}} }

func unexpected(t *testing.T) func(error) {
	return func(err error) { t.Errorf("failed: %v", err) }
}

func claimOne(t *testing.T, root string) *Folder {
	t.Helper()
	claimed := Open(root).Claim(50)
	require.Len(t, claimed, 1)
	t.Cleanup(claimed[0].Release)
	return claimed[0]
}

func goOn(t *testing.T, folder *Folder, password string) *Journal {
	t.Helper()
	j, err := folder.Continue(password, unexpected(t))
	require.NoError(t, err)
	return j
}

func bytesOf(t *testing.T, src Source) []byte {
	t.Helper()
	data, err := io.ReadAll(io.NewSectionReader(src.Reader, 0, src.Size))
	require.NoError(t, err)
	if c, ok := src.Reader.(io.Closer); ok {
		c.Close()
	}
	return data
}

func TestChangesComeBackAfterTheProcessEnded(t *testing.T) {
	for name, password := range map[string]string{"without a password": "", "with a password": "correct horse"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				root := filepath.Join(t.TempDir(), "state", "recovery")
				dir := Open(root)
				require.NoDirExists(t, root)

				start := testStart()
				saved := Entry{
					Record: doc.Record{Action: doc.ActionSaved, Rev: 2},
					Saved:  &Saved{Path: "/home/me/b.pdf", Identity: "5:6:7:8", Unsigned: true},
				}
				agreed := title(secretText)
				agreed.Agreed = true
				inserted := insertion("s2", "p9")
				source := inMemory(secretPDF)

				first := dir.Begin(start, inMemory(basePDF), password, unexpected(t))
				first.Append(agreed, nil)
				first.Append(inserted, &source)
				first.Append(saved, nil)
				first.Draft(3, []jsontext.Value{jsontext.Value(`{"type":"meta.set","title":"` + secretText + `"}`)})
				require.Empty(t, dir.Claim(50), "the document is still open")
				first.Close()
				first.Append(undo(), nil) // a late one changes nothing

				start.Source = sumOf([]byte(basePDF))
				sum := sumOf([]byte(secretPDF))
				inserted.Source = &sum
				want := Content{
					Start:   start,
					Entries: []Entry{agreed, inserted, saved},
					Draft:   &Draft{Rev: 3, Ops: []jsontext.Value{jsontext.Value(`{"type":"meta.set","title":"` + secretText + `"}`)}},
				}
				folder := claimOne(t, root)
				require.Equal(t, "/home/me/b.pdf", folder.Path, "where it was saved last")
				require.Equal(t, password != "", folder.Locked)
				if password != "" {
					for _, wrong := range []string{"", "wrong"} {
						_, err := folder.Read(wrong)
						require.ErrorIs(t, err, ErrPassword)
					}
					requireSecret(t, root, password)
				}
				got, err := folder.Read(password)
				require.NoError(t, err)
				require.Equal(t, want, got)
				for id, data := range map[string]string{"s1": basePDF, "s2": secretPDF} {
					src, err := folder.Source(id)
					require.NoError(t, err)
					require.Equal(t, data, string(bytesOf(t, src)))
				}

				second := goOn(t, folder, password)
				second.Append(undo(), nil)
				second.Draft(0, nil)
				second.Append(insertion("s3", "p10"), &source)
				again := Entry{Record: doc.Record{Action: doc.ActionSaved, Rev: 1}, Saved: &Saved{Path: "/home/me/c.pdf"}}
				second.Append(again, nil)
				second.Close()

				third := insertion("s3", "p10")
				third.Source = &sum
				want.Entries, want.Draft = append(want.Entries, undo(), third, again), nil
				folder = claimOne(t, root)
				require.Equal(t, "/home/me/c.pdf", folder.Path)
				got, err = folder.Read(password)
				require.NoError(t, err)
				require.Equal(t, want, got)
				requirePrivate(t, root)
			})
		})
	}
}

func requireSecret(t *testing.T, root, password string) {
	t.Helper()
	secrets := []string{secretText, secretFile, "what is in the inserted file", "Old title", password}
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		for _, secret := range secrets {
			require.False(t, bytes.Contains(data, []byte(secret)), "%q is readable in %s", secret, entry.Name())
			require.NotContains(t, path, secret)
		}
		return err
	}))
}

func requirePrivate(t *testing.T, root string) {
	t.Helper()
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		want := fs.FileMode(0o600)
		if entry.IsDir() {
			want = 0o700
		}
		require.Equal(t, want, info.Mode().Perm(), path)
		return err
	}))
}
