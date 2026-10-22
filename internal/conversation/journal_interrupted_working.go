package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Basis of a settled interrupted working sequence, reported on
// conversation.dispatch.interrupted_pair_prepared.
const (
	workingBasisJournaled  = "journaled_rounds"                        // live rounds were journaled; the tail extends them
	workingBasisFirstRound = "accepted_input_first_round"              // ordinary turn stopped before its first round boundary
	workingBasisNative     = "native_agent_execution"                  // native turns never carry working turns (normal flat shape)
	workingBasisUnrecorded = "execution_mode_unrecorded"               // no ordinary execution mode on the accepted intent
	workingBasisSyncedFlat = "synced_flat_result_from_earlier_attempt" // an earlier build's synced flat result wins
)

// Extend the existing authoritative sequence in the same partial-commit writer.
// Coverage applies to assistant text only: a checkpoint may precede the user
// row for a host-completed tool, so those outcomes are reconciled by exact ID.
// An ordinary turn that stopped inside its first round journaled no rows (the
// live sequence was only seq0 in memory), so it starts from the accepted input
// and takes the whole retained stream as its tail, unless firstRound is false
// because an earlier attempt already synced that pair's result flat.
func settleInterruptedWorkingTx(ctx context.Context, tx *ledger.WriteTx, operation seam.OpaqueID, failure seam.TypedError, firstRound bool) (*seam.WorkingTurnSequence, string, error) {
	working, err := readWorkingTurnsTx(ctx, tx, string(operation))
	if err != nil {
		return nil, "", err
	}
	basis := workingBasisJournaled
	var cutoff sql.NullInt64
	var unsequenced int
	if working == nil {
		if !firstRound {
			return nil, workingBasisSyncedFlat, nil
		}
		if working, basis, err = firstRoundWorkingTx(ctx, tx, operation); err != nil || working == nil {
			return nil, basis, err
		}
		cutoff = sql.NullInt64{Int64: -1, Valid: true} // the empty journal covers no frame
	} else if err = tx.QueryRow(ctx, `SELECT MAX(source_frame_sequence),
		COALESCE(SUM(CASE WHEN source_frame_sequence IS NULL THEN 1 ELSE 0 END),0)
		FROM live_control_working_turns WHERE operation_id=? AND role='assistant'`, operation).Scan(&cutoff, &unsequenced); err != nil {
		return nil, "", err
	}
	legacy := unsequenced != 0 || !cutoff.Valid
	var prefix []seam.ContentBlock
	calls, results := map[seam.OpaqueID]bool{}, map[seam.OpaqueID]bool{}
	for _, turn := range working.Turns {
		if turn.Sequence == 0 {
			continue
		}
		prefix = append(prefix, turn.Content.Blocks...)
		for _, block := range turn.Content.Blocks {
			if block.ToolCall != nil {
				calls[block.ToolCall.ID] = true
			}
			if block.ToolResult != nil {
				results[block.ToolResult.ToolCallID] = true
			}
		}
	}
	tail, err := interruptedWorkingTailTx(ctx, tx, operation, cutoff.Int64, legacy, calls, results)
	if err != nil {
		return nil, "", err
	}
	if legacy {
		label := seam.ContentBlock{Type: seam.ContentBlockText, Text: "\n\nRetained interrupted stream below: overlap and ordering relative to the saved working turns above are unknown. These are retained observations, not a new request.\n\n"}
		tail = append([]seam.ContentBlock{label}, tail...)
	}
	// The shared formatter preserves its input prefix and appends only missing
	// tool outcomes and the host notice. Slice by block position, never by text.
	combined := append(append([]seam.ContentBlock(nil), prefix...), tail...)
	retained := seam.RetainedInterruptedContent(combined, nil, failure)
	for _, block := range retained.Blocks[len(prefix):] {
		role := seam.WorkingTurnAssistant
		if block.Type == seam.ContentBlockToolResult {
			role = seam.WorkingTurnUser
		}
		turn := seam.WorkingTurn{Sequence: working.Revision + 1, Role: role,
			Content: seam.Content{Blocks: []seam.ContentBlock{block}}}
		// This is host reconstruction from exact operation frames, not a new
		// provider attempt. Do not invent per-attempt attribution for the tail.
		if err = insertWorkingTurnTx(ctx, tx, operation, turn); err != nil {
			return nil, "", err
		}
		working.Revision = turn.Sequence
		working.Turns = append(working.Turns, turn)
	}
	return working, basis, nil
}

