package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A later child conversation turn has its own accepted operation and result.
// It is a supplemental source, never a second invocation for the work origin.
func resolveConversationResultTx(ctx context.Context, q catalogReader, producer *WorkProducer, evidence childOriginEvidence, out *seam.ChildResultObservation) error {
	key, err := producerKey(producer.identity)
	if err != nil {
		return err
	}
	registered, err := registeredWorkInvocationTx(ctx, q, out.Source.OperationID)
	if err != nil {
		return err
	}
	if registered {
		return admissionProtocol("child_conversation_registered_invocation", "A registered work invocation must use its provider result source.")
	}
	original, err := readWorkInvocationTx(ctx, q, key, out.ChildWorkOriginID)
	if err != nil {
		return err
	}
	first := original.Invocation.Accepted
	if first.ConversationID != evidence.Receipt.Child.ConversationID || first.StandingAgentID != evidence.Receipt.Child.StandingAgentID || out.Source.OperationID == first.OperationID {
		return admissionProtocol("child_conversation_original", "The supplemental source must follow this exact original child invocation.")
	}
	accepted, origin, err := readAcceptedDispatch(ctx, q, out.Source.OperationID)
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
	query, ok := q.(catalogQueryReader)
	if !ok {
		return admissionProtocol("child_conversation_reader", "The supplemental result reader cannot qualify its accepted-chain anchor.")
	}
	if err = qualifyConversationResultAnchorTx(ctx, query, producer.identity, out.ChildWorkOriginID, accepted, producer.store.transcriptFiles); err != nil {
		return err
	}
	result, err := readAcceptedOperationResultTx(ctx, q, accepted, 0, producer.store.transcriptFiles)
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
	var raw string
	if err = q.QueryRow(ctx, "SELECT receipt_json FROM receipts WHERE receipt_id=? AND operation_id=?", result.ReceiptID, result.OperationID).Scan(&raw); err != nil {
		return err
	}
	var receipt seam.Receipt
	if len(raw) > maxJournalPayload || json.Unmarshal([]byte(raw), &receipt) != nil || receipt.ReceiptID != result.ReceiptID || receipt.OperationID != result.OperationID || receipt.Outcome != result.Outcome {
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
