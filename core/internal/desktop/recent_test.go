package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/filelock"
)

const foreignEntry = `  <bookmark href="file:///home/me/notes%20%C3%BC.txt" added="2026-01-02T03:04:05Z" modified="2026-01-02T03:04:05Z" visited="2026-01-02T03:04:05Z" x-extra="keep">
    <title>Notes &amp; more</title>
    <info>
      <metadata owner="http://freedesktop.org">
        <mime:mime-type type="text/plain"/>
        <bookmark:applications>
          <bookmark:application name="gedit" exec="&apos;gedit %u&apos;" modified="2026-01-02T03:04:05Z" count="7"/>
        </bookmark:applications>
      </metadata>
      <metadata owner="https://example.org/other">
        <acme:rating xmlns:acme="https://example.org/ns" stars="5"><!-- kept --></acme:rating>
      </metadata>
    </info>
  </bookmark>
`

const foreignFile = `<?xml version="1.0" encoding="UTF-8"?>
<xbel version="1.0"
      xmlns:bookmark="http://www.freedesktop.org/standards/desktop-bookmarks"
      xmlns:mime="http://www.freedesktop.org/standards/shared-mime-info"
>
` + foreignEntry + `</xbel>`

// Other windows have to be waited for however slow the machine is, and so does a file manager that answers.
func TestMain(m *testing.M) {
	filelock.Patience, showLimit, closeLimit = time.Hour, time.Hour, time.Hour
	os.Exit(m.Run())
}

func sandbox(t *testing.T) (dataHome string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_RUNTIME_DIR", root)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(root, "no-bus"))
	return filepath.Join(root, "data")
}

func newModule(t *testing.T) *Module {
	t.Helper()
	m := New(ipc.NewEventBus())
	t.Cleanup(m.Close)
	return m
}

func writeXbel(t *testing.T, dataHome, content string, mode os.FileMode) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(dataHome, 0o700))
	file := filepath.Join(dataHome, "recently-used.xbel")
	require.NoError(t, os.WriteFile(file, []byte(content), mode))
	require.NoError(t, os.Chmod(file, mode))
	return file
}

func read(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	return string(data)
}

func TestForeignEntrySurvivesAddAndRemove(t *testing.T) {
	dataHome := sandbox(t)
	file := writeXbel(t, dataHome, foreignFile, 0o640)
	m := newModule(t)

	m.RecentAdd("/home/me/book ü.pdf")
	added := read(t, file)
	assert.Contains(t, added, foreignEntry)
	assert.Contains(t, added, `href="file:///home/me/book%20%C3%BC.pdf"`)
	assert.Contains(t, added, `name="dpdf"`)

	require.NoError(t, m.RemoveRecent("/home/me/book ü.pdf"))
	assert.Equal(t, foreignFile, read(t, file))

	info, err := os.Stat(file)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o640), info.Mode().Perm())
}

func TestAddingAKnownFileKeepsWhatOthersWrote(t *testing.T) {
	cases := []struct{ name, applications string }{
		{"other application registered", `<bookmark:applications><bookmark:application name="evince" exec="x" modified="2026-01-02T03:04:05Z" count="2"/></bookmark:applications>`},
		{"self-closing applications", `<bookmark:applications/>`},
		{"no applications", ``},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataHome := sandbox(t)
			entry := `<bookmark href="file:///a.pdf" added="2026-01-02T03:04:05Z" modified="2026-01-02T03:04:05Z"><info><metadata owner="http://freedesktop.org"><unknown keep="1"/>` +
				tc.applications + `</metadata></info></bookmark>`
			file := writeXbel(t, dataHome, `<xbel version="1.0" xmlns:bookmark="http://www.freedesktop.org/standards/desktop-bookmarks">`+entry+`</xbel>`, 0o600)
			m := newModule(t)

			m.RecentAdd("/a.pdf")
			m.RecentAdd("/a.pdf")

			got := read(t, file)
			assert.Equal(t, 1, strings.Count(got, "<bookmark href"))
			assert.Contains(t, got, `<unknown keep="1"/>`)
			assert.Contains(t, got, `added="2026-01-02T03:04:05Z"`)
			assert.NotContains(t, got, `modified="2026-01-02T03:04:05Z"><info>`)
			assert.Equal(t, 1, strings.Count(got, `name="dpdf"`))
			assert.Contains(t, got, `count="2"`)
			if tc.name == "other application registered" {
				assert.Contains(t, got, `name="evince" exec="x" modified="2026-01-02T03:04:05Z" count="2"`)
			}
			items, err := m.Recent()
			require.NoError(t, err)
			require.Len(t, items, 1)
			assert.Equal(t, "/a.pdf", items[0].Path)
		})
	}
}