func interruptedWorkingTailTx(ctx context.Context, tx *ledger.WriteTx, operation seam.OpaqueID, cutoff int64, legacy bool, calls, results map[seam.OpaqueID]bool) ([]seam.ContentBlock, error) {
	rows, err := tx.Query(ctx, `SELECT conversation_sequence,payload_json FROM conversation_frames
		WHERE operation_id=? AND schema_version=? ORDER BY conversation_sequence`, operation, seam.SchemaStreamEvent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var blocks []seam.ContentBlock
	for rows.Next() {
		var sequence int64
		var raw []byte
		var event seam.StreamEvent
		if err = rows.Scan(&sequence, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &event); err != nil {
			return nil, fmt.Errorf("decode interrupted working stream: %w", err)
		}
		if event.OperationID != operation {
			return nil, fmt.Errorf("interrupted working stream operation mismatch")
		}
		if event.Delta == nil {
			continue
		}
		for _, block := range event.Delta.Blocks {
			switch event.EventType {
			case seam.StreamContentDelta, seam.StreamReasoningDelta:
				if (!legacy && sequence <= cutoff) || block.Text == "" {
					continue
				}
				kind := seam.ContentBlockText
				if event.EventType == seam.StreamReasoningDelta {
					kind = seam.ContentBlockReasoning
				}
				if n := len(blocks); n > 0 && blocks[n-1].Type == kind {
					blocks[n-1].Text += block.Text
				} else {
					blocks = append(blocks, seam.ContentBlock{Type: kind, Text: block.Text})
				}
			case seam.StreamToolStarted:
				if event.ToolEvent != nil && block.ToolCall != nil && !calls[block.ToolCall.ID] {
					calls[block.ToolCall.ID] = true
					blocks = append(blocks, block)
				}
			case seam.StreamToolCompleted:
				if event.ToolEvent != nil && block.ToolResult != nil && !results[block.ToolResult.ToolCallID] {
					results[block.ToolResult.ToolCallID] = true
					blocks = append(blocks, block)
				}
			}
		}
	}
	return blocks, rows.Err()
}

// firstRoundWorkingTx returns the live sequence an ordinary dispatch held in
// memory before its first round boundary: seq0, the accepted input, from the
// same command_json readWorkingTurnsTx uses. The accepted execution mode is the
// durable marker (dispatch_intents.accepted_json.selected_binding.execution_mode).
func firstRoundWorkingTx(ctx context.Context, tx *ledger.WriteTx, operation seam.OpaqueID) (*seam.WorkingTurnSequence, string, error) {
	var mode, commandRaw string
	err := tx.QueryRow(ctx, `SELECT COALESCE(json_extract(accepted_json,'$.selected_binding.execution_mode'),''),command_json
		FROM dispatch_intents WHERE operation_id=?`, operation).Scan(&mode, &commandRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, workingBasisUnrecorded, nil
	}
	if err != nil {
		return nil, "", err
	}
	switch seam.ExecutionMode(mode) {
	case seam.ExecutionModeOrdinary:
	case seam.ExecutionModeNativeAgent:
		return nil, workingBasisNative, nil
	default:
		return nil, workingBasisUnrecorded, nil
	}
	var command seam.SendCommand
	if err = json.Unmarshal([]byte(commandRaw), &command); err != nil {
		return nil, "", admissionProtocol("working_turn_input", "The accepted working-turn input is invalid.")
	}
	return &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: command.Input}}},
		workingBasisFirstRound, nil
}
