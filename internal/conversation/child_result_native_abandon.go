package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// resolveNativeAbandonChild projects the original immutable local action.
// It never interprets abandonment as provider termination or successful work.
func resolveNativeAbandonChild(ctx context.Context, producer *WorkProducer, evidence childOriginEvidence, out *seam.ChildResultObservation) error {
	stored, err := readChildSourceInvocation(ctx, producer, evidence, out.Source)
	if err != nil {
		return err
	}
	record, err := readNativeAbandonAction(ctx, out.Source.OperationID, out.Source.ReceiptID)
	if err != nil {
		return err
	}
	action := record
	out.InvocationID, out.OriginalOperationID = stored.Invocation.InvocationID, out.Source.OperationID
	out.Outcome, out.SourceObservedAt = seam.OutcomeInterrupted, action.CreatedAt
	out.Error = &seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseProvider,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
		Message:         "The local owner was abandoned. The remote result and external effects remain unknown; explicitly acknowledge that outcome before retrying as a new task.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation.native_abandon", Type: "native_local_owner_abandoned_remote_unobserved"},
	}
	return nil
}
