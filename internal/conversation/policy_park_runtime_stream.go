package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func readPolicyParkStreamCursor(ctx context.Context, q policyParkRuntimeQueryer, operationID, messageID, expectedStream seam.OpaqueID) (int64, error) {
	rows, err := q.Query(ctx, `SELECT payload_json FROM conversation_frames
		WHERE operation_id=? AND schema_version=? ORDER BY conversation_sequence`, string(operationID), seam.SchemaStreamEvent)
	if err != nil {
		return 0, err
	}
	var next int64
	for rows.Next() {
		var raw []byte
		var event seam.StreamEvent
		if err = rows.Scan(&raw); err != nil {
			rows.Close()
			return 0, err
		}
		if err = json.Unmarshal(raw, &event); err != nil {
			rows.Close()
			return 0, policyParkMalformed("runtime_stream_event_invalid", err)
		}
		if event.SchemaVersion != seam.SchemaStreamEvent || event.OperationID != operationID || event.MessageID != messageID || event.StreamID != expectedStream {
			rows.Close()
			return 0, policyParkMalformed("runtime_stream_identity_mismatch", nil)
		}
		if !validPolicyParkStreamEventType(event.EventType) || event.Sequence != next || event.Sequence < 0 || event.Terminal != event.EventType.Terminal() ||
			(event.EventType.Terminal() && event.EventType != seam.StreamMessageCompleted) {
			rows.Close()
			return 0, policyParkMalformed("runtime_stream_sequence_invalid", nil)
		}
		next++
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	if err = rows.Close(); err != nil {
		return 0, err
	}
	var collisions int
	if err = q.QueryRow(ctx, `SELECT COUNT(*) FROM conversation_frames
		WHERE operation_id<>? AND schema_version=? AND json_extract(payload_json,'$.stream_id')=?`,
		string(operationID), seam.SchemaStreamEvent, string(expectedStream)).Scan(&collisions); err != nil {
		return 0, err
	}
	if collisions != 0 {
		return 0, policyParkMalformed("runtime_stream_cross_operation", nil)
	}
	var terminalFrames int
	if err = q.QueryRow(ctx, `SELECT COUNT(*) FROM conversation_frames WHERE operation_id=? AND event_key IN ('result','error')`, string(operationID)).Scan(&terminalFrames); err != nil {
		return 0, err
	}
	if terminalFrames != 0 {
		return 0, policyParkMalformed("runtime_dispatch_already_terminal", nil)
	}
	return next, nil
}

func validPolicyParkStreamEventType(event seam.StreamEventType) bool {
	switch event {
	case seam.StreamMessageStarted, seam.StreamContentDelta, seam.StreamReasoningDelta,
		seam.StreamToolStarted, seam.StreamToolProgress, seam.StreamToolCompleted,
		seam.StreamMessageCompleted, seam.StreamMessageFailed, seam.StreamMessageCancelled:
		return true
	default:
		return false
	}
}
