package anthropic

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// noteStreamDecodeFailure settles an attempt whose stream did not finish. A
// Stop or shutdown that cancelled the read is a cancellation, not a failure;
// a lost usage record is recorded beside the stream's own cause.
func noteStreamDecodeFailure(unit *diag.Unit, ctx context.Context, decodeErr, observeErr error) {
	if observeErr != nil {
		unit.Set("usage_observation_error", observeErr.Error())
	}
	if isExpectedStreamCancellation(ctx, decodeErr) && observeErr == nil {
		unit.SetOutcome(seam.UnitOutcomeCancelled)
		return
	}
	setErrorCause(unit, decodeErr, seam.PhaseStream)
	unit.SetOutcome(seam.UnitOutcomeFailed)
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
