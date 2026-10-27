package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func registeredWorkInvocationTx(ctx context.Context, _ catalogReader, operation seam.OpaqueID) (bool, error) {
	return joinWorkInvocationRegistered(ctx, operation)
}

// qualifyConversationResultAnchorTx accepts only an invocation in this exact
// origin whose accepted execution target is the supplemental result's
// conversation. The shared reader qualifies that invocation's full committed
// rollover chain and retained accepted head before local ordering is checked.
func qualifyConversationResultAnchorTx(ctx context.Context, q catalogQueryReader, producer seam.WorkProducerIdentity, origin seam.OpaqueID, later seam.Accepted, fileStores ...*TranscriptFiles) error {
	anchorOperation, anchorSequence, laterSequence, found, err := joinConversationResultAnchor(ctx, origin, later)
	if err != nil {
		return err
	}
	if !found {
		return admissionProtocol("child_conversation_anchor", "The supplemental result is outside this child work origin's accepted execution conversations.")
	}
	anchor, err := ReadQualifiedWorkInvocationTx(ctx, q, producer, origin, anchorOperation, fileStores...)
	if err != nil {
		return err
	}
	accepted := anchor.Invocation.Accepted
	if accepted.ConversationID != later.ConversationID || accepted.StandingAgentID != later.StandingAgentID ||
		later.ExpectedConversationGeneration < accepted.ExpectedConversationGeneration {
		return admissionProtocol("child_conversation_anchor", "The supplemental result does not follow its qualified accepted execution target.")
	}
	if accepted.OperationID != anchorOperation || laterSequence <= anchorSequence {
		return admissionProtocol("child_conversation_order", "The supplemental result does not follow its accepted work invocation.")
	}
	return nil
}
