package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const sentKeyframeEvent = "host-sent-keyframe"

type sentKeyframeFrame struct {
	OperationID    seam.OpaqueID           `json:"operation_id"`
	ConversationID seam.OpaqueID           `json:"conversation_id"`
	MessageID      seam.OpaqueID           `json:"message_id"`
	Generation     int                     `json:"generation"`
	Text           string                  `json:"text"`
	Appends        []seam.HostPromptAppend `json:"appends,omitempty"`
}

func appendSentKeyframeTx(ctx context.Context, tx *ledger.WriteTx, result seam.Result, text string, appends []seam.HostPromptAppend) error {
	payload, err := json.Marshal(sentKeyframeFrame{OperationID: result.OperationID, ConversationID: result.ConversationID,
		MessageID: result.MessageID, Generation: result.ConversationGeneration, Text: text, Appends: appends})
	if err != nil {
		return err
	}
	_, err = appendFrameTx(ctx, tx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: result.ConversationID},
		OperationID: result.OperationID, SchemaVersion: seam.SchemaHostPromptMetadata, EventKey: sentKeyframeEvent, Payload: payload, CreatedAt: result.CreatedAt})
	return err
}

// Sent-frame metadata is loaded only into the host transcript read shape.
// Older operations without the sidecar remain explicitly absent.
func attachTranscriptSentKeyframesTx(ctx context.Context, tx *ledger.ReadTx, conversationID string, messages []Message) error {
	userByGeneration := make(map[int64]string)
	for _, message := range messages {
		if message.Role == "user" {
			userByGeneration[message.Generation] = message.MessageID
		}
	}
	for index := range messages {
		message := &messages[index]
		if message.Role != "assistant" || message.OperationID == "" {
			continue
		}
		var schema, payload string
		err := tx.QueryRow(ctx, `SELECT schema_version,payload_json FROM conversation_frames
			WHERE operation_id=? AND event_key=?`, message.OperationID, sentKeyframeEvent).Scan(&schema, &payload)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if len(payload) > maxJournalPayload || (schema != seam.SchemaHostPromptMetadata && schema != seam.SchemaResult) {
			continue
		}
		var frame sentKeyframeFrame
		if json.Unmarshal([]byte(payload), &frame) != nil || frame.OperationID != seam.OpaqueID(message.OperationID) ||
			frame.ConversationID != seam.OpaqueID(conversationID) || frame.MessageID == "" ||
			userByGeneration[message.Generation] != string(frame.MessageID) || frame.Generation != int(message.Generation) || (frame.Text == "" && len(frame.Appends) == 0) {
			continue
		}
		if frame.Text != "" {
			value := frame.Text
			message.SentKeyframe = &value
		}
		message.HostPromptAppends = append([]seam.HostPromptAppend(nil), frame.Appends...)
	}
	return nil
}
