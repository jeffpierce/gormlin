package message

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// logContinuationDecision is the one record of how the next native turn
// continues: the conversation, the thread chosen (or, for an import, the
// recorded thread that was not used), where that thread's line was found, the
// outcome of the turn that committed the head, and the decision's exact
// reason.
func logContinuationDecision(log *slog.Logger, history seam.Transcript, decision seam.ContinuationDecision) {
	attrs := []any{"conversation_id", history.Conversation.ConversationID, "mode", decision.Mode, "reason", decision.Reason,
		"source_head", decision.SourceHead, "source_generation", decision.SourceGeneration, "source_receipt", decision.SourceReceipt,
		"history_count", len(history.Entries), "previous_outcome", previousTurnOutcome(history)}
	if decision.Session != nil {
		attrs = append(attrs, "thread_id", decision.Session.ProviderSessionID, "turn_id", decision.Session.ProviderTurnID)
	}
	found := "none"
	if snapshot := history.Continuation; snapshot != nil {
		if rec := snapshot.Receipt; rec != nil {
			found = "head"
			attrs = append(attrs, "recorded_receipt", rec.ReceiptID, "recorded_outcome", rec.Outcome)
			if rec.ProviderSession != nil {
				attrs = append(attrs, "recorded_thread_id", rec.ProviderSession.ProviderSessionID, "recorded_turn_id", rec.ProviderSession.ProviderTurnID)
			}
		}
		if source := snapshot.ThreadSource; source != nil && snapshot.Receipt != nil {
			found = "earlier_line"
			attrs = append(attrs, "thread_line_head", source.HeadID, "thread_line_generation", source.Generation,
				"later_heads", len(source.Later), "later_heads_without_line", laterWithoutLine(source))
		}
		if len(snapshot.Pending) > 0 {
			attrs = append(attrs, "pending_attempts", len(snapshot.Pending), "pending_effect", "the thread is continued; an unsettled earlier attempt is not a reason to import")
		}
	}
	attrs = append(attrs, "thread_found", found)
	if decision.Mode == seam.ContinuationImport {
		attrs = append(attrs, "import_reason", decision.Reason)
	}
	log.Info("message: native continuation selected", attrs...)
}

// previousTurnOutcome is the outcome of the turn that committed the head, or
// "none" when the conversation has no committed turn.
func previousTurnOutcome(history seam.Transcript) string {
	if n := len(history.Entries); n > 0 {
		if outcome := history.Entries[n-1].Outcome; outcome != "" {
			return string(outcome)
		}
		return "unrecorded"
	}
	return "none"
}

func laterWithoutLine(source *seam.ContinuationThreadSource) int {
	n := 0
	for _, later := range source.Later {
		if !later.NativeLine {
			n++
		}
	}
	return n
}
