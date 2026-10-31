package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func registeredWorkInvocation(ctx context.Context, operation seam.OpaqueID) (bool, error) {
	return joinWorkInvocationRegistered(ctx, operation)
}

// qualifyConversationResultAnchor accepts only an invocation in this exact
// origin whose accepted execution target is the supplemental result's
// conversation. The shared reader qualifies that invocation's full committed
// rollover chain and retained accepted head before local ordering is checked.
func qualifyConversationResultAnchor(ctx context.Context, origin seam.OpaqueID, later seam.Accepted) error {
	anchorOperation, anchorSequence, laterSequence, found, err := joinConversationResultAnchor(ctx, origin, later)
	if err != nil {
		return err
	}
	if !found {
		return admissionProtocol("child_conversation_anchor", "The supplemental result is outside this child work origin's accepted execution conversations.")
	}
	anchor, err := readQualifiedWorkInvocation(ctx, origin, anchorOperation)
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
