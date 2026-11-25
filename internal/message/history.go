package message

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// loadDispatchHistory reads one durable snapshot, fenced to the coordinates
// already accepted. The owning dispatch worker keeps this snapshot through
// all tool continuations; it never reloads newer history into an existing
// turn.
func (a *Authority) loadDispatchHistory(ctx context.Context, cmd seam.SendCommand, log *slog.Logger) (seam.Transcript, *seam.TypedError) {
	transcript, err := a.store.LoadTranscript(ctx, cmd.ConversationID)
	if err != nil {
		log.WarnContext(ctx, "message: conversation history could not be read", "receipt", true,
			"module", "message", "decision_point", "context_assembly", "conversation_id", cmd.ConversationID,
			"effect", "the message was not sent; the history read failed", "cause", err.Error())
		// An ordinary read failure: it carries its cause and the next send reads again.
		return seam.Transcript{}, &seam.TypedError{Code: seam.CodeDispatchJournalFailed, Phase: seam.PhaseCommit,
			Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionNone, Presentation: seam.PresentationTransient,
			Message:         "The conversation history could not be read, so the message was not sent.",
			UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: "load_transcript_failed", Message: err.Error()}}
	}
	// Kept: the accepted coordinates are already durable and the reply commits at
	// exactly this generation (commitPairCore returns StaleGenerationError
	// otherwise). Running against a newer head would pay for a turn whose reply
	// can never be saved, so it is refused before any provider call.
	c := transcript.Conversation
	reason := "generation_mismatch"
	if err != nil {
		reason = "load_transcript_failed"
	}
	if err != nil || c.ConversationID != cmd.ConversationID || c.StandingAgentID != cmd.StandingAgentID ||
		c.HeadID != cmd.ConversationHeadID || c.Generation != cmd.ExpectedConversationGeneration {
		log.Log(ctx, warnWhen(reason == "load_transcript_failed"), "message: history snapshot rejected before dispatch", "receipt", true,
			"effect", "the turn did not start and nothing was charged; its reply could not be saved on top of the newer history, so the person sends again from the latest head", "decision_point", "context_assembly",
			"reason", reason, "conversation_id", cmd.ConversationID,
			"expected_head", cmd.ConversationHeadID, "observed_head", c.HeadID,
			"expected_generation", cmd.ExpectedConversationGeneration, "observed_generation", c.Generation)
		return seam.Transcript{}, &seam.TypedError{
			Code: seam.CodeGenerationStale, Phase: seam.PhaseValidation,
			Retryability: seam.RetrySafeNow, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
			Message:         "The conversation changed while this message was waiting to send, so nothing was sent or charged. Send it again to continue from the latest messages.",
			UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: reason},
		}
	}
	// Committed partial pairs are real conversation history. Non-committed
	// failed attempts remain separate host-origin recovery observations.
	replayed, excluded, repair, dropped := replayHistory(transcript)
	recoveryAttempts, recoveryBytes, recoveryTruncated := 0, 0, false
	if transcript.Recovery != nil {
		recoveryAttempts = transcript.Recovery.AttemptCount
		recoveryBytes = len(transcript.Recovery.Text)
		recoveryTruncated = transcript.Recovery.Truncated
	}
	log.Info("message: history snapshot ready", "decision_point", "context_assembly",
		"conversation_id", c.ConversationID, "conversation_head_id", c.HeadID,
		"conversation_generation", c.Generation, "history_entries", len(transcript.Entries)-excluded,
		"excluded_entries", excluded, "execution_mode", cmd.ExecutionMode,
		"recovery_attempts", recoveryAttempts, "recovery_bytes", recoveryBytes,
		"recovery_truncated", recoveryTruncated)
	// A crash mid-tool leaves a call with no recorded outcome. Close it for
	// replay on a detached copy; the durable transcript is untouched.
	if repair.Closed > 0 {
		log.Info("message: interrupted tool calls closed for replay", "decision_point", "context_assembly",
			"conversation_id", c.ConversationID, "interrupted_calls_closed", repair.Closed,
			"tool_names", repair.Tools, "reason", "host_exited_before_tool_result")
	}
	if dropped > 0 {
		log.Info("message: stopped turns without a reply left out of replay", "receipt", true,
			"decision_point", "context_assembly", "conversation_id", c.ConversationID, "stopped_turns_left_out", dropped)
	}
	return replayed, nil
}
