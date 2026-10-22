package dag

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var insertArity = regexp.MustCompile(`(?:^|: )(\d+ values for \d+ columns)(?: \(\d+\))?$`)

// Keep host-owned causes and numeric database diagnostics; never log request
// bodies, bound SQL values, or arbitrary downstream error messages.
func diagnosticCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return string(typed.Code)
	}
	if errors.Is(err, context.Canceled) {
		return "context_cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline_exceeded"
	}
	var db interface{ Code() int }
	if errors.As(err, &db) {
		if m := insertArity.FindStringSubmatch(err.Error()); m != nil {
			return "sqlite_insert_arity: " + m[1]
		}
		return fmt.Sprintf("sqlite_code_%d", db.Code())
	}
	return "internal_failure"
}
