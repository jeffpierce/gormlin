package message

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) rejectUnavailableSend(ctx context.Context, cmd seam.SendCommand, env seam.Envelope, sink Sink, decide workDecisionFunc, log *slog.Logger, step, input string, cause error) (seam.Accepted, error) {
	fullCause, causeBytes, causeTruncated := policyCauseReceipt(cause)
	typed := policyUnavailable(step, fmt.Sprintf("Could not read %s for conversation %s", input, cmd.ConversationID), cause)
	log.Warn("message: send input unavailable", "receipt", true, "decision_point", step,
		"operation_id", env.OperationID, "conversation_id", cmd.ConversationID, "target", input,
		"cause_type", typedCauseType(cause), "cause", fullCause, "cause_bytes", causeBytes,
		"cause_truncated", causeTruncated, "effect", "turn not sent")
	return a.emitRejection(ctx, cmd, env, typed, sink, decide, log, step)
}

func (a *Authority) recordWorkRefusal(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, typed seam.TypedError, sink Sink, decide workDecisionFunc, log *slog.Logger) (seam.Accepted, error) {
	decision, existing, err := decide(ctx, cmd, accepted, wireOutcomeFor(typed.Code))
	if err != nil {
		return accepted, err
	}
	if decision != nil && existing != nil {
		return accepted, fmt.Errorf("message: work decision callback returned decision and replay")
	}
	if existing != nil {
		logSendAcceptance(log, cmd, *existing, "same_command_replay")
		return *existing, nil
	}
	if decision == nil {
		return accepted, fmt.Errorf("message: work decision callback returned no observation")
	}
	if decision.Observation.Envelope.OperationID != accepted.Envelope.OperationID {
		logSendAcceptance(log, cmd, decision.Observation, "work_decision_replay")
		return decision.Observation, nil
	}
	accepted = decision.Observation
	emittedError := typed
	if accepted.Error != nil {
		emittedError = *accepted.Error
	}
	logSendAcceptance(log, cmd, accepted, string(emittedError.Code))
	if err := sink.Accepted(accepted); err != nil {
		return accepted, fmt.Errorf("message: emit work refusal accepted: %w", err)
	}
	if err := sink.Error(errorEventFor(accepted.Envelope, cmd, emittedError)); err != nil {
		return accepted, fmt.Errorf("message: emit work refusal error event: %w", err)
	}
	log.Info("message: work admission decision recorded", "decision_id", decision.DecisionID,
		"receipt_id", decision.ReceiptID, "outcome", decision.Outcome)
	return accepted, nil
}

// emitRejection is send's one rejection path. A work caller records the refusal through decide; a direct
// caller gets the rejected acceptance and its error event, and each emit failure names the stage that
// rejected (validation, recovery or journal) so a sink failure is traceable to its cause.
func (a *Authority) emitRejection(ctx context.Context, cmd seam.SendCommand, env seam.Envelope, typed seam.TypedError, sink Sink, decide workDecisionFunc, log *slog.Logger, stage string) (seam.Accepted, error) {
	rejected := rejectedAccepted(env, cmd, typed)
	if decide != nil {
		return a.recordWorkRefusal(ctx, cmd, rejected, typed, sink, decide, log)
	}
	logSendAcceptance(log, cmd, rejected, string(typed.Code))
	if err := sink.Accepted(rejected); err != nil {
		return rejected, fmt.Errorf("message: emit %s rejection accepted: %w", stage, err)
	}
	if err := sink.Error(errorEventFor(env, cmd, typed)); err != nil {
		return rejected, fmt.Errorf("message: emit %s rejection error event: %w", stage, err)
	}
	return rejected, nil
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
