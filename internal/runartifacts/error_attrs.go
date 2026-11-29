package runartifacts

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// errorAttrs names a failure well enough to diagnose it from the log: the Go type, the error's own text, for a typed
// error its code and the source and type of its cause, and for an object-store failure its operation and code.
// Before 2026-11-29 it logged only the Go type for anything but a seam.TypedError, so 'run transcript evidence
// unavailable' said '*objects.Error' and nothing else: the cause (a transcript over objects.MaxSize) was dropped.
func errorAttrs(err error) []any {
	if err == nil {
		return nil
	}
	attrs := []any{"error_type", fmt.Sprintf("%T", err), "error", err.Error()}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		attrs = append(attrs, "code", typed.Code, "cause_source", typed.UnderlyingCause.Source, "cause_type", typed.UnderlyingCause.Type)
	}
	var stored *objects.Error
	if errors.As(err, &stored) {
		attrs = append(attrs, "objects_op", stored.Op, "objects_code", stored.Code)
	}
	return attrs
}

// transcriptTooLarge reports whether err is the object store refusing a transcript copy over objects.MaxSize. Like
// a deleted conversation, it cannot change by trying again: the same transcript is refused at every start.
func transcriptTooLarge(err error) bool {
	var stored *objects.Error
	return errors.As(err, &stored) && stored.Code == objects.CodeTooLarge
}

// isArtifactCause reports whether err is this package's typed error with cause.
func isArtifactCause(err error, cause string) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Source == "internal/runartifacts" && typed.UnderlyingCause.Type == cause
}
