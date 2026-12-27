package pdftest

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"encoding/binary"
	"hash/adler32"
)

// Divisible by the lengths of what repeats in the fixtures, so that one piece is like the next.
const deflatePiece = 1<<20 - 4

// Deflate packs data for /FlateDecode. A piece of a large input that equals the one before is not packed again, which
// under the race detector saves most of a minute for some fixtures.
func Deflate(data []byte) []byte {
	var out bytes.Buffer
	if len(data) <= deflatePiece {
		z := zlib.NewWriter(&out)
		_, _ = z.Write(data)
		_ = z.Close()
		return out.Bytes()
	}
	out.Write([]byte{0x78, 0x9c})
	w, _ := flate.NewWriter(&out, flate.DefaultCompression)
	var last, again []byte
	for at := 0; at < len(data); at += deflatePiece {
		piece := data[at:min(at+deflatePiece, len(data))]
		same := bytes.Equal(piece, last)
		last = piece
		// What the writer packed for a piece after an equal one holds for every further one: it points back only
		// into the same bytes. Flush ends it on a whole byte.
		if same && again != nil {
			out.Write(again)
			continue
		}
		from := out.Len()
		_, _ = w.Write(piece)
		_ = w.Flush()
		again = nil
		if same {
			again = bytes.Clone(out.Bytes()[from:])
		}
	}
	_ = w.Close()
	return binary.BigEndian.AppendUint32(out.Bytes(), adler32.Checksum(data))
}
