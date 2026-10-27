package conversation

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Hydration pairs one committed transcript with its delivery watermark in a
// single snapshot. Completed operations are not replayed over saved messages.
func (s *Store) HydrateConversation(ctx context.Context, coord seam.AttachmentCoordinate) (seam.ConversationHydration, error) {
	var out seam.ConversationHydration
	var err error
	out.Attachment, err = validateAttachmentTx(ctx, nil, coord)
	if err != nil {
		return out, err
	}
	transcript, err := loadTranscriptTx(ctx, nil, string(coord.ConversationID), s.transcriptFiles)
	if err != nil {
		return out, err
	}
	out.Transcript, err = transcriptToSeam(transcript)
	if err != nil {
		return out, err
	}
	out.SnapshotSequence = journalLatestSequence(string(coord.ConversationID))
	preference := s.readAgentModelPreference(ctx, coord.Endpoint, coord.ConversationID)
	choice, err := readModelChoiceTx(ctx, nil, coord.Endpoint.PrincipalID, coord.ConversationID, preference, s.log)
	if err != nil {
		return out, err
	}
	out.ModelChoice = &choice
	// Bound hydration explicitly; no silent truncation of an unfinished run.
	out.PendingFrames, err = readFramesTx(ctx, nil, coord.ConversationID, 0, 10000, true)
	if err != nil {
		return out, err
	}
	if err := hydrateResultFramesFromReader(ctx, nil, s.transcriptFiles, out.PendingFrames); err != nil {
		return out, err
	}
	out.Dispatches, err = dispatchStatesTx(ctx, nil, coord)
	if err != nil {
		return out, err
	}
	s.log.Debug("conversation.model_choice.hydrated", "module", "conversation", "conversation_id", coord.ConversationID,
		"source", choice.Source, "revision", choice.Revision)
	s.log.Debug("conversation.hydrated", "module", "conversation", "conversation_id", coord.ConversationID,
		"attachment_id", coord.AttachmentID, "snapshot_sequence", out.SnapshotSequence, "pending_frames", len(out.PendingFrames),
		"generation", out.Transcript.Conversation.Generation, "unresolved_dispatches", len(out.Dispatches))
	return out, nil
}
