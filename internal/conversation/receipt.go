package conversation

// receipt.go — the non-completed receipt path, split from commit.go by the
// wave-4 join for the 300-line house limit when this path gained its
// operations upsert (see RecordReceiptCoordinates).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// RecordReceiptCoordinates names the operation identity a non-completed
// receipt is recorded under. Wave-4 join fix: the receipts table references
// operations(operation_id), but only CommitCompleted ever inserted an
// operations row — verified live: every failed/cancelled receipt died with
// "read receipt head: sql: no rows in result set". A non-completed outcome
// therefore upserts its own operations row here, which needs the
// conversation/command/message coordinates the receipt envelope already
// carries.
type RecordReceiptCoordinates struct {
	ConversationID string
	CommandID      string
	MessageID      string
}

// RecordReceipt records a terminal non-completed outcome without touching the
// conversation head. The operation state and receipt share one write commit.
func RecordReceipt(ctx context.Context, l *ledger.Ledger, log *slog.Logger, operationID, receiptID string, outcome string, receipt json.RawMessage, terminalState string, coords RecordReceiptCoordinates, configRevision uint64) error {
	return recordReceiptWithResult(ctx, l, log, operationID, receiptID, outcome, receipt, terminalState, coords, configRevision, nil)
}

func recordReceiptWithResult(ctx context.Context, l *ledger.Ledger, log *slog.Logger, operationID, receiptID string, outcome string, receipt json.RawMessage, terminalState string, coords RecordReceiptCoordinates, configRevision uint64, result *seam.Result, fileStores ...*TranscriptFiles) error {
	if l == nil {
		return errors.New("conversation: nil ledger")
	}
	if outcome == "completed" {
		return errors.New("conversation: RecordReceipt cannot record completed outcome")
	}

	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return preserveLedgerError(fmt.Errorf("conversation: begin receipt write: %w", err))
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if err := guardOriginalDispatchTx(ctx, tx, operationID); err != nil {
		return err
	}

	// Head lookup is log data only (head_advanced=false either way); a
	// conversation with no committed head yet reports empty values rather
	// than failing the durable receipt.
	var currentGeneration int64
	var currentHeadID string
	if err := tx.QueryRow(ctx, `SELECT generation, head_id FROM conversation_heads WHERE conversation_id = ? ORDER BY generation DESC, head_id DESC LIMIT 1`, coords.ConversationID).Scan(&currentGeneration, &currentHeadID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return preserveLedgerError(fmt.Errorf("conversation: read receipt head: %w", err))
	}
	terminalAt := time.Now().UTC().Format(time.RFC3339Nano)
	acceptedAt, err := operationAcceptedAtTx(ctx, tx, operationID, terminalAt)
	if err != nil {
		return preserveLedgerError(fmt.Errorf("conversation: read operation acceptance time: %w", err))
	}
	// Upsert, not update: a non-completed operation has no prior operations
	// row (only CommitCompleted inserts one), and receipts.operation_id
	// carries a foreign key to it. Use the exact admission time from the
	// dispatch intent when present; legacy records without an intent retain
	// their previous value or use the terminal time only as a last resort.
	if _, err := tx.Exec(ctx, `
		INSERT INTO operations (operation_id, command_id, conversation_id, message_id, state, accepted_at, terminal_at, config_revision)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(operation_id) DO UPDATE SET
			state = excluded.state,
			accepted_at = excluded.accepted_at,
			terminal_at = excluded.terminal_at`,
		operationID, coords.CommandID, coords.ConversationID, coords.MessageID,
		terminalState, acceptedAt, terminalAt, int64(configRevision)); err != nil {
		return preserveLedgerError(fmt.Errorf("conversation: upsert operation receipt state: %w", err))
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO receipts (receipt_id, operation_id, receipt_json, outcome, created_at) VALUES (?, ?, ?, ?, ?)`,
		receiptID, operationID, string(receipt), outcome, terminalAt); err != nil {
		return preserveLedgerError(fmt.Errorf("conversation: insert non-completed receipt: %w", err))
	}
	if err := usage.LinkReceipt(ctx, tx, receipt); err != nil {
		return fmt.Errorf("link usage receipt: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE provider_attempts SET state=? WHERE operation_id=? AND state='pending'`, attemptState(outcome), operationID); err != nil {
		return preserveLedgerError(fmt.Errorf("settle provider attempt: %w", err))
	}
	if result != nil {
		var files *TranscriptFiles
		if len(fileStores) > 0 {
			files = fileStores[0]
		}
		if err := appendTerminalResultWithFilesTx(ctx, tx, *result, files, "", result.SentKeyframe, result.HostPromptAppends); err != nil {
			return err
		}
		if files == nil && ((result.SentKeyframe != nil && *result.SentKeyframe != "") || len(result.HostPromptAppends) > 0) {
			text := ""
			if result.SentKeyframe != nil {
				text = *result.SentKeyframe
			}
			if err := appendSentKeyframeTx(ctx, tx, *result, text, result.HostPromptAppends); err != nil {
				return err
			}
		}
	}
	if err := settleDispatchIntentTx(ctx, tx, operationID, outcome); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return preserveLedgerError(fmt.Errorf("conversation: commit receipt: %w", err))
	}
	committed = true
	conversationLogger(log).Info("conversation receipt", "module", "conversation", "receipt", true,
		"operation_id", operationID, "receipt_id", receiptID, "outcome", outcome,
		"old_generation", currentGeneration, "new_generation", currentGeneration, "head_id", currentHeadID,
		"head_advanced", false)
	return nil
}
