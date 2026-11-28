package anthropic

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// noteStreamDecodeFailure settles an attempt whose stream did not finish. A
// Stop or shutdown that cancelled the read is a cancellation, not a failure;
// a provider error event is named by its typed failure (failure, when the
// stream produced one); a lost usage record is recorded beside the stream's
// own cause.
func noteStreamDecodeFailure(unit *diag.Unit, ctx context.Context, decodeErr, observeErr error, failure *seam.TypedError) {
	if isExpectedStreamCancellation(ctx, decodeErr) && observeErr == nil {
		unit.SetOutcome(seam.UnitOutcomeCancelled)
		return
	}
	var cause seam.Cause
	var typed seam.TypedError
	switch {
	case failure != nil:
		typed = *failure
	case errors.As(decodeErr, &typed):
	}
	if typed.Code != "" || typed.UnderlyingCause.Source != "" || typed.UnderlyingCause.Type != "" {
		cause = typedCause(typed, decodeErr, seam.PhaseStream)
		setTypedCause(unit, typed, decodeErr, seam.PhaseStream)
	} else {
		setErrorCause(unit, decodeErr, seam.PhaseStream)
	}
	unit.SetOutcome(seam.UnitOutcomeFailed)
	if observeErr != nil {
		noteUsageFailure(unit, cause, observeErr)
	}
}

func isExpectedStreamCancellation(ctx context.Context, err error) bool {
	if ctx == nil || ctx.Err() != context.Canceled || err == nil {
		return false
	}
	for err != nil {
		if err == context.Canceled {
			return true
		}
		if _, joined := err.(interface{ Unwrap() []error }); joined {
			return false
		}
		err = errors.Unwrap(err)
	}
	return false
}
