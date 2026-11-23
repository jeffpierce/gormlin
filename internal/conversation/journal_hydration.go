package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Hydration pairs one committed transcript with its delivery watermark in a
// single snapshot. Completed operations are not replayed over saved messages.
func (s *Store) HydrateConversation(ctx context.Context, coord seam.AttachmentCoordinate) (seam.ConversationHydration, error) {
	var out seam.ConversationHydration
	var err error
	began := time.Now()
	out.Attachment, err = validateAttachment(ctx, coord.AttachmentID)
	if err != nil {
		return out, err
	}
	transcript, err := loadTranscriptView(ctx, string(coord.ConversationID), s.transcriptFiles)
	if err != nil {
		return out, err
	}
	out.Transcript, err = transcriptToSeam(transcript)
	if err != nil {
		return out, err
	}
	transcriptMS := time.Since(began).Milliseconds()
	s.declareLegacyChildResults(&out.Transcript)
	out.SnapshotSequence = journalLatestSequence(string(coord.ConversationID))
	preference := s.readAgentModelPreference(ctx, coord.Endpoint, coord.ConversationID)
	choice, err := readModelChoice(ctx, coord.ConversationID, preference, s.log)
	if err != nil {
		return out, err
	}
	out.ModelChoice = &choice
	// Bound hydration explicitly; no silent truncation of an unfinished run.
	out.PendingFrames, err = readFrames(ctx, coord.ConversationID, 0, 10000, true)
	if err != nil {
		return out, err
	}
	unpaired, err := unpairedResultFrames(ctx, s.transcriptFiles, coord.ConversationID, out.PendingFrames)
	if err != nil {
		return out, err
	}
	out.PendingFrames = append(unpaired, out.PendingFrames...)
	if err := hydrateResultFramesFromReader(ctx, s.transcriptFiles, out.PendingFrames); err != nil {
		return out, err
	}
	out.Dispatches, err = dispatchStates(ctx, coord)
	if err != nil {
		return out, err
	}
	s.log.Debug("conversation.model_choice.hydrated", "module", "conversation", "conversation_id", coord.ConversationID,
		"source", choice.Source, "revision", choice.Revision)
	s.log.Debug("conversation.hydrated", "module", "conversation", "conversation_id", coord.ConversationID,
		"attachment_id", coord.AttachmentID, "snapshot_sequence", out.SnapshotSequence, "pending_frames", len(out.PendingFrames),
		"generation", out.Transcript.Conversation.Generation, "unresolved_dispatches", len(out.Dispatches),
		"transcript_messages", len(out.Transcript.Entries), "transcript_ms", transcriptMS, "total_ms", time.Since(began).Milliseconds())
	return out, nil
}
