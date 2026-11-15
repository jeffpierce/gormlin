package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *WorkDispatch) BeginWorkDispatch(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted) (*seam.Accepted, error) {
	return w.beginWorkDispatch(ctx, cmd, accepted, nil, false)
}

func (w *WorkDispatch) BeginWorkDispatchWithStop(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, stop func(context.Context, seam.WorkStopCause) (seam.CancelOutcome, error)) (*seam.Accepted, error) {
	return w.beginWorkDispatch(ctx, cmd, accepted, stop, false)
}

func (w *WorkDispatch) BeginWorkDispatchWithRetainedStop(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, stop func(context.Context, seam.WorkStopCause) (seam.CancelOutcome, error)) (*seam.Accepted, error) {
	if stop == nil {
		return nil, admissionProtocol("work_stop_owner_missing", "The retained work admission requires its exact cancellation owner.")
	}
	return w.beginWorkDispatch(ctx, cmd, accepted, stop, true)
}

func (w *WorkDispatch) ReleaseRetainedWorkDispatch(operation seam.OpaqueID) {
	if w == nil || w.producer == nil {
		return
	}
	detachQualifiedPendingWorkAdmission(w.command.WorkOriginID, operation, w.producer.identity)
}
