package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Hydration reads the newest durable history groups and the current delivery
// prefix. The delivery fence is captured before the transcript read, so a
// later terminal frame cannot disappear between the snapshot and replay.
func (s *Store) HydrateConversation(ctx context.Context, coord seam.AttachmentCoordinate) (seam.ConversationHydration, error) {
	var out seam.ConversationHydration
	began := time.Now()
	attachment, err := historyAttachment(coord.Endpoint, coord.ConversationID, "")
	if err != nil {
		return out, err
	}
	out.Attachment = attachment
	frames, through := snapshotJournalFrames(string(attachment.ConversationID))
	out.SnapshotSequence = through
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return out, err
	}
	snapshot, err := files.captureHistory(ctx, attachment, historyCursor{}, frames)
	if err != nil {
		return out, err
	}
	out.Transcript = snapshot.coordinate
	out.History, err = s.historyPage(attachment.ConversationID, snapshot)
	if err != nil {
		return out, err
	}
	transcriptMS := time.Since(began).Milliseconds()

	preference := s.readAgentModelPreference(ctx, coord.Endpoint, attachment.ConversationID)
	choice, err := readModelChoice(ctx, attachment.ConversationID, preference, s.log)
	if err != nil {
		return out, err
	}
	out.ModelChoice = &choice
	out.PendingFrames = snapshot.pending
	if err := hydrateResultFramesFromReader(ctx, files, out.PendingFrames); err != nil {
		return out, err
	}
	out.Dispatches, err = dispatchStates(ctx, coord)
	if err != nil {
		return out, err
	}
	s.log.Debug("conversation.model_choice.hydrated", "module", "conversation", "conversation_id", attachment.ConversationID,
		"source", choice.Source, "revision", choice.Revision)
	s.log.Debug("conversation.hydrated", "module", "conversation", "conversation_id", attachment.ConversationID,
		"attachment_id", attachment.AttachmentID, "snapshot_sequence", out.SnapshotSequence, "pending_frames", len(out.PendingFrames),
		"generation", out.Transcript.Generation, "unresolved_dispatches", len(out.Dispatches),
		"history_items", len(out.History.Items), "has_older", out.History.OlderCursor != "", "transcript_ms", transcriptMS, "total_ms", time.Since(began).Milliseconds())
	return out, nil
}
