package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Reconstruct only host-retained content from this exact operation. Provider
// tool proposals do not prove execution; the later host start/completion delta
// is authoritative. Image blocks retain their immutable object references.
func interruptedContentTx(ctx context.Context, tx *ledger.WriteTx, operation seam.OpaqueID, failure seam.TypedError) (seam.Content, error) {
	rows, err := tx.Query(ctx, `SELECT payload_json FROM conversation_frames
		WHERE operation_id=? AND schema_version=? ORDER BY conversation_sequence`, operation, seam.SchemaStreamEvent)
	if err != nil {
		return seam.Content{}, err
	}
	defer rows.Close()
	var blocks []seam.ContentBlock
	for rows.Next() {
		var raw []byte
		var event seam.StreamEvent
		if err := rows.Scan(&raw); err != nil {
			return seam.Content{}, err
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return seam.Content{}, fmt.Errorf("decode retained interrupted stream: %w", err)
		}
		if event.OperationID != operation {
			return seam.Content{}, fmt.Errorf("interrupted stream operation mismatch")
		}
		switch event.EventType {
		case seam.StreamContentDelta, seam.StreamReasoningDelta:
			if event.Delta == nil {
				continue
			}
			kind := seam.ContentBlockText
			if event.EventType == seam.StreamReasoningDelta {
				kind = seam.ContentBlockReasoning
			}
			for _, block := range event.Delta.Blocks {
				if kind == seam.ContentBlockText && block.Type == seam.ContentBlockImage && block.Generated != nil {
					block.Data = nil // a model-produced image keeps its stored object reference
					blocks = append(blocks, block)
					continue
				}
				if block.Text == "" {
					continue
				}
				if n := len(blocks); n > 0 && blocks[n-1].Type == kind {
					blocks[n-1].Text += block.Text
				} else {
					blocks = append(blocks, seam.ContentBlock{Type: kind, Text: block.Text})
				}
			}
		case seam.StreamToolStarted, seam.StreamToolCompleted:
			if event.ToolEvent == nil || event.Delta == nil {
				continue
			}
			for _, block := range event.Delta.Blocks {
				if (event.EventType == seam.StreamToolStarted && block.ToolCall != nil) ||
					(event.EventType == seam.StreamToolCompleted && block.ToolResult != nil) {
					blocks = append(blocks, block)
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return seam.Content{}, err
	}
	return seam.RetainedInterruptedContent(blocks, nil, failure), nil
}

func commitInterruptedPairTx(ctx context.Context, tx *ledger.WriteTx, cmd seam.SendCommand, result seam.Result, receipt seam.Receipt, firstRound bool, fileStores ...*TranscriptFiles) error {
	content, err := interruptedContentTx(ctx, tx, result.OperationID, *result.Error)
	if err != nil {
		return err
	}
	result.Response, result.PartialCommitted = &content, true
	var basis string
	result.WorkingTurns, basis, err = settleInterruptedWorkingTx(ctx, tx, result.OperationID, *result.Error, firstRound)
	if err != nil {
		return err
	}
	resultJSON, err := json.Marshal(result)
	if err != nil {
		return err
	}
	receiptJSON, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	inputJSON, err := encodeContent(&cmd.Input)
	if err != nil {
		return err
	}
	contentJSON, err := encodeContent(&content)
	if err != nil {
		return err
	}
	var files *TranscriptFiles
	if len(fileStores) > 0 {
		files = fileStores[0]
	}
	// The settled working journal rides both canonical lines, exactly as a
	// live partial commit stores it. The JSONL line is what reloads; without
	// it the pair replays flattened (tool results inside one assistant
	// Response, mid-turn steering dropped). Native-agent turns have no
	// sequence and keep the flat shape their completed turns also use.
	_, err = commitPairTx(ctx, tx, CommitRequest{Outcome: string(result.Outcome), ConversationID: string(cmd.ConversationID),
		OperationID: string(result.OperationID), CommandID: string(cmd.CommandID), ExpectedGeneration: int64(cmd.ExpectedConversationGeneration),
		UserMessage:      Message{MessageID: string(cmd.MessageID), Content: inputJSON, WorkingTurns: result.WorkingTurns},
		AssistantMessage: Message{MessageID: string(seam.NewOpaqueID()), Content: contentJSON, WorkingTurns: result.WorkingTurns},
		Receipt:          receiptJSON, Result: resultJSON, ReceiptID: string(receipt.ReceiptID), ConfigRevision: revisionValue(result.ConfigRevision), TranscriptFiles: files})
	if err == nil {
		logInterruptedPairShape(ctx, tx, cmd, result.WorkingTurns, basis, files)
	}
	return err
}

// Reports the shape the next load will see, read back from the canonical line
// this transaction wrote. Logged inside the settlement transaction;
// conversation.dispatch.interrupted_settled (same operation_id) confirms it.
// On the JSONL authority, replay_shape=working_turns is reported only for a
// stored line that was read back and has them; the ledger authority reattaches
// the working rows this same transaction holds (attachWorkingTurnsTx).
func logInterruptedPairShape(ctx context.Context, tx *ledger.WriteTx, cmd seam.SendCommand, working *seam.WorkingTurnSequence, basis string, files *TranscriptFiles) {
	log, authority := slog.Default(), "ledger"
	if files != nil {
		authority = "jsonl"
	}
	fields := []any{"module", "conversation", "operation_id", cmd.OperationID, "conversation_id", cmd.ConversationID,
		"generation", cmd.ExpectedConversationGeneration + 1, "transcript_authority", authority, "working_basis", basis}
	if files != nil {
		ref, err := readTranscriptRef(ctx, tx, string(cmd.ConversationID), "message", string(cmd.MessageID))
		var stored Message
		if err == nil {
			stored, err = files.ReadMessage(ctx, string(cmd.ConversationID), ref)
		}
		if err != nil {
			log.Warn("conversation.dispatch.interrupted_pair_prepared", append(fields, "replay_shape", "unknown",
				"reason", "readback_failed", "readback_error", err.Error())...)
			return
		}
		if working != nil && stored.WorkingTurns == nil {
			log.Warn("conversation.dispatch.interrupted_pair_prepared", append(fields, "replay_shape", "flattened",
				"working_turns", 0, "reason", "flattened_line_from_earlier_attempt")...)
			return
		}
		working = stored.WorkingTurns
	}
	switch {
	case working == nil && basis == workingBasisNative:
		log.Info("conversation.dispatch.interrupted_pair_prepared", append(fields, "replay_shape", "flattened",
			"working_turns", 0, "reason", basis)...)
	case working == nil:
		log.Warn("conversation.dispatch.interrupted_pair_prepared", append(fields, "replay_shape", "flattened",
			"working_turns", 0, "reason", basis)...)
	default:
		log.Info("conversation.dispatch.interrupted_pair_prepared", append(fields, "replay_shape", "working_turns",
			"working_turns", len(working.Turns)-1, "working_revision", working.Revision)...)
	}
}
