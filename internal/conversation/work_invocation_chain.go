package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// acceptedInvocationTarget is the accepted INPUT coordinate of an invocation.
// Chain links are recorded only after validateWorkContinuationTx accepted the
// exact predecessor and its committed rollover, so reads trust the in-process
// chain instead of re-proving it.
func acceptedInvocationTarget(inv seam.WorkInvocation) seam.ConversationCoordinate {
	a := inv.Accepted
	return seam.ConversationCoordinate{ConversationID: a.ConversationID, StandingAgentID: a.StandingAgentID,
		HeadID: a.ConversationHeadID, Generation: a.ExpectedConversationGeneration}
}
