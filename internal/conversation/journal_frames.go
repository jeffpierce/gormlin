package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxJournalPayload = 8 << 20

// AppendFrame keeps one stream frame of an in-process operation. Frames are
// in memory only; the committed result is the line in the transcript file.
func (s *Store) AppendFrame(ctx context.Context, frame seam.ConversationFrame) (seam.ConversationFrame, error) {
	out, err := appendFrameTx(ctx, nil, frame, s.transcriptFiles)
	if err != nil {
		return out, err
	}
	s.log.Debug("conversation.frame.kept", "module", "conversation", "operation_id", out.OperationID,
		"conversation_id", out.ConversationID, "frame_id", out.FrameID, "conversation_sequence", out.ConversationSequence,
		"schema", out.SchemaVersion, "bytes", len(out.Payload))
	return out, nil
}

func appendFrameTx(ctx context.Context, tx *ledger.WriteTx, frame seam.ConversationFrame, _ ...*TranscriptFiles) (seam.ConversationFrame, error) {
	if err := validateCanonicalFrame(frame); err != nil {
		return frame, err
	}
	intent, ok := dispatchIntentFor(string(frame.OperationID))
	if !ok {
		return frame, journalError(seam.CodeProtocolUnqualified, "frame_operation_unknown", "The frame names an operation this process did not accept.")
	}
	if intent.ConversationID != string(frame.ConversationID) {
		return frame, journalError(seam.CodeProtocolUnqualified, "frame_owner_mismatch", "Frame conversation does not match the accepted operation.")
	}
	// Replaying an identical frame returns the stored one.
	for _, existing := range journalFramesAfter(string(frame.ConversationID), 0) {
		if existing.OperationID == frame.OperationID && existing.EventKey == frame.EventKey {
			if existing.SchemaVersion != frame.SchemaVersion || string(existing.Payload) != string(frame.Payload) {
				return frame, journalError(seam.CodeConversationActionConflict, "frame_identity_conflict", "A frame identity was reused with different content.")
			}
			return existing, nil
		}
	}
	if err := guardOriginalDispatchTx(ctx, tx, string(frame.OperationID)); err != nil {
		return frame, err
	}
	if frame.EventKey == "result" {
		if err := validateTerminalFrameTx(ctx, tx, frame); err != nil {
			return frame, err
		}
	}
	if frame.SchemaVersion == seam.SchemaOrphanReleased {
		if err := validateOrphanReleaseFrameTx(ctx, nil, frame); err != nil {
			return frame, err
		}
	}
	if frame.SchemaVersion == seam.SchemaNativeOrphanAbandoned {
		if err := validateNativeOrphanFrameTx(ctx, nil, frame); err != nil {
			return frame, err
		}
	}
	return storeJournalFrame(frame)
}

type frameScanner interface{ Scan(...any) error }

func scanFrame(row frameScanner) (seam.ConversationFrame, error) {
	var frame seam.ConversationFrame
	return frame, fmt.Errorf("frames are in process only and are not scanned from rows")
}

func readFramesTx(ctx context.Context, tx *ledger.ReadTx, conversationID seam.OpaqueID, after int64, limit int, pending bool) ([]seam.ConversationFrame, error) {
	frames, _, hasMore, err := readFramesPageTx(ctx, tx, conversationID, after, limit, pending)
	if err == nil && hasMore {
		return nil, journalError(seam.CodeProtocolUnqualified, "hydration_frame_limit", "Pending frame history exceeds the hydration limit; paginated recovery is required.")
	}
	return frames, err
}

// readFramesPageTx pages the conversation's in-process frames. Pending frames
// exclude operations whose pair is already in the transcript: a committed
// pair keeps only its terminal evidence, so replaying stream frames cannot
// project a second user/assistant pair over the transcript.
func readFramesPageTx(_ context.Context, _ *ledger.ReadTx, conversationID seam.OpaqueID, after int64, limit int, pending bool) ([]seam.ConversationFrame, int64, bool, error) {
	all := journalFramesAfter(string(conversationID), after)
	var frames []seam.ConversationFrame
	for _, f := range all {
		if pending {
			in, known := dispatchIntentFor(string(f.OperationID))
			if known && (in.State == "completed" || in.State == "recovered_completed") {
				continue
			}
			if known && in.PairCommitted && f.EventKey != "result" && f.EventKey != "error" {
				continue
			}
		}
		frames = append(frames, f)
		if len(frames) > limit {
			break
		}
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
	attachment, err := validateAttachmentTx(ctx, nil, coord)
	if err != nil {
		return out, err
	}
	out.Attachment = attachment
	frames, through, hasMore, err := readFramesPageTx(ctx, nil, coord.ConversationID, after, limit, false)
	if err != nil {
		return out, err
	}
	out.Frames = frames
	out.HasMore, out.ThroughSequence = hasMore, through
	s.log.Debug("conversation.frames.read", "module", "conversation", "conversation_id", coord.ConversationID,
		"attachment_id", coord.AttachmentID, "after_sequence", after, "through_sequence", out.ThroughSequence,
		"count", len(frames), "has_more", out.HasMore)
	return out, nil
}

// AcknowledgeFrames validates an attachment's acknowledgement against the
// in-process frame sequence. The watermark itself belongs to the attachment.
func (s *Store) AcknowledgeFrames(ctx context.Context, coord seam.AttachmentCoordinate, through int64) error {
	if through < 0 {
		return journalError(seam.CodeProtocolUnqualified, "invalid_ack", "Acknowledgement sequence must be nonnegative.")
	}
	attachment, err := validateAttachmentTx(ctx, nil, coord)
	if err != nil {
		return err
	}
	if through > journalLatestSequence(string(coord.ConversationID)) {
		return journalError(seam.CodeProtocolUnqualified, "ack_ahead", "Acknowledgement is ahead of the frame sequence.")
	}
	if through <= attachment.AcknowledgedSequence {
		return nil
	}
	if err := recordAttachmentAcknowledgement(ctx, coord, through); err != nil {
		return err
	}
	s.log.Debug("conversation.frames.acknowledged", "module", "conversation", "conversation_id", coord.ConversationID,
		"attachment_id", coord.AttachmentID, "previous_sequence", attachment.AcknowledgedSequence, "through_sequence", through)
	return nil
}
