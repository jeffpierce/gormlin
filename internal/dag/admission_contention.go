package dag

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A temporary owner/storage conflict or unconfirmed write must reach the
// caller unchanged. In particular it is not a durable task refusal and may
// require checking what was saved before retrying.
func admissionNeedsReconciliation(err error) bool {
	if err == nil {
		return false
	}
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, jobfiles.ErrFinalizationBusy, jobfiles.ErrFinalizationChanged, jobfiles.ErrStoreBusy} {
		if errors.Is(err, cause) {
			return true
		}
	}
	return priorRunWriteUnconfirmed(err) || hasDAGContention(err, 0) || childCaptureInProgress(err)
}

func childCaptureInProgress(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeRouteUnavailable && typed.Retryability == seam.RetrySafeAfterBackoff &&
		typed.UnderlyingCause.Type == "child_capture_in_progress"
}

func hasDAGContention(err error, depth int) bool {
	if err == nil {
		return false
	}
	if depth >= 64 {
		return true
	} // Excessively deep/cyclic errors cannot prove safety.
	var cause seam.UnderlyingCause
	switch typed := err.(type) {
	case seam.TypedError:
		cause = typed.UnderlyingCause
	case *seam.TypedError:
		if typed != nil {
			cause = typed.UnderlyingCause
		}
	}
	if cause.Source == "internal/dag" {
		switch cause.Type {
		case "admission_busy", "admission_action_capacity", "admission_closing", "run_owner_busy", "worktree_offer_busy":
			return true
		}
	}
	if many, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range many.Unwrap() {
			if hasDAGContention(child, depth+1) {
				return true
			}
		}
		return false
	}
	if one, ok := err.(interface{ Unwrap() error }); ok {
		return hasDAGContention(one.Unwrap(), depth+1)
	}
	return false
}

// IsDAGContention reports whether an error tree contains one of the DAG
// admission/ownership contention causes. Consumers use this to avoid treating
// self-clearing contention as an operator-actionable failure.
func IsDAGContention(err error) bool {
	return hasDAGContention(err, 0)
}
