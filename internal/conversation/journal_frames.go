package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxJournalPayload = 8 << 20

func (s *Store) AppendFrame(ctx context.Context, frame seam.ConversationFrame) (seam.ConversationFrame, error) {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return frame, err
	}
	defer tx.Rollback()
	out, err := appendFrameTx(ctx, tx, frame, s.transcriptFiles)
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	s.log.Debug("conversation.frame.persisted", "module", "conversation", "operation_id", out.OperationID,
		"conversation_id", out.ConversationID, "frame_id", out.FrameID, "conversation_sequence", out.ConversationSequence,
		"schema", out.SchemaVersion, "bytes", len(out.Payload))
	return out, nil
}

func appendFrameTx(ctx context.Context, tx *ledger.WriteTx, frame seam.ConversationFrame, fileManagers ...*TranscriptFiles) (seam.ConversationFrame, error) {
	if err := validateCanonicalFrame(frame); err != nil {
		return frame, err
	}
	var owner string
	if err := tx.QueryRow(ctx, `SELECT conversation_id FROM dispatch_intents WHERE operation_id=?`, frame.OperationID).Scan(&owner); err != nil {
		return frame, err
	}
	if owner != string(frame.ConversationID) {
		return frame, journalError(seam.CodeProtocolUnqualified, "frame_owner_mismatch", "Frame conversation does not match the accepted operation.")
	}
	return appendCanonicalFrameTx(ctx, tx, frame, func() error {
		if err := guardOriginalDispatchTx(ctx, tx, string(frame.OperationID)); err != nil {
			return err
		}
		if frame.EventKey == "result" {
			if err := validateTerminalFrameTx(ctx, tx, frame); err != nil {
				return err
			}
		}
		if frame.SchemaVersion == seam.SchemaOrphanReleased {
			if err := validateOrphanReleaseFrameTx(ctx, tx, frame); err != nil {
				return err
			}
		}
		if frame.SchemaVersion == seam.SchemaNativeOrphanAbandoned {
			if err := validateNativeOrphanFrameTx(ctx, tx, frame); err != nil {
				return err
			}
		}
		return nil
	}, fileManagers...)
}

type frameScanner interface{ Scan(...any) error }

func scanFrame(row frameScanner) (seam.ConversationFrame, error) {
	var frame seam.ConversationFrame
	var body, created string
	err := row.Scan(&frame.FrameID, &frame.ConversationID, &frame.ConversationSequence, &frame.OperationID, &frame.SchemaVersion, &frame.EventKey, &body, &created)
	if err != nil {
		return frame, err
	}
	frame.Payload = json.RawMessage(body)
	frame.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	return frame, err
}

func readFramesTx(ctx context.Context, tx *ledger.ReadTx, conversationID seam.OpaqueID, after int64, limit int, pending bool) ([]seam.ConversationFrame, error) {
	frames, _, hasMore, err := readFramesPageTx(ctx, tx, conversationID, after, limit, pending)
	if err == nil && hasMore {
		return nil, journalError(seam.CodeProtocolUnqualified, "hydration_frame_limit", "Pending frame history exceeds the hydration limit; paginated recovery is required.")
	}
	return frames, err
}

