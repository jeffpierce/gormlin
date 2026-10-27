package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A later child conversation turn has its own accepted operation and result.
// It is a supplemental source, never a second invocation for the work origin.
func resolveConversationResultTx(ctx context.Context, producer *WorkProducer, evidence childOriginEvidence, out *seam.ChildResultObservation) error {
	key, err := producerKey(producer.identity)
	if err != nil {
		return err
	}
	registered, err := registeredWorkInvocationTx(ctx, out.Source.OperationID)
	if err != nil {
		return err
	}
	if registered {
		return admissionProtocol("child_conversation_registered_invocation", "A registered work invocation must use its provider result source.")
	}
	original, err := readWorkInvocationTx(ctx, key, out.ChildWorkOriginID)
	if err != nil {
		return err
	}
	first := original.Invocation.Accepted
	if first.ConversationID != evidence.Receipt.Child.ConversationID || first.StandingAgentID != evidence.Receipt.Child.StandingAgentID || out.Source.OperationID == first.OperationID {
		return admissionProtocol("child_conversation_original", "The supplemental source must follow this exact original child invocation.")
	}
	accepted, origin, err := readAcceptedDispatch(ctx, out.Source.OperationID)
	if err != nil {
		return err
	}
	principal := origin.Endpoint.PrincipalID
	if origin.Work != nil {
		principal = origin.Work.Producer.PrincipalID
	}
	if principal != producer.identity.PrincipalID {
		return admissionProtocol("child_conversation_lineage", "The supplemental result belongs to another child principal.")
	}
	if err = qualifyConversationResultAnchorTx(ctx, producer.identity, out.ChildWorkOriginID, accepted, producer.store.transcriptFiles); err != nil {
		return err
	}
	result, err := readAcceptedOperationResultTx(ctx, accepted, 0, producer.store.transcriptFiles)
	if err != nil {
		return err
	}
	if result == nil || result.ReceiptID != out.Source.ReceiptID {
		return conversationMissing("child_conversation_result_missing")
	}
	// InvocationID stays absent: Source names the real later operation and
	// OriginalOperationID preserves lineage to the one immutable work invocation.
	out.OriginalOperationID = first.OperationID
	out.Outcome, out.Response, out.Error = result.Outcome, result.Response, result.Error
	receipt, err := joinReadReceipt(ctx, result.OperationID, result.ReceiptID)
	if err != nil {
		return err
	}
	if receipt.ReceiptID != result.ReceiptID || receipt.OperationID != result.OperationID || receipt.Outcome != result.Outcome {
		return admissionProtocol("child_conversation_receipt", "The supplemental child result receipt is inconsistent.")
	}
	out.SourceObservedAt = receipt.CreatedAt
	if receipt.Timing.TerminalAt != nil {
		out.SourceObservedAt = *receipt.Timing.TerminalAt
	}
	if out.SourceObservedAt.IsZero() || !validChildOutcome(out.Outcome) {
		return admissionProtocol("child_conversation_outcome", "The supplemental child result outcome is incomplete.")
	}
	return nil
}
