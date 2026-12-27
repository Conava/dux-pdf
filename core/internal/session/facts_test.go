package session

import (
	"path/filepath"
	"testing"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/desktop"
	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func TestTheStartPageShowsTheShapeOfThePageAsSaved(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(root, "no-bus"))
	st := saveStore(t)
	st.Desktop = desktop.New(ipc.NewEventBus())
	t.Cleanup(st.Desktop.Close)
	s := openEditing(t, st, pdftest.Mixed(), "")
	shape := func() float64 {
		st.running.Wait()
		items, err := st.Desktop.Recent()
		require.NoError(t, err)
		require.Len(t, items, 1)
		return items[0].Shape
	}
	assert.InDelta(t, 595.0/842, shape(), 0.001)

	edit(t, s, rotateFirst)
	save(t, s, SaveOptions{})
	assert.InDelta(t, 842.0/595, shape(), 0.001, "turned and saved")

	edit(t, s, rotateFirst)
	st.noteFile(s)
	assert.InDelta(t, 842.0/595, shape(), 0.001, "the file still has the saved page")
}