func readFramesPageTx(ctx context.Context, tx *ledger.ReadTx, conversationID seam.OpaqueID, after int64, limit int, pending bool) ([]seam.ConversationFrame, int64, bool, error) {
	query := `SELECT f.frame_id,f.conversation_id,f.conversation_sequence,f.operation_id,f.schema_version,f.event_key,f.payload_json,f.created_at FROM conversation_frames f
		WHERE f.conversation_id=? AND f.conversation_sequence>?`
	if pending {
		query += ` AND NOT EXISTS(SELECT 1 FROM operations o WHERE o.operation_id=f.operation_id AND o.state='completed')`
		query += ` AND NOT EXISTS(SELECT 1 FROM dispatch_intents d WHERE d.operation_id=f.operation_id AND d.state='recovered_completed')`
		// A non-completed outcome may still have committed its partial
		// assistant message. Hydration already returns that durable pair, so
		// keep only terminal evidence for it; replaying accepted/stream frames
		// would project a second user/assistant pair over the transcript.
		query += ` AND (NOT EXISTS(SELECT 1 FROM operations o JOIN messages m
			ON m.message_id=o.message_id AND m.conversation_id=o.conversation_id AND m.role='assistant'
			WHERE o.operation_id=f.operation_id) OR f.event_key IN ('result','error'))`
	}
	query += ` ORDER BY f.conversation_sequence LIMIT ?`
	rows, err := tx.Query(ctx, query, conversationID, after, limit+1)
	if err != nil {
		return nil, after, false, err
	}
	defer rows.Close()
	frames := make([]seam.ConversationFrame, 0)
	for rows.Next() {
		frame, err := scanFrame(rows)
		if err != nil {
			return nil, after, false, err
		}
		frames = append(frames, frame)
	}
	if err := rows.Err(); err != nil {
		return nil, after, false, err
	}
	hasMore := len(frames) > limit
	if hasMore {
		frames = frames[:limit]
	}
	through := after
	if len(frames) > 0 {
		through = frames[len(frames)-1].ConversationSequence
	}
	visible := frames[:0]
	for _, frame := range frames {
		if frame.SchemaVersion == seam.SchemaHostPromptMetadata || frame.EventKey == "host-sent-keyframe" {
			continue
		}
		visible = append(visible, frame)
	}
	return visible, through, hasMore, nil
}

func (s *Store) ReadFrames(ctx context.Context, coord seam.AttachmentCoordinate, after int64, limit int) (seam.ConversationFramePage, error) {
	var out seam.ConversationFramePage
	if after < 0 || limit < 1 || limit > 100 {
		return out, journalError(seam.CodeProtocolUnqualified, "frame_page_bounds", "Frame page limit must be 1..100 and sequence must be nonnegative.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	out.Attachment, err = validateAttachmentTx(ctx, tx, coord)
	if err != nil {
		return out, err
	}
	frames, through, hasMore, err := readFramesPageTx(ctx, tx, coord.ConversationID, after, limit, false)
	if err != nil {
		return out, err
	}
	if err := hydrateResultFramesFromReader(ctx, tx, s.transcriptFiles, frames); err != nil {
		return out, err
	}
	out.Frames = frames
	out.HasMore, out.ThroughSequence = hasMore, through
	s.log.Debug("conversation.frames.read", "module", "conversation", "conversation_id", coord.ConversationID,
		"attachment_id", coord.AttachmentID, "after_sequence", after, "through_sequence", out.ThroughSequence,
		"count", len(frames), "has_more", out.HasMore)
	return out, nil
}

func (s *Store) AcknowledgeFrames(ctx context.Context, coord seam.AttachmentCoordinate, through int64) error {
	if through < 0 {
		return journalError(seam.CodeProtocolUnqualified, "invalid_ack", "Acknowledgement sequence must be nonnegative.")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	attachment, err := validateAttachmentTx(ctx, tx, coord)
	if err != nil {
		return err
	}
	var latest int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(conversation_sequence),0) FROM conversation_frames WHERE conversation_id=?`, coord.ConversationID).Scan(&latest); err != nil {
		return err
	}
	if through > latest {
		return journalError(seam.CodeProtocolUnqualified, "ack_ahead", "Acknowledgement is ahead of the durable frame sequence.")
	}
	if through <= attachment.AcknowledgedSequence {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE conversation_attachments SET acknowledged_sequence=? WHERE attachment_id=? AND attachment_revision=?`, through, coord.AttachmentID, coord.AttachmentRevision); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE frame_deliveries SET acknowledged=1,acknowledged_at=? WHERE attachment_id=? AND frame_id IN
		(SELECT frame_id FROM conversation_frames WHERE conversation_id=? AND conversation_sequence<=?)`, time.Now().UTC().Format(time.RFC3339Nano), coord.AttachmentID, coord.ConversationID, through); err != nil {
		return fmt.Errorf("ack frame delivery: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.log.Debug("conversation.frames.acknowledged", "module", "conversation", "conversation_id", coord.ConversationID,
		"attachment_id", coord.AttachmentID, "previous_sequence", attachment.AcknowledgedSequence, "through_sequence", through)
	return nil
}
