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
	c := transcript.Conversation
	reason := "generation_mismatch"
	if err != nil {
		reason = "load_transcript_failed"
	}
	if err != nil || c.ConversationID != cmd.ConversationID || c.StandingAgentID != cmd.StandingAgentID ||
		c.HeadID != cmd.ConversationHeadID || c.Generation != cmd.ExpectedConversationGeneration {
		log.Log(ctx, warnWhen(reason == "load_transcript_failed"), "message: history snapshot rejected before dispatch", "receipt", true,
			"effect", "the send is refused as stale and the caller retries with the current head", "decision_point", "context_assembly",
			"reason", reason, "conversation_id", cmd.ConversationID,
			"expected_head", cmd.ConversationHeadID, "observed_head", c.HeadID,
			"expected_generation", cmd.ExpectedConversationGeneration, "observed_generation", c.Generation)
		return seam.Transcript{}, &seam.TypedError{
			Code: seam.CodeGenerationStale, Phase: seam.PhaseValidation,
			Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
			Message:         "accepted conversation head could not be revalidated before provider dispatch",
			UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: reason},
		}
	}
	// Committed partial pairs are real conversation history. Non-committed
	// failed attempts remain separate host-origin recovery observations.
	completed := make([]seam.TranscriptEntry, 0, len(transcript.Entries))
	for _, entry := range transcript.Entries {
		if entry.Outcome == seam.OutcomeCompleted || entry.PartialCommitted {
			completed = append(completed, entry)
		}
	}
	recoveryAttempts, recoveryBytes, recoveryTruncated := 0, 0, false
	if transcript.Recovery != nil {
		recoveryAttempts = transcript.Recovery.AttemptCount
		recoveryBytes = len(transcript.Recovery.Text)
		recoveryTruncated = transcript.Recovery.Truncated
	}
	log.Info("message: history snapshot ready", "decision_point", "context_assembly",
		"conversation_id", c.ConversationID, "conversation_head_id", c.HeadID,
		"conversation_generation", c.Generation, "history_entries", len(completed),
		"excluded_entries", len(transcript.Entries)-len(completed), "execution_mode", cmd.ExecutionMode,
		"recovery_attempts", recoveryAttempts, "recovery_bytes", recoveryBytes,
		"recovery_truncated", recoveryTruncated)
	// A crash mid-tool leaves a call with no recorded outcome. Close it for
	// replay on a detached copy; the durable transcript is untouched.
	closed, repair := seam.CloseOrphanedToolCalls(completed)
	if repair.Closed > 0 {
		log.Info("message: interrupted tool calls closed for replay", "decision_point", "context_assembly",
			"conversation_id", c.ConversationID, "interrupted_calls_closed", repair.Closed,
			"tool_names", repair.Tools, "reason", "host_exited_before_tool_result")
	}
	replay, dropped := seam.DropUnansweredStoppedTurns(closed)
	if dropped > 0 {
		log.Info("message: stopped turns without a reply left out of replay", "receipt", true,
			"decision_point", "context_assembly", "conversation_id", c.ConversationID, "stopped_turns_left_out", dropped)
	}
	transcript.Entries = replay
	return transcript, nil
}
