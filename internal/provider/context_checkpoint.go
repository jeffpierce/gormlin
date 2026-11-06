package provider

import (
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func contextCheckpointInstructions(req seam.DispatchRequest) string {
	c := req.ContextCheckpointFact
	if c == nil || c.ID == "" || c.ConversationID == "" || c.CreatedByOperationID == "" || c.ConversationID != req.Command.ConversationID || c.CreatedAt.IsZero() {
		return ""
	}
	working := "no active working-turn coverage"
	if c.WorkingOperationID != "" {
		working = fmt.Sprintf("working operation %s through sequence %d", c.WorkingOperationID, c.CoveredWorkingSequence)
	}
	fact := fmt.Sprintf("GORMLIN_HOST_CONTEXT_CHECKPOINT: The host saved summary checkpoint %s at %s for conversation %s, operation %s. It covers transcript generation %d and %s.",
		c.ID, c.CreatedAt.UTC().Format(time.RFC3339Nano), c.ConversationID, c.CreatedByOperationID, c.CoveredGeneration, working)
	if c.CreatedByOperationID == req.Command.OperationID {
		request := "the prior context-summary request"
		if c.Trigger == "manual" {
			request = "the prior manual /compact summary request"
		}
		return fact + " Saving preparation for that covered content has finished. This checkpoint fulfills " + request + " for that content only. Historical source may describe its earlier requested/pending phase; that earlier phase is superseded by this saved host state. Continue the user's remaining work. Do not repeat introspect compact_controlled or compact_summarize solely to fulfill that same completed request. A later independently required preparation remains available. Saving a checkpoint does not verify its summary contents."
	}
	return fact + " This is a historical checkpoint applied as context. It records only its past coverage and does not fulfill a new preparation request in the current operation. Continue the latest input and any later uncovered work. Saving a checkpoint does not verify its summary contents."
}
