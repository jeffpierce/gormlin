package palacebackup

// errors.go — the service-error mapping, split out of family.go at a function
// boundary for CLAUDE.md's 300-line bound. W-native; no quarry provenance.

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// serviceError preserves the backup leaf's OWN typed code and cause. The
// contract's four codes reach the caller as themselves: ERR-PROTOCOL-UNQUALIFIED
// for an invalid request, bad path or unnamed database; ERR-ROUTE-UNAVAILABLE with
// causes backup_artifact_unreadable, backup_artifact_undecodable,
// backup_identity_mismatch, backup_target_unusable, backup_bound_exceeded and
// backup_decode_inconsistent; ERR-GENERATION-STALE for an expected_generation
// mismatch or backup_generation_moved; and ERR-COMMIT-CONFLICT for a conflicting
// command key, an existing set directory or a persistence failure. This leaf
// classifies nothing it did not decide, so a caller can tell a conflicting replay
// from an undecodable artifact without parsing a message.
func serviceError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: seam.CodeCancelled, Message: "Palace backup operation was cancelled", Cause: err}
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code != "" {
		return &Error{Code: typed.Code, Message: serviceMessage(typed.Message), Cause: err}
	}
	var typedPtr *seam.TypedError
	if errors.As(err, &typedPtr) && typedPtr != nil && typedPtr.Code != "" {
		return &Error{Code: typedPtr.Code, Message: serviceMessage(typedPtr.Message), Cause: err}
	}
	return &Error{Code: seam.CodeRouteUnavailable, Message: "Palace backup operation failed", Cause: err}
}

func serviceMessage(message string) string {
	if message == "" {
		return "Palace backup operation failed"
	}
	return message
}
