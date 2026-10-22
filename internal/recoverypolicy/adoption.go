package recoverypolicy

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/continuationpolicy"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func ClassifyAdoption(ctx context.Context, e seam.RecoveryAdoptionEvidence) *seam.TypedError {
	view := Classify(ctx, e.RecoveryEvidence)
	if !view.Qualified || e.Observation.State != "completed" {
		return continuationpolicy.Failure("The exact provider turn is not qualified as completed: " + view.ReasonCode)
	}
	a := e.Attempt
	if a.Command == nil || a.Authority == nil {
		return continuationpolicy.Failure("The original request or account identity is unavailable; adoption cannot reconstruct it.")
	}
	if a.AcceptedHead != e.Conversation.HeadID || a.Command.ExpectedConversationGeneration != e.Conversation.Generation {
		return continuationpolicy.Failure("The saved conversation moved beyond this attempt's accepted head; adoption cannot rebase it.")
	}
	if !e.Recovered.Complete || e.Recovered.Response == nil {
		return continuationpolicy.Failure("The completed response cannot be saved completely: " + e.Recovered.Reason)
	}
	return nil
}
