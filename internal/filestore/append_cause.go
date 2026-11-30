package filestore

import (
	"errors"
	"io/fs"
	"os"
	"strings"
)

// IsAppendRefused reports whether an error means another handle excludes a
// write. Callers can explain that state without guessing from error text.
func IsAppendRefused(err error) bool { return appendRefused(err) }

// AppendCauseSummary returns a short cause without exposing a file path.
func AppendCauseSummary(err error) string {
	if IsAppendRefused(err) {
		return "in use by another program"
	}
	if errors.Is(err, fs.ErrPermission) {
		return "access denied"
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "file not found"
	}
	for err != nil {
		if pathErr, ok := err.(*os.PathError); ok {
			err = pathErr.Err
			continue
		}
		if cause := errors.Unwrap(err); cause != nil {
			err = cause
			continue
		}
		cause := strings.ToLower(err.Error())
		if strings.Contains(cause, "access denied") || strings.Contains(cause, "access is denied") || strings.Contains(cause, "permission denied") {
			return "access denied"
		}
		if strings.Contains(cause, "file not found") || strings.Contains(cause, "no such file") {
			return "file not found"
		}
		return "I/O error"
	}
	return "I/O error"
}
