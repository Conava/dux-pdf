package session

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
	"github.com/Conava/dux-pdf/core/internal/recovery"
)

func keepingStore(t *testing.T, root string) *Store {
	t.Helper()
	st := saveStore(t)
	st.Recovery = recovery.Open(root)
	st.Unkept = func(err error) { t.Errorf("not kept: %v", err) }
	return st
}

// leftBy ends the store and claims the only document it left behind. On a slow machine Shutdown gives up on a folder
// that isn't there yet, and a journal goes on after it.
func leftBy(t *testing.T, st, next *Store, root string) *recovery.Folder {
	t.Helper()
	await.Until(t, func() bool {
		folders, err := filepath.Glob(filepath.Join(root, "[^.]*"))
		return err == nil && len(folders) > 0
	}, "the folder of the changes")
	st.Shutdown()
	var folders []*recovery.Folder
	await.Until(t, func() bool {
		folders = next.Recovery.Claim(10)
		return len(folders) > 0
	}, "the folder to be free")
	require.Len(t, folders, 1)
	return folders[0]
}

// cameBack ends the store and opens the only document it left behind in another one.
func cameBack(t *testing.T, st *Store, root string) (s *Session, draftLost bool) {
	t.Helper()
	next := keepingStore(t, root)
	s, draftLost, err := next.Recover(t.Context(), leftBy(t, st, next, root), nil, true)
	require.NoError(t, err)
	return s, draftLost
}

func TestTheUsersAnswerAboutASignatureComesBack(t *testing.T) {
	t.Run("agreed", func(t *testing.T) {
		root := t.TempDir()
		st := keepingStore(t, root)
		s := openEditing(t, st, signedFile(t), "")
		require.Equal(t, CodeSigned, code(tryEdit(t.Context(), s, rotateFirst, false)))
		require.NoError(t, tryEdit(t.Context(), s, rotateFirst, true))
		s, _ = cameBack(t, st, root)
		assert.NoError(t, tryEdit(t.Context(), s, rotateFirst, false))
		save(t, s, SaveOptions{})
		assert.False(t, isSigned(t, s))
		edit(t, s, `{"type":"meta.set","title":"after the save"}`)
		next, _ := cameBack(t, s.store, root)
		assert.False(t, isSigned(t, next), "the file was written without it")
		assert.NoError(t, tryEdit(t.Context(), next, rotateFirst, false))
	})
	t.Run("not asked", func(t *testing.T) {
		root := t.TempDir()
		st := keepingStore(t, root)
		s := openEditing(t, st, signedFile(t), "")
		edit(t, s, `{"type":"meta.set","title":"allowed"}`)
		page := s.Snapshot().State.Pages[0].ID
		require.NoError(t, s.Draft(s.Snapshot().Rev, []jsontext.Value{jsontext.Value(`{"type":"pages.rotate","pages":["` + page + `"],"by":90}`)}))
		s, draftLost := cameBack(t, st, root)
		assert.True(t, draftLost, "an unfinished change must not break the signature")
		assert.Equal(t, 2, s.Snapshot().Rev)
		assert.Equal(t, CodeSigned, code(tryEdit(t.Context(), s, rotateFirst, false)))
	})
}

// The history holds 200 steps, so the state at the beginning of the log is one that undo doesn't reach any more.
func TestALongHistoryComesBackWithTheSourcesItStillNeeds(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openEditing(t, st, pdftest.Text(1), "")
	other := filepath.Join(t.TempDir(), "other.pdf")
	require.NoError(t, os.WriteFile(other, pdftest.Image(), 0o600))
	insert := `{"type":"pages.insert","after":null,"from":{"kind":"file","path":"` + other + `"}}`
	edit(t, s, insert)
	edit(t, s, `{"type":"pages.delete","pages":["`+s.Snapshot().State.Pages[0].ID+`"]}`)
	for range 210 {
		edit(t, s, rotateFirst)
	}
	edit(t, s, insert)
	before := s.Snapshot()
	history := s.history
	require.Nil(t, s.Source("s2"), "forgotten")

	s, _ = cameBack(t, st, root)
	assert.Equal(t, before, s.Snapshot())
	assert.Equal(t, history, s.history)
	assert.Nil(t, s.Source("s2"))
	edit(t, s, insert)
	assert.NotNil(t, s.Source("s4"), "a number that was never used")
}

