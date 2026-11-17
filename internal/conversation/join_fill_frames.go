package conversation

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Frames, attachments and the transcript reads the conversation's surfaces
// share. Frames are the one in-process store in frame_store.go; attachments
// are conv-native's live state; durable facts are transcript lines.

// closeAttachment closes the attachment as it is now and returns it. One that
// is already closed, or that this process no longer holds, is already closed:
// it is returned as it is, with no error.
func closeAttachment(ctx context.Context, id seam.OpaqueID) (seam.ConversationAttachment, error) {
	current, ok := liveAttachmentByID(id)
	if !ok {
		slog.Debug("attachment close applied", "module", "conversation", "attachment_id", id, "decision", "already_closed",
			"cause", "attachment_not_held_in_process")
		return seam.ConversationAttachment{AttachmentID: id, Closed: true}, nil
	}
	release, err := acquireChoiceTransaction(ctx, current.ConversationID)
	if err != nil {
		return seam.ConversationAttachment{}, err
	}
	defer release()
	live.mu.Lock()
	a, ok := live.attachments[id]
	if !ok {
		live.mu.Unlock()
		slog.Debug("attachment close applied", "module", "conversation", "attachment_id", id, "decision", "already_closed",
			"cause", "attachment_dropped_while_waiting")
		return seam.ConversationAttachment{AttachmentID: id, ConversationID: current.ConversationID, Closed: true}, nil
	}
	if err := ctx.Err(); err != nil {
		live.mu.Unlock()
		return seam.ConversationAttachment{}, err
	}
	if a.Closed {
		closed := *a
		live.mu.Unlock()
		slog.Debug("attachment close applied", "module", "conversation", "attachment_id", id, "decision", "already_closed",
			"cause", "attachment_closed_earlier", "conversation_id", closed.ConversationID)
		return closed, nil
	}
	a.Closed, a.Revision = true, a.Revision+1
	closed := *a
	live.mu.Unlock()
	slog.Debug("attachment closed", "module", "conversation", "attachment_id", id, "revision", closed.Revision, "conversation_id", closed.ConversationID)
	return closed, nil
}

// recordAttachmentAcknowledgement keeps the attachment's delivered watermark.
// An attachment this process no longer holds has no watermark to keep, so the
// acknowledgement is answered as recorded.
func recordAttachmentAcknowledgement(_ context.Context, coord seam.AttachmentCoordinate, through int64) error {
	if !liveAcknowledgeAttachment(coord.AttachmentID, coord.AttachmentRevision, through) {
		slog.Debug("attachment acknowledgement applied", "module", "conversation", "attachment_id", coord.AttachmentID,
			"conversation_id", coord.ConversationID, "through", through, "decision", "nothing_to_keep",
			"cause", "attachment_not_held_in_process")
	}
	return nil
}

// completedHeadReceiptAt reads the native session the completed native turn
// that committed headID left: the last native_session fact line of the
// conversation, when it names that head (native_session_fact.go). found is
// false when the head's lines carry none: the head was committed by a stopped
// turn or another route, or before native session lines were written. A
// session of an earlier head is never returned for a later one, because
// resuming it would drop the turns committed since.
func completedHeadReceiptAt(ctx context.Context, conversationID, headID string, fileSets ...*TranscriptFiles) (nativeSessionFact, bool, error) {
	files, err := settledFiles(fileSets...)
	if err != nil {
		return nativeSessionFact{}, false, err
	}
	heads, err := headHistory(ctx, files, seam.OpaqueID(conversationID))
	if err != nil {
		return nativeSessionFact{}, false, err
	}
	var generation int64 = -1
	for _, head := range heads {
		if head.HeadID == headID {
			generation = head.Generation
		}
	}
	if generation < 0 {
		return nativeSessionFact{}, false, nil
	}
	facts, err := files.FactHistory(ctx, conversationID, factNativeSession)
	if err != nil {
		return nativeSessionFact{}, false, err
	}
	for i := len(facts) - 1; i >= 0; i-- {
		var fact nativeSessionFact
		if err := json.Unmarshal(facts[i], &fact); err != nil {
			return fact, false, err
		}
		if fact.HeadID == headID && fact.Generation == generation {
			return fact, true, nil
		}
	}
	return nativeSessionFact{}, false, nil
}

// joinOperationStreamFrames: the retained stream-event payloads of an
// operation, in sequence order.
func joinOperationStreamFrames(_ context.Context, operationID seam.OpaqueID) ([][]byte, error) {
	list := operationFrames(operationID, seam.SchemaStreamEvent)
	out := make([][]byte, len(list))
	for i, f := range list {
		out[i] = f.Payload
	}
	return out, nil
}

// discordFramesHead is the conversation's newest frame sequence.
func discordFramesHead(_ context.Context, conversation seam.OpaqueID) (int64, error) {
	return journalLatestSequence(string(conversation)), nil
}

// readDiscordFrames returns up to limit frames of the conversation after the
// given sequence, result bodies read from the transcript file.
func readDiscordFrames(ctx context.Context, conversation seam.OpaqueID, after int64, limit int) ([]seam.ConversationFrame, error) {
	list := journalFramesAfter(string(conversation), after)
	if len(list) > limit {
		list = list[:limit]
	}
	files, err := settledFiles()
	if err != nil {
		return nil, err
	}
	if err := hydrateResultFramesFromReader(ctx, files, list); err != nil {
		return nil, err
	}
	return list, nil
}
