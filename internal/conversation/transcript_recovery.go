package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxRecoveryAttempts = 8
	maxRecoveryFrames   = 256
	maxRecoveryBytes    = 32768
	maxRecoveryPayload  = 65536
)

type failedAttempt struct {
	operationID, state, outcome, commandJSON, receiptJSON, acceptedAt string
}

func recoveryCount(r *seam.HarnessRecovery) int {
	if r == nil {
		return 0
	}
	return r.AttemptCount
}

// readHarnessRecoveryTx shares the transcript's read snapshot and exact head.
// Only settled attempts with a durable terminal receipt qualify. The page
// cannot supply this projection, and reading it cannot change the head.
func readHarnessRecoveryTx(ctx context.Context, tx *ledger.ReadTx, conversationID, headID string, generation int64) (*seam.HarnessRecovery, error) {
	var total int
	where := ` FROM dispatch_intents d JOIN receipts r ON r.operation_id=d.operation_id
		WHERE d.conversation_id=? AND d.expected_head_id=? AND d.expected_generation=?
		AND d.active=0 AND d.terminal_at IS NOT NULL
		AND d.state NOT IN ('completed','recovered_completed','uncertain','accepted','started')
		AND r.outcome NOT IN ('completed','uncertain')`
	if err := tx.QueryRow(ctx, `SELECT COUNT(*)`+where, conversationID, headID, generation).Scan(&total); err != nil {
		return nil, err
	}
	if total == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT d.operation_id,d.state,r.outcome,d.command_json,r.receipt_json,d.accepted_at`+where+`
		ORDER BY (SELECT MIN(f.conversation_sequence) FROM conversation_frames f WHERE f.operation_id=d.operation_id) DESC,d.accepted_at DESC
		LIMIT ?`, conversationID, headID, generation, maxRecoveryAttempts)
	if err != nil {
		return nil, err
	}
	attempts := make([]failedAttempt, 0, maxRecoveryAttempts)
	for rows.Next() {
		var a failedAttempt
		if err := rows.Scan(&a.operationID, &a.state, &a.outcome, &a.commandJSON, &a.receiptJSON, &a.acceptedAt); err != nil {
			rows.Close()
			return nil, err
		}
		attempts = append(attempts, a)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(attempts)-1; i < j; i, j = i+1, j-1 {
		attempts[i], attempts[j] = attempts[j], attempts[i]
	}
	r := &seam.HarnessRecovery{AttemptCount: len(attempts), Truncated: total > len(attempts)}
	last := attempts[len(attempts)-1]
	previous := &seam.HarnessPreviousTurn{Outcome: seam.Outcome(last.outcome)}
	if acceptedAt, parseErr := time.Parse(time.RFC3339Nano, last.acceptedAt); parseErr == nil {
		previous.LastMessageAt = acceptedAt
	}
	previous.ToolCalls, previous.ToolReturned, previous.ToolUnknown, previous.ToolCountsKnown, err = countRetainedToolsTx(ctx, tx, last.operationID)
	if err != nil {
		return nil, err
	}
	r.Previous = previous
	r.Text, r.Truncated, r.AttemptCount, err = assembleRecoveryText(ctx, tx, attempts, total)
	if err != nil {
		return nil, err
	}
	return r, nil
}

func appendRecoveryAttempt(ctx context.Context, tx *ledger.ReadTx, b *recoveryBuilder, a failedAttempt) error {
	b.add(fmt.Sprintf("\nAttempt operation=%s; outcome=%s; dispatch_state=%s\n", a.operationID, a.outcome, a.state))
	var cmd seam.SendCommand
	if len(a.commandJSON) > maxRecoveryPayload || json.Unmarshal([]byte(a.commandJSON), &cmd) != nil || cmd.CommandID == "" {
		b.add("Accepted input: unknown (command record missing, oversized, or malformed).\n")
	} else {
		b.add("Accepted input: " + recoveryQuoteLimit(recoveryContent(cmd.Input), 2048) + "\n")
	}
	var receipt seam.Receipt
	if len(a.receiptJSON) > maxRecoveryPayload || json.Unmarshal([]byte(a.receiptJSON), &receipt) != nil {
		b.add("Terminal receipt: unknown (missing, oversized, or malformed).\n")
	} else if receipt.Error != nil {
		b.add("Terminal error: " + recoveryQuote(receipt.Error.Message) + "\n")
	} else {
		b.add("Terminal error: unknown (none retained in receipt).\n")
	}
	rows, err := tx.Query(ctx, `SELECT conversation_sequence,schema_version,event_key,payload_json FROM conversation_frames
		WHERE operation_id=? ORDER BY conversation_sequence LIMIT ?`, a.operationID, maxRecoveryFrames+1)
	if err != nil {
		return err
	}
	frames := make([]recoveryFrame, 0)
	for rows.Next() {
		var f recoveryFrame
		if err := rows.Scan(&f.seq, &f.schema, &f.key, &f.payload); err != nil {
			rows.Close()
			return err
		}
		frames = append(frames, f)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	frameBound := len(frames) > maxRecoveryFrames
	if frameBound {
		frames = frames[:maxRecoveryFrames]
	}
	if len(frames) == 0 {
		b.add("Frames: unknown (none retained).\n")
	}
	appendRecoveryFrameGuide(b, frames)
	seenAccepted, seenResult := false, false
	started := make(map[seam.OpaqueID]string)
	startOrder := make([]seam.OpaqueID, 0)
	hostStarts := recoveryHostStarts(frames)
	for _, f := range frames {
		if len(f.payload) > maxRecoveryPayload {
			b.add(fmt.Sprintf("Frame %d: unknown (payload exceeded recovery bound).\n", f.seq))
			continue
		}
		switch f.schema {
		case seam.SchemaAccepted:
			var accepted seam.Accepted
			if json.Unmarshal([]byte(f.payload), &accepted) != nil || accepted.OperationID != seam.OpaqueID(a.operationID) {
				b.add(fmt.Sprintf("Frame %d: unknown (malformed or mismatched accepted frame).\n", f.seq))
			} else {
				seenAccepted = true
			}
		case seam.SchemaStreamEvent:
			var e seam.StreamEvent
			if json.Unmarshal([]byte(f.payload), &e) != nil {
				b.add(fmt.Sprintf("Frame %d: unknown (malformed stream).\n", f.seq))
				continue
			}
			appendRecoveryStream(b, f.seq, e, started, &startOrder, hostStarts)
		case seam.SchemaResult:
			seenResult = true
			var result seam.Result
			if json.Unmarshal([]byte(f.payload), &result) != nil {
				b.add(fmt.Sprintf("Frame %d: unknown (malformed terminal result).\n", f.seq))
			} else {
				b.add(fmt.Sprintf("Frame %d terminal result: outcome=%s", f.seq, result.Outcome))
				if result.Error != nil {
					b.add(" error=" + recoveryQuote(result.Error.Message))
				}
				b.add("\n")
			}
		case seam.SchemaErrorEvent:
			var e seam.ErrorEvent
			if json.Unmarshal([]byte(f.payload), &e) != nil {
				b.add(fmt.Sprintf("Frame %d: unknown (malformed error).\n", f.seq))
			} else {
				b.add(fmt.Sprintf("Frame %d error: %s\n", f.seq, recoveryQuote(e.Error.Message)))
			}
		}
	}
	if !seenAccepted {
		b.add("Accepted frame: unknown (missing).\n")
	}
	if !seenResult {
		b.add("Terminal result frame: unknown (missing; receipt outcome retained).\n")
	}
	for _, id := range startOrder {
		if name, ok := started[id]; ok {
			b.add("Tool " + recoveryQuote(name) + " call=" + recoveryQuote(string(id)) + ": outcome unknown (start retained; no completion retained).\n")
		}
	}
	if frameBound {
		b.add("Later frames omitted: frame bound exceeded; later observations unknown.\n")
		b.truncated = true
	}
	return nil
}

func recoveryContent(content seam.Content) string {
	var parts []string
	for _, block := range content.Blocks {
		switch block.Type {
		case seam.ContentBlockText:
			parts = append(parts, block.Text)
		case seam.ContentBlockReasoning:
			parts = append(parts, "[reasoning delta omitted]")
		case seam.ContentBlockImage:
			parts = append(parts, "[image attachment]")
		case seam.ContentBlockAudio, seam.ContentBlockDocument, seam.ContentBlockResource, seam.ContentBlockResourceLink, seam.ContentBlockOpaque:
			parts = append(parts, "["+string(block.Type)+" reference "+recoveryQuote(block.URI)+"] "+block.Text)
		case seam.ContentBlockToolUse:
			if block.ToolCall != nil {
				parts = append(parts, "[tool call "+block.ToolCall.Name+" arguments "+string(block.ToolCall.Arguments)+"]")
			}
		case seam.ContentBlockToolResult:
			if block.ToolResult != nil {
				parts = append(parts, "[tool result "+recoveryContent(block.ToolResult.Content)+"]")
				if block.ToolResult.OriginalResult != nil {
					ref, _ := json.Marshal(block.ToolResult.OriginalResult)
					parts = append(parts, "[Complete original tool result: "+string(ref)+"; readable with mcp.read_result]")
				}
			}
		default:
			parts = append(parts, "[unknown content block]")
		}
	}
	return strings.Join(parts, "\n")
}
