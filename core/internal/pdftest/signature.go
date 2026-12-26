package pdftest

import (
	"bytes"
	"fmt"
)

// Unfitted is a /ByteRange that Fitted fills in.
const Unfitted = "[0 0000000 0000000 0000000]"

// Fitted makes each /ByteRange leave out the /Contents that comes next.
func Fitted(file []byte) []byte {
	file = bytes.Clone(file)
	for {
		at := bytes.Index(file, []byte(Unfitted))
		if at < 0 {
			return file
		}
		from := at + bytes.Index(file[at:], []byte("/Contents")) + len("/Contents")
		to := from + bytes.IndexByte(file[from:], '>') + 1
		copy(file[at:], fmt.Sprintf("[0 %07d %07d %07d]", from, to, len(file)-to))
	}
}