func TestAddCreatesTheListAndItsNamespaces(t *testing.T) {
	for name, content := range map[string]string{"no file": "", "empty root": `<xbel version="1.0"/>`, "blank file": "\n"} {
		t.Run(name, func(t *testing.T) {
			dataHome := sandbox(t)
			if content != "" {
				writeXbel(t, dataHome, content, 0o600)
			}
			m := newModule(t)

			m.RecentAdd("/x/a.pdf")

			got := read(t, filepath.Join(dataHome, "recently-used.xbel"))
			assert.Contains(t, got, `xmlns:bookmark="http://www.freedesktop.org/standards/desktop-bookmarks"`)
			assert.Contains(t, got, `xmlns:mime="http://www.freedesktop.org/standards/shared-mime-info"`)
			info, err := os.Stat(filepath.Join(dataHome, "recently-used.xbel"))
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
			items, err := m.Recent()
			require.NoError(t, err)
			require.Len(t, items, 1)
			assert.Equal(t, "a.pdf", items[0].Title)
			assert.Equal(t, "/x", items[0].Folder)
			assert.False(t, items[0].Exists)
		})
	}
}

func TestAListThatCanNotBeEditedSafelyIsLeftAlone(t *testing.T) {
	for name, content := range map[string]string{
		"cut off":    `<xbel version="1.0"><bookmark href="file:///a.pdf">`,
		"other root": `<html></html>`,
		"not xml":    `hello`,
	} {
		t.Run(name, func(t *testing.T) {
			dataHome := sandbox(t)
			file := writeXbel(t, dataHome, content, 0o600)
			m := newModule(t)

			m.RecentAdd("/b.pdf")

			assert.Equal(t, content, read(t, file))
			_, err := m.Recent()
			assert.Error(t, err)
			assert.Error(t, m.RemoveRecent("/a.pdf"))
		})
	}
	// Readable, but our prefixes mean something else in it.
	for _, prefix := range []string{"bookmark", "mime"} {
		content := `<xbel version="1.0" xmlns:` + prefix + `="urn:other"></xbel>`
		file := writeXbel(t, sandbox(t), content, 0o600)

		newModule(t).RecentAdd("/a.pdf")

		assert.Equal(t, content, read(t, file), prefix)
	}
}

func TestRecentListsPDFsNewestFirst(t *testing.T) {
	dataHome := sandbox(t)
	existing := filepath.Join(t.TempDir(), "here.pdf")
	require.NoError(t, os.WriteFile(existing, nil, 0o600))
	bookmark := func(href, when, mime, extra string) string {
		return `<bookmark href="` + href + `" added="` + when + `" modified="` + when + `">` + extra +
			`<info><metadata owner="http://freedesktop.org"><mime:mime-type type="` + mime + `"/></metadata></info></bookmark>`
	}
	writeXbel(t, dataHome, `<xbel version="1.0" xmlns:mime="http://www.freedesktop.org/standards/shared-mime-info">`+
		bookmark("file:///old.pdf", "2025-01-01T00:00:00Z", "application/pdf", "<title>Old</title>")+
		bookmark("file://"+existing, "2026-01-01T00:00:00Z", "application/pdf", "")+
		bookmark("file:///photo.png", "2026-02-01T00:00:00Z", "image/png", "")+
		bookmark("https://example.org/a.pdf", "2026-02-01T00:00:00Z", "application/pdf", "")+
		bookmark("file:///d%07ir/a%1B.pdf", "2024-01-01T00:00:00Z", "application/pdf", "")+
		`<bookmark href="file:///secret.pdf" added="2026-03-01T00:00:00Z"><info><metadata owner="http://freedesktop.org"><private/></metadata></info></bookmark>`+
		`</xbel>`, 0o600)

	items, err := newModule(t).Recent()

	require.NoError(t, err)
	require.Len(t, items, 3, "only PDF files of this computer that are not private to another application")
	assert.Equal(t, existing, items[0].Path)
	assert.True(t, items[0].Exists)
	assert.Equal(t, "/old.pdf", items[1].Path)
	assert.Equal(t, "Old", items[1].Title)
	assert.Equal(t, "/d\air/a\x1b.pdf", items[2].Path, "the path keeps its control characters")
	assert.Equal(t, []string{"/dir", "a.pdf"}, []string{items[2].Folder, items[2].Title}, "what is shown loses them")
}