func TestTheAppDoesNotEndBetweenAWriteAndTheEntryAboutIt(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openEditing(t, st, pdftest.Text(1), "")
	edit(t, s, rotateFirst)
	// Syncing the folder is the last step of the write. After it the save waits for mu.
	written := make(chan struct{})
	var once sync.Once
	hookSync(t, func(_ string, folder bool) error {
		if folder {
			once.Do(func() { s.mu.Lock(); close(written) })
		}
		return nil
	})
	saved, ended := make(chan error, 1), make(chan struct{})
	go func() { _, err := s.Save(t.Context(), SaveOptions{}); saved <- err }()
	<-written
	go func() { defer close(ended); st.Shutdown() }()
	await.Until(t, func() bool {
		select {
		case <-ended:
			return true
		default:
			return goroutine("(*Store).Shutdown(")
		}
	}, "the shutdown to wait or to end")
	assert.True(t, goroutine("(*Store).Shutdown(", "sync.(*WaitGroup).Wait"), "the app has ended, or doesn't wait for the save")
	s.mu.Unlock()
	require.NoError(t, <-saved)
	<-ended
	require.Empty(t, keepingStore(t, root).Recovery.Claim(1))

	_, err := s.Save(t.Context(), SaveOptions{Path: filepath.Join(t.TempDir(), "late.pdf")})
	require.ErrorIs(t, err, context.Canceled, "nothing would wait for it")
}

func TestARecoveryThatIsStoppedCanBeRepeated(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openEditing(t, st, pdftest.Text(2), "")
	edit(t, s, rotateFirst)
	before := s.Snapshot()
	next := keepingStore(t, root)
	folder := leftBy(t, st, next, root)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err := next.Recover(ctx, folder, nil, true)
	require.Error(t, err)
	assert.Empty(t, next.all())
	s, _, err = next.Recover(t.Context(), folder, nil, true)
	require.NoError(t, err)
	assert.Equal(t, before, s.Snapshot())
}

// Otherwise a slow computer would lose the document for good.
func TestChangesThatTakeTooLongAreNotDamaged(t *testing.T) {
	st := keepingStore(t, t.TempDir())
	s := openEditing(t, st, pdftest.Text(1), "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	content := recovery.Content{
		Start:   recovery.Start{Pages: []string{"p1"}},
		Entries: []recovery.Entry{{Record: doc.Record{Action: doc.ActionApply, Op: &doc.PagesRotate{Pages: []string{"p1"}, By: 90}}}},
	}
	err := s.replay(ctx, content, false)
	require.ErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, recovery.ErrDamaged)
}

func TestAFileIsTheSameOnADeviceWithAnotherNumber(t *testing.T) {
	for now, same := range map[string]bool{
		"66:12:3000:170": true,
		"67:12:3000:170": true,
		"66:13:3000:170": false,
		"66:12:3001:170": false,
		"66:12:3000:171": false,
		"":               false,
	} {
		assert.Equal(t, same, sameFile("66:12:3000:170", now), now)
	}
	assert.False(t, sameFile("", ""))
}

// The owner's password lifts the restrictions, so without it none of the changes would be allowed.
func TestAFileOpenedWithTheOwnersPasswordNeedsItAgain(t *testing.T) {
	root := t.TempDir()
	st := keepingStore(t, root)
	s := openEditing(t, st, pdftest.Locked(), "owner")
	if s.info.Restricted() {
		t.Skip("the engine doesn't take the owner's password")
	}
	edit(t, s, rotateFirst)
	before := s.Snapshot()
	next := keepingStore(t, root)
	folder := leftBy(t, st, next, root)
	assert.True(t, folder.Locked)
	_, _, err := next.Recover(t.Context(), folder, []string{"guess"}, true)
	assert.Equal(t, engine.CodePassword, code(err))
	s, _, err = next.Recover(t.Context(), folder, []string{"owner"}, true)
	require.NoError(t, err)
	assert.Equal(t, before, s.Snapshot())
}

