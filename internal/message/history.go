package message

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// loadDispatchHistory reads one durable snapshot of the accepted conversation.
// The owning dispatch worker keeps this snapshot through all tool
// continuations; it never reloads newer history into an existing turn.
//
// rebase: when the head moved after the message was accepted (something else
// landed first), the message is sent on the current head, after what landed:
// cmd moves to the observed head and generation, so the reply commits on top
// of it (S3-31, ruling gormlin:199). A policy restore passes false: its
// prepared request was built on the exact accepted history.
func (a *Authority) loadDispatchHistory(ctx context.Context, cmd *seam.SendCommand, rebase bool, log *slog.Logger) (seam.Transcript, *seam.TypedError) {
	transcript, err := a.readDispatchTranscript(ctx, cmd, log)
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
	// The reply commits at exactly cmd's generation (commitPairCore returns
	// StaleGenerationError otherwise), so a rebase moves cmd with the history.
	c := transcript.Conversation
	moved := c.HeadID != cmd.ConversationHeadID || c.Generation != cmd.ExpectedConversationGeneration
	owner := c.ConversationID == cmd.ConversationID && c.StandingAgentID == cmd.StandingAgentID
	if moved && owner && rebase {
		log.Info("message: conversation moved before dispatch; sending on the current head", "receipt", true, "decision_point", "context_assembly",
			"conversation_id", cmd.ConversationID, "command_id", cmd.CommandID,
			"old_head", cmd.ConversationHeadID, "new_head", c.HeadID,
			"old_generation", cmd.ExpectedConversationGeneration, "new_generation", c.Generation,
			"effect", "the message is sent after what landed and its reply is saved on the current head")
		cmd.ConversationHeadID, cmd.ExpectedConversationGeneration = c.HeadID, c.Generation
		cmd.Causal.ConversationHeadID = c.HeadID
		moved = false
	}
	reason := "generation_mismatch"
	if !owner {
		reason = "owner_mismatch"
	}
	if moved || !owner {
		log.Warn("message: history snapshot rejected before dispatch", "receipt", true,
			"effect", "the turn did not start and nothing was charged", "decision_point", "context_assembly",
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
	replayed, excluded, repair, stopped := replayHistory(transcript)
	recoveryAttempts, recoveryBytes, recoveryTruncated := 0, 0, false
	if transcript.Recovery != nil {
		recoveryAttempts = transcript.Recovery.AttemptCount
		recoveryBytes = len(transcript.Recovery.Text)
		recoveryTruncated = transcript.Recovery.Truncated
	}
	log.Info("message: history snapshot ready", "decision_point", "context_assembly",
		"conversation_id", c.ConversationID, "conversation_head_id", c.HeadID,
		"conversation_generation", c.Generation, "history_entries", len(transcript.Entries)-excluded,
		"excluded_entries", excluded, "history_floor", transcript.HistoryFloor, "execution_mode", cmd.ExecutionMode,
		"recovery_attempts", recoveryAttempts, "recovery_bytes", recoveryBytes,
		"recovery_truncated", recoveryTruncated)
	// A crash mid-tool leaves a call with no recorded outcome. Close it for
	// replay on a detached copy; the durable transcript is untouched.
	if repair.Closed > 0 {
		log.Info("message: interrupted tool calls closed for replay", "decision_point", "context_assembly",
			"conversation_id", c.ConversationID, "interrupted_calls_closed", repair.Closed,
			"tool_names", repair.Tools, "reason", "host_exited_before_tool_result")
	}
	if stopped > 0 {
		log.Info("message: stopped turns without a reply kept with a stop marker", "receipt", true,
			"decision_point", "context_assembly", "conversation_id", c.ConversationID, "stopped_turns_marked", stopped,
			"effect", "the operator's stopped messages reach the model, each closed by the host's stop marker")
	}
	return replayed, nil
}
