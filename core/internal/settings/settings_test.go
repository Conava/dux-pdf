package settings

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/filelock"
	"github.com/Conava/dux-pdf/core/internal/pdftest/await"
)

// Stores that write at the same moment have to wait for each other however slow the machine is.
func TestMain(m *testing.M) {
	filelock.Patience = time.Hour
	os.Exit(m.Run())
}

func sandbox(t *testing.T, content string) string {
	t.Helper()
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	path := filepath.Join(config, "dpdf", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	if content != "" {
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return path
}

func author(name string) map[string]any { return map[string]any{"author": name} }

func openIn(where string) map[string]any { return map[string]any{"openIn": where} }

func TestTheNameFollowsTheAccountUntilOneIsSet(t *testing.T) {
	path := sandbox(t, `{"future":{"a":[1,2]}}`)
	reopened := func(account string) *Store { return &Store{AuthorDefault: account} }

	s := reopened("Ada Lovelace")
	assert.Equal(t, "Ada Lovelace", s.Author())
	require.NoError(t, s.Set(author(" A.\x00 L.\n "+strings.Repeat("ä", 300))))
	assert.Equal(t, "A. L. "+strings.Repeat("ä", 194), reopened("Ada Lovelace").Author())
	require.NoError(t, s.Set(author("")))
	assert.Equal(t, "", reopened("Ada Lovelace").Author(), "no name is a choice")
	require.NoError(t, s.Set(author("Ada Lovelace")))
	assert.Equal(t, "Ada King", reopened("Ada King").Author())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, `{"future":{"a":[1,2]}}`, string(data))
}

func TestAFileThatCantBeReadIsLeftAlone(t *testing.T) {
	for name, content := range map[string]string{
		"damaged":   `{"author":"Ada`,
		"no object": `["author"]`,
		"too large": `{"author":"Ada","future":"` + strings.Repeat("x", maxFile) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := sandbox(t, content)
			s := &Store{AuthorDefault: "Account"}
			assert.Equal(t, "Account", s.Author())
			assert.Equal(t, Tab, s.OpenIn())
			assert.Error(t, s.Set(author("New")))
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.True(t, content == string(data), "the file changed")
		})
	}
}

func TestAPipeInPlaceOfTheFileDoesntHang(t *testing.T) {
	path := sandbox(t, "")
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	// Being opened for writing ends a read that waits for it.
	t.Cleanup(func() {
		pipe, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
		require.NoError(t, err)
		pipe.Close()
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		s := &Store{AuthorDefault: "Account"}
		assert.Equal(t, "Account", s.Author())
		assert.Error(t, s.Set(author("New")))
	}()
	await.Next(t, done, "reading to give up")
}

// A palette missing here could be chosen in the window and not be stored.
func TestEveryPaletteOfTheSharedPresetsCanBeStored(t *testing.T) {
	source, err := os.ReadFile("../../../dux-qml-common/DCommon/Common/StockTheme.js")
	require.NoError(t, err)
	list := regexp.MustCompile(`PRESET_ORDER = (\[.*\]);`).FindSubmatch(source)
	require.NotNil(t, list)
	var presets []string
	require.NoError(t, json.Unmarshal(list[1], &presets))
	path := sandbox(t, "")
	for _, preset := range presets {
		s := &Store{}
		require.NoError(t, s.Set(map[string]any{"preset": preset}))
		assert.Equal(t, preset, s.All()["preset"], path)
	}
}

func TestWindowsDontUndoEachOthersSettings(t *testing.T) {
	path := sandbox(t, "")
	one, two := &Store{}, &Store{}
	assert.Equal(t, []string{"", Tab}, []string{one.Author(), one.OpenIn()})
	require.NoError(t, two.Set(openIn(Window)))
	require.NoError(t, one.Set(author("Ada")))
	assert.Equal(t, []string{"Ada", Window}, []string{one.Author(), one.OpenIn()})
	assert.Equal(t, []string{"Ada", Window}, []string{two.Author(), two.OpenIn()})

	require.NoError(t, two.Set(openIn(Tab)))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, `{"author":"Ada"}`, string(data), "the default isn't stored")
	assert.Error(t, one.Set(openIn("elsewhere")))
	assert.Equal(t, Tab, one.OpenIn())
}

func TestTheFitChosenLastIsKept(t *testing.T) {
	path := sandbox(t, "")
	assert.Equal(t, "page", (&Store{}).All()["fit"])
	require.NoError(t, (&Store{}).Set(map[string]any{"fit": "width"}))
	assert.Equal(t, "width", (&Store{}).All()["fit"])
	assert.Error(t, (&Store{}).Set(map[string]any{"fit": "none"}), "a percentage is not a fit")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, `{"fit":"width"}`, string(data))
}

func TestSettingsStoredAtTheSameMomentAllArrive(t *testing.T) {
	sandbox(t, "")
	reader := &Store{}
	for i := range 50 {
		name := fmt.Sprint("Ada ", i)
		where := []string{Tab, Window}[i%2]
		var both sync.WaitGroup
		for _, change := range []map[string]any{author(name), openIn(where)} {
			both.Go(func() { assert.NoError(t, (&Store{}).Set(change)) })
			both.Go(func() { reader.All() })
		}
		both.Wait()
		s := &Store{}
		require.Equal(t, []string{name, where}, []string{s.Author(), s.OpenIn()})
	}
}
