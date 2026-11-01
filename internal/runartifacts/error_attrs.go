package runartifacts

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// errorAttrs names a failure well enough to diagnose it from the log: the Go
// type, and for a typed error its code and the source and type of its cause.
func errorAttrs(err error) []any {
	attrs := []any{"error_type", fmt.Sprintf("%T", err)}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		attrs = append(attrs, "code", typed.Code, "cause_source", typed.UnderlyingCause.Source, "cause_type", typed.UnderlyingCause.Type)
	}
	return attrs
}

// isArtifactCause reports whether err is this package's typed error with cause.
func isArtifactCause(err error, cause string) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Source == "internal/runartifacts" && typed.UnderlyingCause.Type == cause
}
