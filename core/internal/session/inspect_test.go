package session

import (
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/engine"
)

// A picture that is refused for its size says that it is the pixels, not the file.
func TestAPictureWithTooManyPixelsSaysSo(t *testing.T) {
	header := []byte("IHDR")
	header = binary.BigEndian.AppendUint32(header, 12000)
	header = binary.BigEndian.AppendUint32(header, 9000)
	header = append(header, 8, 2, 0, 0, 0)
	data := binary.BigEndian.AppendUint32([]byte("\x89PNG\r\n\x1a\n"), uint32(len(header)-4))
	data = binary.BigEndian.AppendUint32(append(data, header...), crc32.ChecksumIEEE(header))
	path := filepath.Join(t.TempDir(), "large.png")
	require.NoError(t, os.WriteFile(path, data, 0o600))

	_, err := saveStore(t).Inspect(t.Context(), path, "")

	var refused *Error
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, []string{engine.CodeTooLarge, ReasonPixels}, []string{refused.Code(), refused.Reason})
}
