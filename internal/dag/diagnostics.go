package dag

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Keep host-owned causes; never log request bodies or arbitrary downstream
// error messages.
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
	return "internal_failure"
}
