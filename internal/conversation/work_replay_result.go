package conversation

import (
	"context"
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func replayResultEvidence(ctx context.Context, file *os.File, span replayJSONSpan) (workReplayOutcome, error) {
	var out workReplayOutcome
	fields, err := replayFields(ctx, file, span, "schema_version", "operation_id", "causal", "conversation_id", "standing_agent_id", "message_id", "message_generation", "receipt_id", "outcome")
	if err != nil {
		return out, err
	}
	causal, err := replayFields(ctx, file, fields["causal"], "command_id")
	if err != nil {
		return out, err
	}
	for _, field := range []struct {
		span replayJSONSpan
		out  any
	}{
		{fields["schema_version"], &out.SchemaVersion}, {fields["operation_id"], &out.OperationID},
		{causal["command_id"], &out.CommandID}, {fields["conversation_id"], &out.ConversationID},
		{fields["standing_agent_id"], &out.StandingAgentID}, {fields["message_id"], &out.MessageID},
		{fields["message_generation"], &out.MessageGeneration}, {fields["receipt_id"], &out.ReceiptID}, {fields["outcome"], &out.Outcome},
	} {
		if err := replayField(file, field.span, field.out, 64<<10); err != nil {
			return out, err
		}
	}
	switch out.Outcome {
	case seam.OutcomeCompleted, seam.OutcomeFailed, seam.OutcomeCancelled, seam.OutcomeHeld, seam.OutcomeInterrupted:
		return out, nil
	default:
		return out, fmt.Errorf("work replay: retained result outcome is unavailable")
	}
}
