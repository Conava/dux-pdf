package engine

import (
	"errors"
	"fmt"
)

// The codes are part of the socket API.
const (
	CodeNotPDF   = "NOTPDF"
	CodeDamaged  = "DAMAGED"
	CodePassword = "PASSWORD"
	CodeTooLarge = "TOOLARGE"
	CodeTooMany  = "TOOMANY"
	CodeTimeout  = "TIMEOUT"
)

type Error struct {
	code string
	err  error
}

func newError(code, format string, args ...any) *Error {
	return &Error{code: code, err: fmt.Errorf(format, args...)}
}

func (e *Error) Error() string { return e.err.Error() }
func (e *Error) Unwrap() error { return e.err }
func (e *Error) Code() string  { return e.code }

func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.code
	}
	return ""
}

var ErrClosed = errors.New("engine is closed")

// It has no code, because it says nothing about the file: the same call may work later.
var ErrNoMemory = errors.New("other pages use the memory PDFium may take")

var errCrashed = errors.New("PDFium crashed while it closed something else")

var ErrTimeout error = errTimeout
