package message

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) rejectUnavailableSend(ctx context.Context, cmd seam.SendCommand, env seam.Envelope, sink Sink, decide workDecisionFunc, log *slog.Logger, step, input string, cause error) (seam.Accepted, error) {
	fullCause, causeBytes, causeTruncated := policyCauseReceipt(cause)
	typed := policyUnavailable(step, fmt.Sprintf("Could not read %s for conversation %s", input, cmd.ConversationID), cause)
	turn := diag.UnitFrom(ctx)
	turn.Set("unavailable_input", input)
	turn.Set("input_cause_type", typedCauseType(cause))
	turn.Set("input_cause", fullCause)
	turn.Set("input_cause_bytes", causeBytes)
	turn.Set("input_cause_truncated", causeTruncated)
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
		noteSendDecision(diag.UnitFrom(ctx), *existing, "same_command_replay")
		noteSavedPendingDecision(ctx, diag.UnitFrom(ctx), *existing)
		return *existing, nil
	}
	if decision == nil {
		return accepted, fmt.Errorf("message: work decision callback returned no observation")
	}
	if decision.Observation.Envelope.OperationID != accepted.Envelope.OperationID {
		noteSendDecision(diag.UnitFrom(ctx), decision.Observation, "work_decision_replay")
		return decision.Observation, nil
	}
	accepted = decision.Observation
	emittedError := typed
	if accepted.Error != nil {
		emittedError = *accepted.Error
	}
	turn := diag.UnitFrom(ctx)
	noteSendDecision(turn, accepted, string(emittedError.Code))
	// decide saved this refusal as the work's decision before the events go
	// out, so the turn changed durable state: committed, kept through send's
	// cleanup, and the decision ids are on the turn even if an emit fails.
	keepTurnEffect(turn, seam.EffectCommitted)
	turn.Set("work_decision_id", string(decision.DecisionID))
	turn.Set("work_decision_receipt_id", string(decision.ReceiptID))
	turn.Set("work_decision_outcome", string(decision.Outcome))
	if err := sink.Accepted(accepted); err != nil {
		return accepted, fmt.Errorf("message: emit work refusal accepted: %w", err)
	}
	if err := sink.Error(errorEventFor(accepted.Envelope, cmd, emittedError)); err != nil {
		return accepted, fmt.Errorf("message: emit work refusal error event: %w", err)
	}
	return accepted, nil
}

// emitRejection is send's one rejection path. A work caller records the refusal through decide; a direct
// caller gets the rejected acceptance and its error event, and each emit failure names the stage that
// rejected (validation, recovery or journal) so a sink failure is traceable to its cause.
func (a *Authority) emitRejection(ctx context.Context, cmd seam.SendCommand, env seam.Envelope, typed seam.TypedError, sink Sink, decide workDecisionFunc, log *slog.Logger, stage string) (seam.Accepted, error) {
	rejected := rejectedAccepted(env, cmd, typed)
	diag.UnitFrom(ctx).Set("refusal_stage", stage)
	if decide != nil {
		return a.recordWorkRefusal(ctx, cmd, rejected, typed, sink, decide, log)
	}
	noteSendDecision(diag.UnitFrom(ctx), rejected, string(typed.Code))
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
