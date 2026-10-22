package actionlog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type action struct {
	StartSequence    int64  `json:"start_sequence"`
	OperationID      string `json:"operation_id"`
	CallID           string `json:"call_id"`
	Tool             string `json:"tool"`
	StartedAt        string `json:"started_at"`
	Observation      string `json:"observation"`
	TurnState        string `json:"turn_state"`
	ResultState      string `json:"result_state"`
	ArgumentsSummary string `json:"arguments_summary,omitempty"`
	ResultSummary    string `json:"result_summary,omitempty"`
}

type page struct {
	Coverage     string   `json:"coverage"`
	Actions      []action `json:"actions"`
	NextSequence *int64   `json:"next_before_sequence,omitempty"`
}

type detailEntry struct {
	action
	Arguments       any              `json:"arguments"`
	Result          []contentPreview `json:"result,omitempty"`
	ResultError     string           `json:"result_error,omitempty"`
	ResultTruncated bool             `json:"result_truncated"`
}

type startFrame struct {
	seq                             int64
	op, created, turnState, payload string
}

const startQuery = `SELECT f.conversation_sequence,f.operation_id,f.created_at,d.state,f.payload_json
 FROM conversation_frames f JOIN dispatch_intents d ON d.operation_id=f.operation_id
 WHERE f.conversation_id=? AND f.schema_version=?
 AND json_extract(f.payload_json,'$.event_type')='tool.started'
 AND (json_extract(f.payload_json,'$.tool_event.tool_call_id') IS NOT NULL
  OR ((json_extract(f.payload_json,'$.delta.blocks[0].data.tool_call_id') IS NOT NULL
    OR json_extract(f.payload_json,'$.delta.blocks[0].tool_call.id') IS NOT NULL)
   AND NOT EXISTS (SELECT 1 FROM conversation_frames x WHERE x.operation_id=f.operation_id
    AND x.conversation_sequence>f.conversation_sequence AND x.schema_version=f.schema_version
    AND json_extract(x.payload_json,'$.event_type')='tool.started'
    AND json_extract(x.payload_json,'$.tool_event.tool_call_id')=
        COALESCE(json_extract(f.payload_json,'$.delta.blocks[0].tool_call.id'),
                 json_extract(f.payload_json,'$.delta.blocks[0].data.tool_call_id')))))`

func callerConversation(ctx context.Context, tx *ledger.ReadTx, operationID string) (string, error) {
	var conversation string
	err := tx.QueryRow(ctx, `SELECT conversation_id FROM dispatch_intents WHERE operation_id=?`, operationID).Scan(&conversation)
	if err != nil || conversation == "" {
		return "", fmt.Errorf("ERR-ACTION-LOG-UNAVAILABLE: accepted conversation is unavailable")
	}
	return conversation, nil
}

func list(ctx context.Context, l *ledger.Ledger, operationID string, req request) (page, error) {
	out := page{Coverage: "retained_tool_frames_only", Actions: []action{}}
	tx, err := l.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	conversation, err := callerConversation(ctx, tx, operationID)
	if err != nil {
		return out, err
	}
	query := startQuery
	args := []any{conversation, seam.SchemaStreamEvent}
	if req.BeforeSequence > 0 {
		query += ` AND f.conversation_sequence<?`
		args = append(args, req.BeforeSequence)
	}
	query += ` ORDER BY f.conversation_sequence DESC LIMIT ?`
	args = append(args, req.Limit+1)
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return out, err
	}
	starts := make([]startFrame, 0, req.Limit+1)
	for rows.Next() {
		var f startFrame
		if err := rows.Scan(&f.seq, &f.op, &f.created, &f.turnState, &f.payload); err != nil {
			rows.Close()
			return out, err
		}
		starts = append(starts, f)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	hasMore := len(starts) > req.Limit
	if hasMore {
		starts = starts[:req.Limit]
	}
	for _, f := range starts {
		entry, _, _, err := project(ctx, tx, f)
		if err != nil {
			return out, err
		}
		out.Actions = append(out.Actions, entry)
	}
	if hasMore && len(out.Actions) > 0 {
		cursor := out.Actions[len(out.Actions)-1].StartSequence
		out.NextSequence = &cursor
	}
	return out, nil
}

