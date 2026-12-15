package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Preparation is cancellable even though no provider dispatch has begun. Its
// dependency errors must not erase a Stop already accepted by the authority.
func (a *Authority) reconcilePreparationStop(job *dispatchJob, failure seam.TypedError) seam.TypedError {
	a.mu.Lock()
	stopped := job.op.cancelRequested && !job.op.dispatchStarted
	cause := job.op.cancellationCause
	a.mu.Unlock()
	if !stopped {
		return failure
	}
	a.logWith(job.op.operationID, job.op.traceID).Info("message: preparation stopped", "receipt", true,
		"decision_point", "cancellation", "cause", cause, "preparation_failure", failure.UnderlyingCause.Type,
		"effect", "the pre-provider turn settles as cancelled")
	failure = a.classifier.Classify(context.Background(), seam.ClassificationEvidence{
		Phase: seam.PhaseCancellation, Outcome: seam.OutcomeCancelled,
	})
	failure.UnderlyingCause = seam.UnderlyingCause{Source: "internal/message", Type: "operation_cancelled", Message: string(cause)}
	return failure
}

// Settle each physical attempt, including summaries and restored/renewed turns,
// against the request actually passed to the adapter, never accepted provenance.
func (a *Authority) dispatchObservedModel(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if err := ctx.Err(); err != nil {
		if err == context.Canceled {
			return cancelledPreparationOutcome("internal/message.dispatchObservedModel")
		}
		started := false
		return seam.DispatchOutcome{Started: &started}, err
	}
	if failure := a.checkWorkOperatorGrant(ctx, job); failure != nil {
		started := false
		return seam.DispatchOutcome{Started: &started, Failure: failure}, *failure
	}
	coordinate := seam.CloneRouteModelCoordinate(req.RouteModel)
	result, err := adapter.Dispatch(ctx, req, sink)
	result = a.recordUnavailableModel(ctx, job.op.operationID, coordinate, result)
	if err == nil {
		a.recordAcceptedModel(ctx, job.op.operationID, coordinate, result)
	}
	return result, err
}
