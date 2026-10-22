package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// countRetainedToolsTx reads only host-framed tool events from the settled
// operation. A missing frame, oversized payload, or truncated frame set makes
// the counts unknown; it never manufactures a measured zero.
func countRetainedToolsTx(ctx context.Context, tx *ledger.ReadTx, operationID string) (calls, returned, unknown int, known bool, err error) {
	rows, err := tx.Query(ctx, `SELECT schema_version,payload_json FROM conversation_frames
	 WHERE operation_id=? ORDER BY conversation_sequence LIMIT ?`, operationID, maxRecoveryFrames+1)
	if err != nil {
		return 0, 0, 0, false, err
	}
	type frame struct{ schema, payload string }
	frames := make([]frame, 0)
	for rows.Next() {
		var f frame
		if scanErr := rows.Scan(&f.schema, &f.payload); scanErr != nil {
			rows.Close()
			return 0, 0, 0, false, scanErr
		}
		frames = append(frames, f)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, 0, 0, false, err
	}
	if len(frames) == 0 || len(frames) > maxRecoveryFrames {
		return 0, 0, 0, false, nil
	}
	started := make(map[seam.OpaqueID]bool)
	seenAccepted, seenResult := false, false
	for _, f := range frames {
		if len(f.payload) > maxRecoveryPayload {
			return 0, 0, 0, false, nil
		}
		switch f.schema {
		case seam.SchemaAccepted:
			seenAccepted = true
		case seam.SchemaResult:
			seenResult = true
		case seam.SchemaStreamEvent:
			var event seam.StreamEvent
			if json.Unmarshal([]byte(f.payload), &event) != nil || event.OperationID != seam.OpaqueID(operationID) {
				return 0, 0, 0, false, nil
			}
			if event.ToolEvent != nil && event.ToolEvent.Status {
				continue // a provider status card, never a tool that ran
			}
			switch event.EventType {
			case seam.StreamToolStarted:
				if event.ToolEvent == nil {
					if _, proposal := readProviderToolProposal(event); proposal {
						continue
					}
					return 0, 0, 0, false, nil
				}
				if event.ToolEvent.ToolCallID == "" {
					return 0, 0, 0, false, nil
				}
				id := event.ToolEvent.ToolCallID
				if _, duplicate := started[id]; duplicate {
					return 0, 0, 0, false, nil
				}
				started[id] = false
				calls++
			case seam.StreamToolCompleted:
				if event.ToolEvent == nil || event.ToolEvent.ToolCallID == "" {
					return 0, 0, 0, false, nil
				}
				id := event.ToolEvent.ToolCallID
				if done, exists := started[id]; !exists || done {
					return 0, 0, 0, false, nil
				}
				if event.ToolEvent.Result != nil || event.ToolEvent.Error != nil {
					returned++
				}
				started[id] = true
			}
		}
	}
	if !seenAccepted || !seenResult {
		return 0, 0, 0, false, nil
	}
	return calls, returned, calls - returned, true, nil
}
