package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// resolveNativeAbandonChildTx projects the original immutable local action.
// It never interprets abandonment as provider termination or successful work.
func resolveNativeAbandonChildTx(ctx context.Context, q catalogReader, producer *WorkProducer, evidence childOriginEvidence, out *seam.ChildResultObservation) error {
	stored, err := readChildSourceInvocationTx(ctx, q, producer, evidence, out.Source)
	if err != nil {
		return err
	}
	record, err := readNativeAbandonActionTx(ctx, q, out.Source.OperationID, out.Source.ReceiptID)
	if err != nil {
		return err
	}
	action := record
	accepted, target := stored.Invocation.Accepted, acceptedInvocationTarget(stored.Invocation)
	if action.OperationID != out.Source.OperationID || action.ReceiptID != out.Source.ReceiptID || action.ConversationID != target.ConversationID || action.HeadID != target.HeadID || action.Generation != target.Generation || action.Context.Authority.ReceiptID != accepted.ReceiptID || action.Context.Authority.TraceID != accepted.TraceID || action.Context.Authority.Binding != accepted.SelectedBinding {
		return admissionProtocol("child_result_native_abandon_authority", "The native abandonment authority does not match the original accepted child.")
	}
	if action.CreatedAt.IsZero() || action.Outcome != "abandoned_unknown" || action.RemoteOutcome != "unknown" {
		return admissionProtocol("child_result_native_abandon_outcome", "The retained native abandonment does not establish an unknown local disposition.")
	}
	out.InvocationID, out.OriginalOperationID = stored.Invocation.InvocationID, out.Source.OperationID
	out.Outcome, out.SourceObservedAt = seam.OutcomeUncertain, action.CreatedAt
	out.Error = &seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseProvider,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
		Message:         "The local owner was abandoned. The remote result and external effects remain unknown; explicitly acknowledge that outcome before retrying as a new task.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation.native_abandon", Type: "native_local_owner_abandoned_remote_unknown"},
	}
	return nil
}
