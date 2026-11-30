package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const unitKindInboxDelivery = "message.inbox_delivery"

// Inbox bookkeeping is not a provider failure. The cause chain goes into the
// retained log, but the Recent Problems row only projects the plain summary.
// Do not hand the storage error to a provider, retry classifier or chat result.
func (a *Authority) reportInboxWrite(ctx context.Context, job *dispatchJob, step string, err error) {
	if err == nil {
		return
	}
	_, unit := diag.StartUnit(ctx, a.unitLog(), diag.UnitSpec{Kind: unitKindInboxDelivery,
		OperationID: job.op.operationID, TraceID: job.op.traceID})
	unit.Set("inbox_step", step)
	unit.SetOutcome(seam.UnitOutcomeFailed)
	unit.SetEffect(seam.EffectUnknown)
	unit.SetCause(seam.Cause{Source: "message.inbox_delivery", Type: "inbox_write_failed",
		Phase: seam.PhaseCommit, Detail: "The inbox delivery state could not be saved.",
		Chain: []string{err.Error()}})
	unit.End(nil)
}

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
	}
	return result, err
}
