package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// appendWorkFrameTx appends the one work-owned journal event admitted by the
// wake contract. The origin and common owner are checked together, so a caller
// cannot redirect a queued event to another conversation or operation.
func appendWorkFrameTx(ctx context.Context, tx *ledger.WriteTx, workOriginID seam.OpaqueID, frame seam.ConversationFrame) (seam.ConversationFrame, error) {
	if err := validateWorkFrameOwnerTx(ctx, tx, workOriginID, frame); err != nil {
		return frame, err
	}
	if frame.SchemaVersion != seam.WorkQueuedSchema || frame.EventKey != "work.queued" {
		return frame, journalError(seam.CodeProtocolUnqualified, "work_frame_schema", "Only the canonical work.queued frame is admitted for a work origin.")
	}
	return appendCanonicalFrameTx(ctx, tx, frame, nil)
}

func validateWorkFrameOwnerTx(ctx context.Context, tx *ledger.WriteTx, workOriginID seam.OpaqueID, frame seam.ConversationFrame) error {
	if err := validateCanonicalFrame(frame); err != nil {
		return err
	}
	if workOriginID == "" {
		return journalError(seam.CodeProtocolUnqualified, "work_origin_missing", "The work origin is required for a work frame.")
	}
	var operationID, destinationID, registeredOrigin, ownerConversationID string
	err := tx.QueryRow(ctx, `SELECT w.operation_id,w.destination_conversation_id,o.work_origin_id,o.conversation_id
		FROM work_origins w JOIN conversation_frame_operations o ON o.operation_id=w.operation_id
		WHERE w.work_origin_id=? AND w.origin_kind='wake'`, string(workOriginID)).Scan(
		&operationID, &destinationID, &registeredOrigin, &ownerConversationID)
	if errors.Is(err, sql.ErrNoRows) {
		return journalError(seam.CodeConversationMissing, "work_frame_owner_missing", "The work frame owner is unavailable.")
	}
	if err != nil {
		return err
	}
	if registeredOrigin != string(workOriginID) || ownerConversationID != destinationID || operationID != string(frame.OperationID) || destinationID != string(frame.ConversationID) {
		return journalError(seam.CodeProtocolUnqualified, "work_frame_owner_mismatch", "The work frame does not match its durable origin and destination.")
	}
	return nil
}

// appendCanonicalFrameTx owns the shared bounded journal write after the
// caller has authenticated its operation owner and any domain-specific guards.
// It deliberately checks the replay row before allocating a sequence or ID.
func appendCanonicalFrameTx(ctx context.Context, tx *ledger.WriteTx, frame seam.ConversationFrame, beforeInsert func() error, fileManagers ...*TranscriptFiles) (seam.ConversationFrame, error) {
	if err := validateCanonicalFrame(frame); err != nil {
		return frame, err
	}
	existing, err := scanFrame(tx.QueryRow(ctx, `SELECT frame_id,conversation_id,conversation_sequence,operation_id,schema_version,event_key,payload_json,created_at FROM conversation_frames WHERE operation_id=? AND event_key=?`, frame.OperationID, frame.EventKey))
	if err == nil {
		if existing.SchemaVersion != frame.SchemaVersion {
			return frame, journalError(seam.CodeConversationActionConflict, "frame_identity_conflict", "A frame identity was reused with different content.")
		}
		canonicalPayload := existing.Payload
		if existing.EventKey == "result" {
			var files *TranscriptFiles
			if len(fileManagers) > 0 {
				files = fileManagers[0]
			}
			if files != nil {
				ref, refErr := readTranscriptRef(ctx, tx, string(existing.ConversationID), "result", string(existing.OperationID))
				if refErr != nil {
					return frame, fmt.Errorf("load canonical result reference %s: %w", existing.OperationID, refErr)
				}
				canonicalPayload, err = files.ReadEntry(ctx, string(existing.ConversationID), ref)
				if err != nil {
					return frame, fmt.Errorf("load canonical result body %s: %w", existing.OperationID, err)
				}
			} else if err = requireFileRefManagerWhenReferenced(ctx, tx, string(existing.ConversationID), "result", string(existing.OperationID), nil); err != nil {
				return frame, err
			}
		}
		if string(canonicalPayload) != string(frame.Payload) {
			return frame, journalError(seam.CodeConversationActionConflict, "frame_identity_conflict", "A frame identity was reused with different content.")
		}
		existing.Payload = canonicalPayload
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return frame, err
	}
	if beforeInsert != nil {
		if err := beforeInsert(); err != nil {
			return frame, err
		}
	}
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(conversation_sequence),0)+1 FROM conversation_frames WHERE conversation_id=?`, frame.ConversationID).Scan(&frame.ConversationSequence); err != nil {
		return frame, err
	}
	frame.FrameID = seam.NewOpaqueID()
	if frame.CreatedAt.IsZero() {
		frame.CreatedAt = time.Now().UTC()
	}
	if _, err := tx.Exec(ctx, `INSERT INTO conversation_frames(frame_id,conversation_id,conversation_sequence,operation_id,schema_version,event_key,payload_json,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		frame.FrameID, frame.ConversationID, frame.ConversationSequence, frame.OperationID, frame.SchemaVersion, frame.EventKey, string(frame.Payload), frame.CreatedAt.Format(time.RFC3339Nano)); err != nil {
		return frame, err
	}
	if frame.SchemaVersion == seam.SchemaHostPromptMetadata {
		return frame, nil
	}
	_, err = tx.Exec(ctx, `INSERT INTO frame_deliveries(attachment_id,frame_id)
		SELECT a.attachment_id,? FROM conversation_attachments a JOIN surface_endpoints e ON e.endpoint_id=a.endpoint_id
		WHERE a.conversation_id=? AND a.closed=0 AND e.closed=0 AND a.endpoint_generation=e.endpoint_generation`, frame.FrameID, frame.ConversationID)
	return frame, err
}

func validateCanonicalFrame(frame seam.ConversationFrame) error {
	if frame.OperationID == "" || frame.ConversationID == "" || frame.EventKey == "" || !json.Valid(frame.Payload) || len(frame.Payload) > maxJournalPayload {
		return journalError(seam.CodeProtocolUnqualified, "invalid_frame", "The canonical frame is missing identity, malformed, or exceeds the durable size limit.")
	}
	return nil
}
