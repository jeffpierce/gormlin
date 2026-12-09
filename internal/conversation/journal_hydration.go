package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Hydration reads one durable transcript snapshot and the delivery prefix.
// Capture the delivery fence before reading the transcript so a later
// terminal frame cannot disappear between hydration and replay.
func (s *Store) HydrateConversation(ctx context.Context, request seam.ConversationHydrateRequest) (seam.ConversationHydration, error) {
	var out seam.ConversationHydration
	began := time.Now()
	coord := request.AttachmentCoordinate
	attachment, err := historyAttachment(coord.Endpoint, coord.ConversationID, "")
	if err != nil {
		return out, err
	}
	out.Attachment = attachment
	if !request.PagedHistory {
		conversationLogger(s.log).Info("conversation hydration refresh required", "module", "conversation",
			"conversation_id", attachment.ConversationID, "cause", "history_refresh_required")
		return out, historyRefreshRequired()
	}
	frames, through := snapshotJournalFrames(string(attachment.ConversationID))
	out.SnapshotSequence = through
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return out, err
	}
	snapshot, err := files.captureHistory(ctx, attachment, historyCursor{}, frames, false)
	if err != nil {
		return out, err
	}
	out.Transcript.Conversation = seam.Conversation{
		ConversationID: snapshot.coordinate.ConversationID, StandingAgentID: snapshot.coordinate.StandingAgentID,
		HeadID: snapshot.coordinate.HeadID, Generation: snapshot.coordinate.Generation,
	}
	page, err := s.historyPage(attachment.ConversationID, snapshot)
	if err != nil {
		return out, err
	}
	out.PendingFrames = snapshot.pending
	out.History = &page
	transcriptMS := time.Since(began).Milliseconds()

	if !request.SkipModelChoice {
		preference := s.readAgentModelPreference(ctx, coord.Endpoint, attachment.ConversationID)
		choice, err := readModelChoice(ctx, attachment.ConversationID, preference, s.log)
		if err != nil {
			return out, err
		}
		out.ModelChoice = &choice
		s.log.Debug("conversation.model_choice.hydrated", "module", "conversation", "conversation_id", attachment.ConversationID,
			"source", choice.Source, "revision", choice.Revision)
	}
	out.Dispatches, err = dispatchStates(ctx, coord)
	if err != nil {
		return out, err
	}
	s.log.Debug("conversation.hydrated", "module", "conversation", "conversation_id", attachment.ConversationID,
		"attachment_id", attachment.AttachmentID, "snapshot_sequence", out.SnapshotSequence, "pending_frames", len(out.PendingFrames),
		"generation", out.Transcript.Conversation.Generation, "unresolved_dispatches", len(out.Dispatches),
		"paged_history", request.PagedHistory, "history_items", len(page.Items), "has_older", page.OlderCursor != "",
		"model_choice_deferred", request.SkipModelChoice, "transcript_ms", transcriptMS, "total_ms", time.Since(began).Milliseconds())
	return out, nil
}

// applyLegacyHistory projects v1 hydration fixtures. Runtime hydration requires paging.
func applyLegacyHistory(out *seam.ConversationHydration, page seam.ConversationHistoryPage) {
	liveResults := make(map[seam.OpaqueID]bool)
	for _, frame := range out.PendingFrames {
		if frame.EventKey == "result" {
			liveResults[frame.OperationID] = true
		}
	}
	var historical []seam.ConversationFrame
	for _, item := range page.Items {
		out.Transcript.Entries = append(out.Transcript.Entries, item.Entries...)
		for _, frame := range item.TerminalFrames {
			if !liveResults[frame.OperationID] {
				historical = append(historical, frame)
			}
		}
	}
	out.PendingFrames = append(historical, out.PendingFrames...)
}
