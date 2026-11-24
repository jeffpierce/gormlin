package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readOrdinaryOrphanReleaseAction returns the ordinary owner release this
// process recorded for a source operation. It never asks the provider; the
// remote result stays unknown.
func readOrdinaryOrphanReleaseAction(_ context.Context, sourceOperationID, receiptID seam.OpaqueID) (seam.OrphanReleaseReply, error) {
	rec, ok := orphanReleaseForSource(sourceOperationID)
	if !ok || !rec.Complete || rec.Reply.ReceiptID != receiptID {
		return seam.OrphanReleaseReply{}, orphanHeld("ordinary_release_missing", "No ordinary owner release for this operation was recorded by this run.")
	}
	return rec.Reply, nil
}

func resolveOrdinaryOrphanReleaseChild(ctx context.Context, producer *WorkProducer, evidence childOriginEvidence, out *seam.ChildResultObservation) error {
	stored, err := readChildSourceInvocation(ctx, producer, evidence, out.Source)
	if err != nil {
		return err
	}
	accepted := stored.Invocation.Accepted
	if accepted.SelectedBinding.ExecutionMode != seam.ExecutionModeOrdinary || stored.Invocation.Result != nil {
		return admissionProtocol("child_result_ordinary_abandon_operation", "The ordinary local abandonment does not belong to this exact pending child invocation.")
	}
	release, err := readOrdinaryOrphanReleaseAction(ctx, out.Source.OperationID, out.Source.ReceiptID)
	if err != nil {
		return err
	}
	out.InvocationID, out.OriginalOperationID = stored.Invocation.InvocationID, out.Source.OperationID
	out.Outcome, out.SourceObservedAt = seam.OutcomeInterrupted, release.CreatedAt
	out.Error = &seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseProvider, Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual, Presentation: seam.PresentationUserAction, Message: "The local owner was released. The remote result is unknown and retrying may repeat external effects.", UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation.orphan_release", Type: "ordinary_local_owner_abandoned_remote_unobserved"}}
	return nil
}
