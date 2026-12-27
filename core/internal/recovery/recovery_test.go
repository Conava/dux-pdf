package recovery

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/jsontext"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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

// The folders of every earlier version look like this, so none of it may change.
const plainAbout = `{"format":1,"path":"/home/me/../caf%E9.pdf","salt":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","locked":false}`

var plainLog = []string{
	`{"path":"/home/me/ä b%41#?.pdf","identity":"1:2:3:4","pages":["p7","p8"],"meta":{"Title":"Old title","Author":"","Subject":"","Keywords":""},"source":{"size":33,"sha256":"019c3c6cd77326565f789533eda473c2ec6d77af83ac592410f5738cb5915e31"}}`,
	`{"record":{"v":1,"action":"apply","type":"pages.insert","op":{"after":"p7","source":"s2","origin":{"kind":"file","path":"/home/me/<caf%E9> & caf` + "\ufffd\u2028" + `\n\"\\.pdf","sha256":"ab"},"pages":[{"id":"p9","index":0,"box":{"width":595.28,"height":841.89}}]}},"source":{"size":37,"sha256":"059840165341b2364bbfd5d0489f44f78e6b894c3c7170f0de5c96ea82695974"}}`,
	`{"record":{"v":1,"action":"apply","type":"pages.insert","op":{"after":"p7","source":"s3","origin":{"kind":"blank"},"pages":[{"id":"p10","index":0,"box":{"width":595.28,"height":841.89}}]}},"source":{"size":37,"sha256":"059840165341b2364bbfd5d0489f44f78e6b894c3c7170f0de5c96ea82695974"}}`,
	`{"record":{"v":1,"action":"saved","rev":2},"saved":{"path":"/home/me/../caf%E9.pdf","identity":"5:6:7:8","unsigned":true}}`,
}

// leftBefore makes a folder out of these bytes.
func leftBefore(t *testing.T, root, about string, log []string) {
	t.Helper()
	folder := filepath.Join(root, "BEFORE")
	require.NoError(t, os.MkdirAll(folder, 0o700))
	k, err := newKey("", make([]byte, saltSize))
	require.NoError(t, err)
	var sealed []byte
	for i, payload := range log {
		sealed = append(sealed, k.seal([]byte(payload), place(logFile, i))...)
	}
	for name, data := range map[string]string{
		lockFile: "", aboutFile: about, logFile: string(sealed), "s1.pdf": basePDF, "s2.pdf": secretPDF, "s3.pdf": secretPDF,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(folder, name), []byte(data), 0o600))
	}
}

func TestPlainPathsAreStoredAsTheyAlwaysWere(t *testing.T) {
	start := testStart()
	start.Path = "/home/me/ä b%41#?.pdf"
	start.Source = sumOf([]byte(basePDF))
	sum := sumOf([]byte(secretPDF))
	inserted, blank := insertion("s2", "p9"), insertion("s3", "p10")
	inserted.Source, blank.Source = &sum, &sum
	inserted.Record.Op.(*doc.PagesInsert).Origin.Path = "/home/me/<caf%E9> & caf\ufffd\u2028\n\"\\.pdf"
	blank.Record.Op.(*doc.PagesInsert).Origin = doc.Origin{Kind: doc.KindBlank}
	saved := Entry{
		Record: doc.Record{Action: doc.ActionSaved, Rev: 2},
		Saved:  &Saved{Path: "/home/me/../caf%E9.pdf", Identity: "5:6:7:8", Unsigned: true},
	}
	want := Content{Start: start, Entries: []Entry{inserted, blank, saved}}

	t.Run("read", func(t *testing.T) {
		root := t.TempDir()
		leftBefore(t, root, plainAbout, plainLog)
		folder := claimOne(t, root)
		require.Equal(t, "/home/me/../caf%E9.pdf", folder.Path)
		got, err := folder.Read("")
		require.NoError(t, err)
		require.Equal(t, want, got)
	})
	t.Run("written", func(t *testing.T) {
		root := t.TempDir()
		source := inMemory(secretPDF)
		synctest.Test(t, func(t *testing.T) {
			j := Open(root).Begin(start, inMemory(basePDF), "", unexpected(t))
			for _, entry := range want.Entries {
				j.Append(entry, &source)
			}
			j.Close()
		})
		folder := claimOne(t, root)
		k, err := newKey("", folder.about.Salt)
		require.NoError(t, err)
		var log []string
		for i, frame := range framesOf(t, folder.path) {
			payload, _, ok := k.open(frame, place(logFile, i))
			require.True(t, ok)
			// Apart from the version, records are still written as the first one had them.
			log = append(log, strings.Replace(string(payload), `{"record":{"v":3,`, `{"record":{"v":1,`, 1))
		}
		require.Equal(t, plainLog, log)
		about, err := folder.read(aboutFile, maxAbout)
		require.NoError(t, err)
		salt := base64.StdEncoding.EncodeToString(folder.about.Salt)
		require.Equal(t, plainAbout, strings.Replace(string(about), salt, base64.StdEncoding.EncodeToString(make([]byte, saltSize)), 1))
	})
}

func TestAStoredAddressIsTheExactPathOrDamaged(t *testing.T) {
	stored := map[string]struct {
		old string
		get func(folder *Folder, c Content) string
	}{
		"about": {`/home/me/../caf%E9.pdf`, func(folder *Folder, _ Content) string { return folder.Path }},
		"start": {`/home/me/ä b%41#?.pdf`, func(_ *Folder, c Content) string { return string(c.Start.Path) }},
		"insert": {`/home/me/<caf%E9> & caf` + "\ufffd\u2028" + `\n\"\\.pdf`, func(_ *Folder, c Content) string {
			return string(c.Entries[0].Record.Op.(*doc.PagesInsert).Origin.Path)
		}},
		"saved": {`/home/me/../caf%E9.pdf`, func(_ *Folder, c Content) string { return string(c.Entries[2].Saved.Path) }},
	}
	for place, in := range stored {
		for text, want := range map[string]string{
			"file:///b%FF/../caf%E9.pdf": "/b\xff/../caf\xe9.pdf",
			"file:///x/caf%25E9.pdf":     "/x/caf%E9.pdf",
			"file:///a#b":                "",
			"file:///a%00.pdf":           "",
			"file://server/a.pdf":        "",
		} {
			t.Run(place+" "+strings.ReplaceAll(text, "/", "|"), func(t *testing.T) {
				about, log := plainAbout, slices.Clone(plainLog)
				if place == "about" {
					about = strings.Replace(about, in.old, text, 1)
				} else {
					at := map[string]int{"start": 0, "insert": 1, "saved": 3}[place]
					require.Contains(t, log[at], in.old)
					log[at] = strings.Replace(log[at], in.old, text, 1)
				}
				root := t.TempDir()
				leftBefore(t, root, about, log)
				folder := claimOne(t, root)
				got, err := folder.Read("")
				if want == "" {
					require.ErrorIs(t, err, ErrDamaged)
					return
				}
				require.NoError(t, err)
				require.Equal(t, want, in.get(folder, got))
			})
		}
	}
}
