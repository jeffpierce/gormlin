package review

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func verifyCurrentReviewExecutionTx(ctx context.Context, id seam.DAGWorkerIdentity, target seam.DAGWorkerTarget) error {
	if id.OperationID == "" || id.ToolCallID == "" || id.StandingAgentID != target.StandingAgentID ||
		id.ConfigRevision.IsZero() ||
		id.Origin.ConversationID != target.Child.ConversationID {
		return errors.New("review: current execution identity is incomplete")
	}
	accepted, savedOrigin, _, err := joinDispatchEvidence(ctx, id.OperationID)
	if err != nil {
		return err
	}
	if savedOrigin == nil {
		return errors.New("review: current execution receipt is invalid")
	}
	if accepted.OperationID != id.OperationID || accepted.State != seam.AcceptanceAccepted ||
		accepted.ConversationID != target.Child.ConversationID || accepted.StandingAgentID != target.StandingAgentID {
		return errors.New("review: current execution acceptance differs from its host identity")
	}
	started, err := joinToolStarted(ctx, id.OperationID, id.ToolCallID)
	if err != nil {
		return err
	}
	if !started {
		return errors.New("review: current tool call has no durable tool.started frame")
	}
	return nil
}
