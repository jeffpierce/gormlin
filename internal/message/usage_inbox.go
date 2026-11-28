package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Isolated callers can dispatch without an accounting owner. They still must
// not call an inbox item definitely unsent merely because no usage marker exists.
func (a *Authority) dispatchWithoutUsage(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest, sink seam.StreamSink, preparingContext bool) (seam.DispatchOutcome, error) {
	if preparingContext {
		return a.dispatchObservedModel(ctx, job, adapter, req, sink)
	}
	previousPossible := job.possibleProviderEffect
	job.currentAttemptEffect, job.possibleProviderEffect = true, true
	job.currentAttemptEffectAt = time.Now().UTC()
	result, err := a.dispatchObservedModel(ctx, job, adapter, req, sink)
	job.segmentProviderEffect = job.segmentProviderEffect || result.Started == nil || *result.Started
	if result.Started != nil && !*result.Started {
		job.currentAttemptEffect, job.possibleProviderEffect = false, previousPossible
		job.currentAttemptEffectAt = time.Time{}
	} else if err == nil && result.Failure == nil {
		err = errors.Join(err, a.finishInboxDispatch(ctx, job, true, ""))
	}
	return result, err
}
