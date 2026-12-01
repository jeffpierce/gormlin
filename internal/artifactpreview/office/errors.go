package office

import (
	"errors"
	"fmt"
)

type Error struct {
	Code  string
	Cause error
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("%s: %v", e.Code, e.Cause)
}
func (e *Error) Unwrap() error { return e.Cause }

func previewError(code string, err error) error {
	if err == nil {
		err = errors.New("unspecified preview failure")
	}
	return &Error{Code: code, Cause: err}
}

const (
	ErrInvalidInput   = "ERR-PREVIEW-INVALID-INPUT"
	ErrArchiveLimit   = "ERR-PREVIEW-ARCHIVE-LIMIT"
	ErrArchiveInvalid = "ERR-PREVIEW-ARCHIVE-INVALID"
	ErrXMLInvalid     = "ERR-PREVIEW-XML-INVALID"
	ErrUnsupported    = "ERR-PREVIEW-UNSUPPORTED"
	ErrDeadline       = "ERR-PREVIEW-DEADLINE"
	ErrOutputLimit    = "ERR-PREVIEW-OUTPUT-LIMIT"
)