func detail(ctx context.Context, l *ledger.Ledger, operationID string, sequence int64) (detailEntry, error) {
	var out detailEntry
	tx, err := l.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	conversation, err := callerConversation(ctx, tx, operationID)
	if err != nil {
		return out, err
	}
	var f startFrame
	err = tx.QueryRow(ctx, startQuery+` AND f.conversation_sequence=? LIMIT 1`, conversation, seam.SchemaStreamEvent, sequence).
		Scan(&f.seq, &f.op, &f.created, &f.turnState, &f.payload)
	if errors.Is(err, sql.ErrNoRows) {
		return out, fmt.Errorf("ERR-ACTION-LOG-NOT-FOUND: start_sequence is not a retained call in this conversation")
	}
	if err != nil {
		return out, err
	}
	entry, start, completed, err := project(ctx, tx, f)
	if err != nil {
		return out, err
	}
	out.action = entry
	out.Arguments = redactedArguments(start.ToolEvent.Arguments, maxDetailBytes)
	if completed != nil && completed.ToolEvent != nil && completed.ToolEvent.Result != nil {
		out.Result, out.ResultTruncated = redactedContent(completed.ToolEvent.Result.Content, maxDetailBytes)
	} else if completed != nil && completed.ToolEvent != nil && completed.ToolEvent.Error != nil {
		out.ResultError = summarize(redactText(completed.ToolEvent.Error.Message), maxDetailBytes)
	}
	return out, nil
}

func project(ctx context.Context, tx *ledger.ReadTx, f startFrame) (action, seam.StreamEvent, *seam.StreamEvent, error) {
	entry := action{StartSequence: f.seq, OperationID: f.op, StartedAt: f.created,
		TurnState: f.turnState, ResultState: "unknown"}
	var start seam.StreamEvent
	if err := json.Unmarshal([]byte(f.payload), &start); err != nil {
		return entry, start, nil, fmt.Errorf("ERR-ACTION-LOG-CORRUPT: malformed retained start frame")
	}
	entry.Observation = "tool_started"
	if start.ToolEvent == nil {
		entry.Observation = "provider_requested_only"
		if proposal, ok := seam.ProviderToolProposal(start); ok {
			start.ToolEvent = &seam.ToolStreamPayload{ToolCallID: proposal.ID,
				Name: proposal.Name, Arguments: proposal.Arguments}
		}
	}
	if start.ToolEvent == nil || start.ToolEvent.ToolCallID == "" {
		return entry, start, nil, fmt.Errorf("ERR-ACTION-LOG-CORRUPT: retained start has no call identity")
	}
	entry.CallID, entry.Tool = string(start.ToolEvent.ToolCallID), start.ToolEvent.Name
	entry.ArgumentsSummary = summarize(redactedArguments(start.ToolEvent.Arguments, 256), 160)
	complete, err := completion(ctx, tx, f.op, f.seq, entry.CallID)
	if err != nil {
		return entry, start, nil, err
	}
	if complete != nil && complete.ToolEvent != nil {
		if result := complete.ToolEvent.Result; result != nil {
			if result.IsError {
				entry.ResultState = "error"
			} else {
				entry.ResultState = "completed"
			}
			entry.ResultSummary = summaryContent(result.Content)
		} else if complete.ToolEvent.Error != nil {
			entry.ResultState = "error"
			entry.ResultSummary = summarize(redactText(complete.ToolEvent.Error.Message), 160)
		}
	}
	return entry, start, complete, nil
}

func completion(ctx context.Context, tx *ledger.ReadTx, operationID string, sequence int64, callID string) (*seam.StreamEvent, error) {
	var payload string
	err := tx.QueryRow(ctx, `SELECT payload_json FROM conversation_frames
	 WHERE operation_id=? AND conversation_sequence>? AND schema_version=?
	 AND json_extract(payload_json,'$.event_type')='tool.completed'
	 AND json_extract(payload_json,'$.tool_event.tool_call_id')=?
	 ORDER BY conversation_sequence LIMIT 1`, operationID, sequence, seam.SchemaStreamEvent, callID).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var event seam.StreamEvent
	if err := json.Unmarshal([]byte(payload), &event); err != nil {
		return nil, fmt.Errorf("ERR-ACTION-LOG-CORRUPT: malformed retained completion frame")
	}
	return &event, nil
}
