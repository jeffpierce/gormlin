package conversation

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// appendWorkFrameTx appends the one work-owned journal event admitted by the
// wake contract. The origin and the frame are checked together, so a caller
// cannot redirect a queued event to another conversation or operation.
func appendWorkFrameTx(ctx context.Context, workOriginID seam.OpaqueID, frame seam.ConversationFrame) (seam.ConversationFrame, error) {
	if err := validateWorkFrameOwnerTx(ctx, workOriginID, frame); err != nil {
		return frame, err
	}
	if frame.SchemaVersion != seam.WorkQueuedSchema || frame.EventKey != "work.queued" {
		return frame, journalError(seam.CodeProtocolUnqualified, "work_frame_schema", "Only the canonical work.queued frame is admitted for a work origin.")
	}
	return appendCanonicalFrameTx(ctx, frame, nil)
}

func validateWorkFrameOwnerTx(_ context.Context, workOriginID seam.OpaqueID, frame seam.ConversationFrame) error {
	if err := validateCanonicalFrame(frame); err != nil {
		return err
	}
	if workOriginID == "" {
		return journalError(seam.CodeProtocolUnqualified, "work_origin_missing", "The work origin is required for a work frame.")
	}
	work.mu.Lock()
	entry, ok := work.origins[workOriginID]
	work.mu.Unlock()
	if !ok || entry.origin.kind != "wake" {
		return journalError(seam.CodeConversationMissing, "work_frame_owner_missing", "The work frame owner is unavailable.")
	}
	if entry.origin.operationID != frame.OperationID || entry.origin.target.ConversationID != frame.ConversationID {
		return journalError(seam.CodeProtocolUnqualified, "work_frame_owner_mismatch", "The work frame does not match its origin and destination.")
	}
	return nil
}

// appendCanonicalFrameTx owns the shared bounded in-process frame write after
// the caller has authenticated its operation owner and any domain-specific
// guards. It checks for the replay first, before allocating a sequence or ID.
// beforeInsert runs only for a new frame. Frames live in the one frame store
// (frame_store.go); the durable transcript is written by the transcript owner.
// Attached surfaces read new frames by sequence past their watermark.
func appendCanonicalFrameTx(_ context.Context, frame seam.ConversationFrame, beforeInsert func() error, _ ...*TranscriptFiles) (seam.ConversationFrame, error) {
	if err := validateCanonicalFrame(frame); err != nil {
		return frame, err
	}
	if existing, replay := journalFrameFor(frame.OperationID, frame.EventKey); replay {
		return canonicalFrameReplay(existing, frame)
	}
	if beforeInsert != nil {
		if err := beforeInsert(); err != nil {
			return frame, err
		}
	}
	stored, err := storeJournalFrame(frame)
	if err != nil {
		if existing, replay := journalFrameFor(frame.OperationID, frame.EventKey); replay {
			return canonicalFrameReplay(existing, frame)
		}
		return frame, err
	}
	return stored, nil
}

// canonicalFrameReplay returns the stored frame for an identical replay and
// refuses a reused identity with different content.
func canonicalFrameReplay(existing, frame seam.ConversationFrame) (seam.ConversationFrame, error) {
	if existing.SchemaVersion != frame.SchemaVersion || string(existing.Payload) != string(frame.Payload) {
		slog.Warn("frame identity reused with different content", "module", "conversation",
			"operation_id", frame.OperationID, "event_key", frame.EventKey, "conversation_id", frame.ConversationID)
		return frame, journalError(seam.CodeConversationActionConflict, "frame_identity_conflict", "A frame identity was reused with different content.")
	}
	return existing, nil
}

func validateCanonicalFrame(frame seam.ConversationFrame) error {
	if frame.OperationID == "" || frame.ConversationID == "" || frame.EventKey == "" || !json.Valid(frame.Payload) || len(frame.Payload) > maxJournalPayload {
		return journalError(seam.CodeProtocolUnqualified, "invalid_frame", "The canonical frame is missing identity, malformed, or exceeds the durable size limit.")
	}
	return nil
}