func TestChangesThatDoNotFitAreDamagedAndQuoteNothing(t *testing.T) {
	page := []doc.InsertedPage{{ID: "p7", SourcePage: doc.SourcePage{Index: 5, Box: doc.A4}}}
	for name, test := range map[string]struct {
		pages  []string
		op     doc.Operation
		source []byte
	}{
		"other pages than the file has": {pages: []string{"p1"}},
		"a page nobody has":             {op: &doc.PagesDelete{Pages: []string{"p123456"}}},
		"a file that is missing":        {op: &doc.PagesInsert{Source: "s2", Pages: page}},
		"a file with too few pages":     {op: &doc.PagesInsert{Source: "s2", Pages: page}, source: pdftest.Text(5)},
		"a file that isn't a PDF":       {op: &doc.PagesInsert{Source: "s2", Pages: page}, source: []byte("text")},
	} {
		t.Run(name, func(t *testing.T) {
			// The key for a password is slow to make on purpose, so one of them has to do.
			data, password := pdftest.Text(3), ""
			if name == "a page nobody has" {
				data, password = pdftest.Password(), pdftest.UserPassword
			}
			root := t.TempDir()
			st := keepingStore(t, root)
			start := recovery.Start{Path: "/nowhere/a.pdf", Identity: "1:2:3:4", Pages: []string{"p1", "p2", "p3"}}
			if test.pages != nil {
				start.Pages = test.pages
			}
			// With this clock Close waits as long as it takes, also on a slow machine.
			synctest.Test(t, func(*testing.T) {
				journal := recovery.Open(root).Begin(start, recovery.Source{Reader: bytes.NewReader(data), Size: int64(len(data))}, password, st.Unkept)
				journal.Clean(false)
				if test.op != nil {
					var source *recovery.Source
					if test.source != nil {
						source = &recovery.Source{Reader: bytes.NewReader(test.source), Size: int64(len(test.source))}
					}
					journal.Append(recovery.Entry{Record: doc.Record{Action: doc.ActionApply, Op: test.op}}, source)
				}
				journal.Close()
			})
			_, _, err := st.Recover(t.Context(), st.Recovery.Claim(1)[0], []string{password}, true)
			require.Error(t, err)
			if name != "a file that isn't a PDF" {
				assert.ErrorIs(t, err, recovery.ErrDamaged)
			}
			assert.NotContains(t, err.Error(), "p123456")
			assert.Empty(t, st.all())
		})
	}
}

// filesIn has the content of every file below root.
func filesIn(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files[path] = string(contents(t, path))
		}
		return err
	}))
	return files
}

func TestADocumentWhoseNameIsNoTextComesBackAtExactlyThatPath(t *testing.T) {
	for name, moves := range map[string]bool{"as opened": false, "saved elsewhere": true} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			folder := filepath.Join(base, "b\xff #")
			for _, dir := range []string{folder, filepath.Join(base, "b\ufffd #"), filepath.Join(base, "b%FF #")} {
				require.NoError(t, os.Mkdir(dir, 0o700))
				for i, file := range []string{
					"caf\xe9.pdf", "caf\xe8.pdf", "caf\ufffd.pdf", "caf%E9.pdf", "caf%25E9.pdf",
					"b\xff.pdf", "b\ufffd.pdf", "b%FF.pdf", "neu\xfb.pdf", "neu\ufffd.pdf", "neu%FC.pdf",
				} {
					require.NoError(t, os.WriteFile(filepath.Join(dir, file), pdftest.Text(i+2), 0o600))
				}
			}
			root := t.TempDir()
			st := keepingStore(t, root)
			path := filepath.Join(folder, "caf\xe9.pdf")
			s, _, err := st.Open(t.Context(), path, "")
			require.NoError(t, err)
			require.NoError(t, s.SetMode(Edit))
			edit(t, s, `{"type":"pages.insert","after":"P1","from":{"kind":"file","path":"`+pathname.Text(filepath.Join(folder, "b\xff.pdf"))+`"}}`)
			require.Len(t, s.Snapshot().State.Pages, 2+7)
			if moves {
				path = filepath.Join(folder, "neu\xfc.pdf")
				require.Equal(t, path, save(t, s, SaveOptions{Path: path}).Path)
			}
			edit(t, s, rotateFirst)
			before, shown, files := s.Snapshot(), s.Document(), filesIn(t, base)
			assert.Equal(t, path, before.Path)
			assert.Equal(t, pathname.Address(path), shown["path"])
			facts, err := s.Properties(t.Context())
			require.NoError(t, err)
			assert.Equal(t, pathname.Address(path), facts["file"].(map[string]any)["path"])

			next := keepingStore(t, root)
			left := leftBy(t, st, next, root)
			assert.Equal(t, path, left.Path)
			s, _, err = next.Recover(t.Context(), left, nil, true)
			require.NoError(t, err)
			assert.Equal(t, before, s.Snapshot())
			assert.Equal(t, shown["path"], s.Document()["path"])
			assert.Equal(t, path, save(t, s, SaveOptions{}).Path)
			now := filesIn(t, base)
			assert.NotEqual(t, files[path], now[path])
			delete(files, path)
			delete(now, path)
			assert.Equal(t, files, now, "no other file")
		})
	}
}
