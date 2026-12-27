package doc

import "fmt"

// The codes are part of the socket API.
const (
	CodeInvalid  = "INVALID"
	CodeNotFound = "NOTFOUND"
	CodeLastPage = "LASTPAGE"
	CodeTooMany  = "TOOMANY"
	CodeRedact   = "REDACT" // what was redacted can't be removed for certain
)

type Error struct {
	code    string
	message string
}

func newError(code, format string, args ...any) *Error {
	return &Error{code: code, message: fmt.Sprintf(format, args...)}
}

func (e *Error) Error() string { return e.message }
func (e *Error) Code() string  { return e.code }
