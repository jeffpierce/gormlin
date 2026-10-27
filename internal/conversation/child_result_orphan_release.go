package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readOrdinaryOrphanReleaseActionTx returns the ordinary owner release this
// process recorded for a source operation. It never asks the provider; the
// remote result stays unknown.
func readOrdinaryOrphanReleaseActionTx(_ context.Context, _ catalogReader, sourceOperationID, receiptID seam.OpaqueID) (seam.OrphanReleaseReply, error) {
	rec, ok := orphanReleaseForSource(sourceOperationID)
	if !ok || rec.Reply.ReceiptID != receiptID {
		return seam.OrphanReleaseReply{}, orphanHeld("ordinary_release_receipt_missing", "No ordinary owner release for this operation was recorded by this run.")
	}
	out := rec.Reply
	if out.CreatedAt.IsZero() || out.OperationID != sourceOperationID || out.Outcome != "released_uncertain" || out.RemoteOutcome != "unknown" || out.HeadID == "" || out.Generation < 0 {
		return out, orphanHeld("ordinary_release_receipt_identity", "The recorded ordinary owner release does not match its source operation.")
	}
	if rec.PriorObservationID == "" || rec.FreshObservationID == "" || rec.PriorObservationID == rec.FreshObservationID {
		return out, orphanHeld("ordinary_release_observations_missing", "The ordinary release does not retain both exact owner observations.")
	}
	for _, id := range []seam.OpaqueID{rec.PriorObservationID, rec.FreshObservationID} {
		o, ok := orphanObservation(id)
		if !ok || o.View.OperationID != sourceOperationID || o.Observation.State != "dead" || o.Observation.ObservedAt.After(out.CreatedAt) {
			return out, orphanHeld("ordinary_release_observation_mismatch", "The ordinary release's owner observation does not match its source.")
		}
	}
	return out, nil
}

func resolveOrdinaryOrphanReleaseChildTx(ctx context.Context, q catalogReader, producer *WorkProducer, evidence childOriginEvidence, out *seam.ChildResultObservation) error {
	stored, err := readChildSourceInvocationTx(ctx, q, producer, evidence, out.Source)
	if err != nil {
		return err
	}
	accepted, target := stored.Invocation.Accepted, acceptedInvocationTarget(stored.Invocation)
	binding := accepted.SelectedBinding
	if accepted.SelectedBinding.ExecutionMode != seam.ExecutionModeOrdinary || stored.Invocation.Result != nil {
		return admissionProtocol("child_result_ordinary_abandon_operation", "The ordinary local abandonment does not belong to this exact pending child invocation.")
	}
	release, err := readOrdinaryOrphanReleaseActionTx(ctx, q, out.Source.OperationID, out.Source.ReceiptID)
	if err != nil {
		return err
	}
	if release.OperationID != out.Source.OperationID || release.ConversationID != target.ConversationID || release.HeadID != target.HeadID || release.Generation != target.Generation || accepted.SelectedBinding.ModelBindingID != binding.ModelBindingID || accepted.SelectedBinding.AccountID != binding.AccountID || accepted.SelectedBinding.RouteInstanceID != binding.RouteInstanceID || accepted.SelectedBinding.RouteTypeID != binding.RouteTypeID || accepted.SelectedBinding.VendorModelID != binding.VendorModelID || accepted.SelectedBinding.ExecutionMode != binding.ExecutionMode {
		return admissionProtocol("child_result_ordinary_abandon_authority", "The ordinary local abandonment receipt does not match the accepted child binding and target.")
	}
	out.InvocationID, out.OriginalOperationID = stored.Invocation.InvocationID, out.Source.OperationID
	out.Outcome, out.SourceObservedAt = seam.OutcomeUncertain, release.CreatedAt
	out.Error = &seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseProvider, Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction, Message: "The original local owner was released. The remote result and external effects remain unknown; explicitly acknowledge that outcome before retrying as a new task.", UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation.orphan_release", Type: "ordinary_local_owner_abandoned_remote_unknown"}}
	return nil
}
