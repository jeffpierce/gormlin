package message

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/contextsummary"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// historyFloor is the generation a turn of this conversation may start
// reading after: what the saved summary the next request starts from already
// covers. 0 means read every entry; cause says why (for the receipt).
func (a *Authority) historyFloor(ctx context.Context, conversationID seam.OpaqueID, mode seam.ExecutionMode) (int, seam.OpaqueID, string) {
	if mode == seam.ExecutionModeNativeAgent {
		return 0, "", "native_agent"
	}
	if _, ok := a.store.(seam.TranscriptAfterReader); !ok {
		return 0, "", "store_reads_whole_transcript"
	}
	cp, err := a.LatestContextCheckpoint(ctx, conversationID)
	switch {
	case err != nil:
		return 0, "", "saved_summary_unreadable: " + err.Error()
	case cp == nil:
		return 0, "", "no_saved_summary"
	case cp.ConversationID != "" && cp.ConversationID != conversationID:
		return 0, cp.ID, "saved_summary_other_conversation"
	case !contextsummary.Read(cp.Method, cp.Summary).Usable():
		return 0, cp.ID, "saved_summary_unusable"
	case cp.CoveredGeneration <= 0:
		return 0, cp.ID, "saved_summary_covers_nothing"
	}
	return cp.CoveredGeneration, cp.ID, ""
}

// readDispatchTranscript reads what this turn's request can use: the turns
// after the saved summary when there is one (gormlin_bugs:654; Jeff's rule,
// gormlin:153: never read a whole transcript to use part of it), else all.
func (a *Authority) readDispatchTranscript(ctx context.Context, cmd *seam.SendCommand, log *slog.Logger) (seam.Transcript, error) {
	began := time.Now()
	floor, checkpointID, cause := a.historyFloor(ctx, cmd.ConversationID, cmd.ExecutionMode)
	var transcript seam.Transcript
	var err error
	if floor > 0 {
		transcript, err = a.store.(seam.TranscriptAfterReader).LoadTranscriptAfter(ctx, cmd.ConversationID, floor)
	} else {
		transcript, err = a.store.LoadTranscript(ctx, cmd.ConversationID)
	}
	if err != nil {
		return transcript, err
	}
	decision := "after_saved_summary"
	if floor == 0 {
		decision = "whole_transcript"
	}
	log.Info("message: history read", "receipt", true, "decision_point", "context_assembly",
		"conversation_id", cmd.ConversationID, "decision", decision, "floor_generation", floor,
		"checkpoint_id", checkpointID, "cause", cause, "entries_read", len(transcript.Entries),
		"head_generation", transcript.Conversation.Generation, "elapsed_ms", time.Since(began).Milliseconds())
	return transcript, nil
}

// ensureHistoryFloor makes req's history complete for the summary this
// request applies (cp; nil when none). A history read after a summary that is
// not the one applied here is read again in full, once per turn, and the
// reason is logged as a warning: it is exactly the whole-transcript read this
// path exists to avoid. contextplan refuses an uncovered floor regardless.
func (a *Authority) ensureHistoryFloor(ctx context.Context, job *dispatchJob, req *seam.DispatchRequest, cp *seam.ContextCheckpoint, why string) error {
	if contextplan.HistoryFloorCovered(req.History, cp) {
		return nil
	}
	floor := req.History.HistoryFloor
	if job.fullHistory == nil || job.fullHistory.Conversation != req.History.Conversation {
		canonical, err := a.store.LoadTranscript(ctx, req.History.Conversation.ConversationID)
		if err != nil {
			return err
		}
		if canonical.Conversation != req.History.Conversation {
			return contextplan.ErrHistoryBelowFloor // the head moved under the turn; do not mix two histories
		}
		replayed, _, _, _ := replayHistory(canonical)
		replayed.Continuation, replayed.Recovery = req.History.Continuation, req.History.Recovery
		job.fullHistory = &replayed
	}
	covered := -1
	var checkpointID seam.OpaqueID
	if cp != nil {
		covered, checkpointID = cp.CoveredGeneration, cp.ID
	}
	a.log.Warn("message: history read again in full", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, "conversation_id", req.History.Conversation.ConversationID,
		"floor_generation", floor, "checkpoint_id", checkpointID, "checkpoint_covered_generation", covered,
		"cause", why, "entries", len(job.fullHistory.Entries),
		"effect", "this turn sends the history the summary in use needs; the whole transcript was read to get it")
	req.History = *job.fullHistory
	return nil
}
