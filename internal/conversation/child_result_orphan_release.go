package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readOrdinaryOrphanReleaseActionTx returns the ordinary owner release this
// process recorded for a source operation. It never asks the provider; the
// remote result stays unknown.
func readOrdinaryOrphanReleaseActionTx(_ context.Context, sourceOperationID, _ seam.OpaqueID) (seam.OrphanReleaseReply, error) {
	rec, ok := orphanReleaseForSource(sourceOperationID)
	if !ok {
		return seam.OrphanReleaseReply{}, orphanHeld("ordinary_release_missing", "No ordinary owner release for this operation was recorded by this run.")
	}
	return rec.Reply, nil
}

func resolveOrdinaryOrphanReleaseChildTx(ctx context.Context, producer *WorkProducer, evidence childOriginEvidence, out *seam.ChildResultObservation) error {
	stored, err := readChildSourceInvocationTx(ctx, producer, evidence, out.Source)
	if err != nil {
		return err
	}
	accepted := stored.Invocation.Accepted
	if accepted.SelectedBinding.ExecutionMode != seam.ExecutionModeOrdinary || stored.Invocation.Result != nil {
		return admissionProtocol("child_result_ordinary_abandon_operation", "The ordinary local abandonment does not belong to this exact pending child invocation.")
	}
	release, err := readOrdinaryOrphanReleaseActionTx(ctx, out.Source.OperationID, out.Source.ReceiptID)
	if err != nil {
		return err
	}
	out.InvocationID, out.OriginalOperationID = stored.Invocation.InvocationID, out.Source.OperationID
	out.Outcome, out.SourceObservedAt = seam.OutcomeUncertain, release.CreatedAt
	out.Error = &seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseProvider, Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction, Message: "The original local owner was released. The remote result and external effects remain unknown; explicitly acknowledge that outcome before retrying as a new task.", UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation.orphan_release", Type: "ordinary_local_owner_abandoned_remote_unknown"}}
	return nil
}
