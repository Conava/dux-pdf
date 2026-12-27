package redact

import (
	"context"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A small file can have a font whose glyph is made of one huge glyph again and again.
func TestAGlyphThatIsUsedOftenIsReadOnce(t *testing.T) {
	const size, times = 1 << 20, 5000
	be := func(values ...int) (out []byte) {
		for _, v := range values {
			out = binary.BigEndian.AppendUint16(out, uint16(v))
		}
		return out
	}
	huge := make([]byte, size)
	for i := range huge {
		huge[i] = 1
	}
	made := be(0xffff, 0, 0, 500, 500)
	for i := range times {
		more := 0x20
		if i == times-1 {
			more = 0
		}
		made = append(made, be(2|more, 2, 0)...)
	}
	places := binary.BigEndian.AppendUint32(make([]byte, 8), uint32(len(made)))
	font := &trueType{
		outlines: append(made, huge...), long: true, count: 3, measured: 3, unit: 1000,
		places: binary.BigEndian.AppendUint32(places, uint32(len(made)+size)), metrics: make([]byte, 12), tables: map[string][]byte{},
	}
	r := newRun(t.Context(), Page{})
	font.sum(r, 1, 0)
	worked := maxWork - r.work
	assert.Greater(t, worked, size/hashedAtOnce)
	assert.Less(t, worked, 2*size/hashedAtOnce+3*times)

	stopped, stop := context.WithCancel(t.Context())
	stop()
	font.sums = nil
	r = newRun(stopped, Page{})
	defer func() { require.ErrorIs(t, r.ended(recover(), nil), context.Canceled) }()
	font.sum(r, 2, 0)
	t.Error("the work went on")
}