func TestNamesThatLookTheSameAreDifferentFiles(t *testing.T) {
	sandbox(t)
	unreadable, lookalike := "/d/caf\xe9.pdf", "/d/caf\uFFFD.pdf"
	for removed, left := range map[string]string{unreadable: lookalike, lookalike: unreadable} {
		m := newModule(t)
		m.RecentAdd(unreadable)
		m.RecentAdd(lookalike)
		items, err := m.Recent()
		require.NoError(t, err)
		require.Len(t, items, 2)
		assert.ElementsMatch(t, []string{unreadable, lookalike}, []string{items[0].Path, items[1].Path})

		require.NoError(t, m.RemoveRecent(removed))

		items, err = m.Recent()
		require.NoError(t, err)
		require.Len(t, items, 1)
		assert.Equal(t, left, items[0].Path)
	}
}

func TestAnAddressIsNotCutOffAtAFragment(t *testing.T) {
	list := `<xbel version="1.0"><bookmark href="file:///d/a.pdf#b.pdf"/><bookmark href="file:///d/a.pdf?b.pdf"/></xbel>`
	file := writeXbel(t, sandbox(t), list, 0o600)
	m := newModule(t)

	items, err := m.Recent()
	require.NoError(t, err)
	assert.Empty(t, items)
	require.NoError(t, m.RemoveRecent("/d/a.pdf"))
	assert.Equal(t, list, read(t, file))
}

func TestAHostileListParsesQuickly(t *testing.T) {
	// Comments cut one title into very many pieces.
	data := `<xbel version="1.0"><bookmark href="file:///a.pdf"><title>` + strings.Repeat("x<!---->", 400_000) + `</title></bookmark></xbel>`
	writeXbel(t, sandbox(t), data, 0o600)
	m := newModule(t)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	items, err := m.Recent()

	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	// Copying the title once per piece would take tens of gigabytes.
	allocated := (after.TotalAlloc - before.TotalAlloc) >> 20
	t.Logf("%d MB allocated", allocated)
	assert.Less(t, allocated, uint64(1000), "megabytes")
	require.Len(t, items, 1)
	assert.Len(t, items[0].Title, 400_000)
}

func TestRelativePathsAreNotRemembered(t *testing.T) {
	dataHome := sandbox(t)
	m := newModule(t)

	m.RecentAdd("a.pdf")
	m.SetPosition("a.pdf", Position{Zoom: 1})
	assert.False(t, m.SetPagePosition("d1", "p1", 1, 1, ""), "nobody says yet which file a page is in")

	assert.NoFileExists(t, filepath.Join(dataHome, "recently-used.xbel"))
	_, ok := m.Position("a.pdf")
	assert.False(t, ok)
}

func TestFilesOpenedInSeveralWindowsAtOnceAreAllListed(t *testing.T) {
	sandbox(t)
	var all sync.WaitGroup
	for i := range 20 {
		window := newModule(t)
		all.Go(func() { window.RecentAdd(fmt.Sprintf("/%d.pdf", i)) })
	}
	all.Wait()
	items, err := newModule(t).Recent()
	require.NoError(t, err)
	assert.Len(t, items, 20)
}
