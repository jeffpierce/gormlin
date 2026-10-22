package conversation

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Hydration pairs one committed transcript with its delivery watermark in a
// single snapshot. Completed operations are not replayed over saved messages.
func (s *Store) HydrateConversation(ctx context.Context, coord seam.AttachmentCoordinate) (seam.ConversationHydration, error) {
	var out seam.ConversationHydration
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	out.Attachment, err = validateAttachmentTx(ctx, tx, coord)
	if err != nil {
		return out, err
	}
	transcript, err := loadTranscriptTx(ctx, tx, string(coord.ConversationID))
	if err != nil {
		return out, err
	}
	if s.transcriptFiles != nil {
		if err := hydrateTranscriptMessagesFromReader(ctx, tx, s.transcriptFiles, &transcript); err != nil {
			return out, err
		}
	}
	out.Transcript, err = transcriptToSeam(transcript)
	if err != nil {
		return out, err
	}
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(conversation_sequence),0) FROM conversation_frames WHERE conversation_id=?`, coord.ConversationID).Scan(&out.SnapshotSequence); err != nil {
		return out, err
	}
	preference := s.readAgentModelPreference(ctx, coord.Endpoint, coord.ConversationID)
	choice, err := readModelChoiceTx(ctx, tx, coord.Endpoint.PrincipalID, coord.ConversationID, preference, s.log)
	if err != nil {
		return out, err
	}
	out.ModelChoice = &choice
	// Bound hydration explicitly; no silent truncation of an unfinished run.
	out.PendingFrames, err = readFramesTx(ctx, tx, coord.ConversationID, 0, 10000, true)
	if err != nil {
		return out, err
	}
	if len(out.PendingFrames) > 10000 {
		return out, journalError(seam.CodeProtocolUnqualified, "hydration_frame_limit", "Pending frame history exceeds the hydration limit; paginated recovery is required.")
	}
	if err := hydrateResultFramesFromReader(ctx, tx, s.transcriptFiles, out.PendingFrames); err != nil {
		return out, err
	}
	var committedPartials int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM operations o JOIN messages m
		ON m.message_id=o.message_id AND m.conversation_id=o.conversation_id AND m.role='assistant'
		WHERE o.conversation_id=? AND o.state<>'completed'`, coord.ConversationID).Scan(&committedPartials); err != nil {
		return out, err
	}
	out.Dispatches, err = dispatchStatesTx(ctx, tx, coord)
	if err != nil {
		return out, err
	}
	var legacy int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM operations o WHERE o.conversation_id=? AND o.state='completed'
		AND NOT EXISTS(SELECT 1 FROM dispatch_intents i WHERE i.operation_id=o.operation_id)`, coord.ConversationID).Scan(&legacy); err != nil {
		return out, err
	}
	out.LegacyTranscriptCoverage = legacy > 0
	s.log.Debug("conversation.model_choice.hydrated", "module", "conversation", "conversation_id", coord.ConversationID,
		"source", choice.Source, "revision", choice.Revision)
	s.log.Debug("conversation.hydrated", "module", "conversation", "conversation_id", coord.ConversationID,
		"attachment_id", coord.AttachmentID, "snapshot_sequence", out.SnapshotSequence, "pending_frames", len(out.PendingFrames),
		"committed_partial_operations", committedPartials,
		"generation", out.Transcript.Conversation.Generation, "legacy_coverage", out.LegacyTranscriptCoverage,
		"unresolved_dispatches", len(out.Dispatches))
	return out, nil
}
