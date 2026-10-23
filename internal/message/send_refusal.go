package message

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
)

func (a *Authority) recordWorkRefusal(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, typed seam.TypedError, sink Sink, decide workDecisionFunc, log *slog.Logger) (seam.Accepted, bool, error) {
	decision, existing, err := decide(ctx, cmd, accepted, wireOutcomeFor(typed.Code))
	if err != nil {
		return accepted, false, err
	}
	if decision != nil && existing != nil {
		return accepted, false, fmt.Errorf("message: work decision callback returned decision and replay")
	}
	if existing != nil {
		logSendAcceptance(log, cmd, *existing, "same_command_replay")
		return *existing, true, nil
	}
	if decision == nil {
		return accepted, false, fmt.Errorf("message: work decision callback returned no observation")
	}
	if decision.Observation.Envelope.OperationID != accepted.Envelope.OperationID {
		logSendAcceptance(log, cmd, decision.Observation, "work_decision_replay")
		return decision.Observation, true, nil
	}
	accepted = decision.Observation
	emittedError := typed
	if accepted.Error != nil {
		emittedError = *accepted.Error
	}
	logSendAcceptance(log, cmd, accepted, string(emittedError.Code))
	if err := sink.Accepted(accepted); err != nil {
		return accepted, false, fmt.Errorf("message: emit work refusal accepted: %w", err)
	}
	if err := sink.Error(errorEventFor(accepted.Envelope, cmd, emittedError)); err != nil {
		return accepted, false, fmt.Errorf("message: emit work refusal error event: %w", err)
	}
	log.Info("message: work admission decision recorded", "decision_id", decision.DecisionID,
		"receipt_id", decision.ReceiptID, "outcome", decision.Outcome, "replayed", false)
	return accepted, false, nil
}

func rejectedAccepted(env seam.Envelope, cmd seam.SendCommand, typedErr seam.TypedError) seam.Accepted {
	env.SchemaVersion = seam.SchemaAccepted
	return seam.Accepted{
		Envelope:                       env,
		CommandID:                      cmd.CommandID,
		StandingAgentID:                cmd.StandingAgentID,
		ConversationID:                 cmd.ConversationID,
		ConversationHeadID:             cmd.ConversationHeadID,
		ExpectedConversationGeneration: cmd.ExpectedConversationGeneration,
		MessageID:                      cmd.MessageID,
		MessageGeneration:              cmd.MessageGeneration,
		State:                          seam.AcceptanceRejected,
		Error:                          &typedErr,
	}
}

func errorEventFor(env seam.Envelope, cmd seam.SendCommand, typedErr seam.TypedError) seam.ErrorEvent {
	env.SchemaVersion = seam.SchemaErrorEvent
	return seam.ErrorEvent{
		Envelope:          env,
		MessageID:         cmd.MessageID,
		MessageGeneration: cmd.MessageGeneration,
		Error:             typedErr,
	}
}

func ptr(id seam.OpaqueID) *seam.OpaqueID { return &id }
func intPtr(n int) *int                   { return &n }
