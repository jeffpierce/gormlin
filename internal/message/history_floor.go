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
	return savedHistoryFloor(conversationID, cp, err)
}

func savedHistoryFloor(conversationID seam.OpaqueID, cp *seam.ContextCheckpoint, err error) (int, seam.OpaqueID, string) {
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
	transcript, err := a.readHistoryAtFloor(ctx, cmd.ConversationID, cmd.ExecutionMode, floor)
	outcome := "ok"
	if err != nil {
		outcome = "refused"
	}
	decision := "after_saved_summary"
	if floor == 0 {
		decision = "whole_transcript"
	}
	log.Info("message: history read", "receipt", true, "decision_point", "context_assembly",
		"conversation_id", cmd.ConversationID, "decision", decision, "floor_generation", floor,
		"checkpoint_id", checkpointID, "cause", cause, "outcome", outcome, "entries_read", len(transcript.Entries),
		"head_generation", transcript.Conversation.Generation, "elapsed_ms", time.Since(began).Milliseconds())
	return transcript, err
}

// ensureHistoryFloor fills the missing generations if the summary actually
// used by the request covers less than the summary used at dispatch. The
// range reader pins the accepted head before opening any body.
func (a *Authority) ensureHistoryFloor(ctx context.Context, job *dispatchJob, req *seam.DispatchRequest, cp *seam.ContextCheckpoint, why string) error {
	if contextplan.HistoryFloorCovered(req.History, cp) {
		return nil
	}
	floor := req.History.HistoryFloor
	if reader, ok := a.store.(dispatchHistoryRangeReader); ok {
		filled, err := a.fillHistoryFloor(ctx, job, req.History, reader, cp, why)
		if err == nil {
			req.History = filled
		}
		return err
	}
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

func (a *Authority) readHistoryAtFloor(ctx context.Context, id seam.OpaqueID, mode seam.ExecutionMode, floor int) (seam.Transcript, error) {
	if reader, ok := a.store.(interface {
		LoadOrdinaryDispatchTranscript(context.Context, seam.OpaqueID, int) (seam.Transcript, error)
	}); ok && mode == seam.ExecutionModeOrdinary {
		return reader.LoadOrdinaryDispatchTranscript(ctx, id, floor)
	}
	if reader, ok := a.store.(seam.TranscriptAfterReader); ok && floor > 0 {
		return reader.LoadTranscriptAfter(ctx, id, floor)
	}
	return a.store.LoadTranscript(ctx, id)
}

type dispatchHistoryRangeReader interface {
	LoadTranscriptRange(context.Context, seam.Conversation, int, int) ([]seam.TranscriptEntry, error)
}

func (a *Authority) fillHistoryFloor(ctx context.Context, job *dispatchJob, history seam.Transcript,
	reader dispatchHistoryRangeReader, cp *seam.ContextCheckpoint, why string) (seam.Transcript, error) {
	nextFloor := 0
	var checkpointID seam.OpaqueID
	if cp != nil && contextsummary.Read(cp.Method, cp.Summary).Usable() {
		nextFloor, checkpointID = max(0, cp.CoveredGeneration), cp.ID
	}
	originalFloor := history.HistoryFloor
	if cached := job.fullHistory; cached != nil && cached.Conversation == history.Conversation && cached.HistoryFloor < history.HistoryFloor {
		history.Entries, history.HistoryFloor = cached.Entries, cached.HistoryFloor
	}
	if contextplan.HistoryFloorCovered(history, cp) {
		return history, nil
	}
	first := max(1, nextFloor)
	last := min(history.HistoryFloor, history.Conversation.Generation) - 1
	read := 0
	if first <= last {
		prefix, err := reader.LoadTranscriptRange(ctx, history.Conversation, first, last)
		if err != nil {
			return history, err
		}
		if len(prefix) != last-first+1 {
			return history, contextplan.ErrHistoryBelowFloor
		}
		for i, entry := range prefix {
			if entry.ConversationGeneration != first+i {
				return history, contextplan.ErrHistoryBelowFloor
			}
		}
		read = len(prefix)
		replayed, _, _, _ := replayHistory(seam.Transcript{Entries: prefix})
		history.Entries = append(replayed.Entries, history.Entries...)
	}
	history.HistoryFloor = nextFloor
	if !contextplan.HistoryFloorCovered(history, cp) {
		return history, contextplan.ErrHistoryBelowFloor
	}
	job.fullHistory = &history
	a.log.Warn("message: missing history range filled", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, "conversation_id", history.Conversation.ConversationID,
		"floor_generation", originalFloor, "checkpoint_id", checkpointID, "checkpoint_covered_generation", nextFloor,
		"requested_first_generation", first, "requested_last_generation", last, "entries_read", read, "cause", why)
	return history, nil
}
