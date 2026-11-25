package main

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (b *browserWiring) controlAnswerPrime(ctx context.Context, cmd bridge.BrowserControlEvent, result bridge.BrowserControlResult) bridge.BrowserControlResult {
	b.mu.Lock()
	_, closed := b.closedAnswers[cmd.AnswerID]
	b.mu.Unlock()
	if closed {
		result.Outcome, result.ErrorCode = "rejected", "answer_reference_closed"
		b.logAnswerPrimeRejected(cmd, result)
		return result
	}
	if b.answerPrime == nil {
		result.Outcome, result.ErrorCode, result.Error = "rejected", "answer_prime_unavailable", "Prime chat admission is unavailable."
		b.logAnswerPrimeRejected(cmd, result)
		return result
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	state, err := b.answerPrime(ctx, cmd.Endpoint, cmd.AnswerID, cmd.Action == bridge.BrowserActionPrepareAnswerPrime)
	if err != nil {
		result.Outcome, result.ErrorCode, result.Error = "rejected", "answer_prime_read_failed", err.Error()
		var typed seam.TypedError
		if errors.As(err, &typed) {
			result.ErrorCode = string(typed.Code)
		}
		b.logAnswerPrimeRejected(cmd, result)
		return result
	}
	result.AnswerPrime, result.Outcome = &state, "observed"
	b.log.Debug("browser.answer.forward.observed", "module", "browser", "action", cmd.Action,
		"answer_id", cmd.AnswerID, "state", state.State, "operation_id", state.OperationID,
		"operation_state", state.OperationState, "destination_conversation_id", state.Destination.ConversationID,
		"source_conversation_id", state.Source.ConversationID, "source_operation_id", state.Source.OperationID,
		"endpoint_id", cmd.Endpoint.EndpointID, "target_id", result.TargetID, "generation", result.Generation)
	return result
}

// logAnswerPrimeRejected records why a send-to-prime preparation or status
// read was refused; the bridge reply carries only the outcome.
func (b *browserWiring) logAnswerPrimeRejected(cmd bridge.BrowserControlEvent, result bridge.BrowserControlResult) {
	effect := "answer_prime_status_not_shown"
	if cmd.Action == bridge.BrowserActionPrepareAnswerPrime {
		effect = "answer_not_sent_to_prime"
	}
	b.log.Warn("browser.answer.forward.rejected", "effect", effect, "module", string(seam.ModuleBrowser), "receipt", true,
		"action", cmd.Action, "answer_id", cmd.AnswerID, "endpoint_id", cmd.Endpoint.EndpointID,
		"target_id", result.TargetID, "generation", result.Generation,
		"error_code", result.ErrorCode, "error", result.Error)
}
