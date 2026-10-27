package conversation

// receipt.go — the non-completed receipt path, split from commit.go by the
// wave-4 join for the 300-line house limit when this path gained its
// operations upsert (see RecordReceiptCoordinates).

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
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

// recordReceiptWithResult ends an operation with a non-completed outcome. The
// result, when there is one, becomes a line in the conversation's transcript;
// the in-process reservation is settled. The receipt itself is not stored.
func recordReceiptWithResult(ctx context.Context, l *ledger.Ledger, log *slog.Logger, operationID, receiptID string, outcome string, _ json.RawMessage, _ string, coords RecordReceiptCoordinates, _ uint64, result *seam.Result, fileStores ...*TranscriptFiles) error {
	if l == nil {
		return errors.New("conversation: nil ledger")
	}
	if outcome == "completed" {
		return errors.New("conversation: RecordReceipt cannot record completed outcome")
	}
	if err := guardOriginalDispatchTx(ctx, nil, operationID); err != nil {
		return err
	}
	files, _, err := transcriptFilesForAuthority(ctx, l)
	if err != nil {
		return err
	}
	if len(fileStores) > 0 && fileStores[0] != nil {
		files = fileStores[0]
	}
	head, headErr := transcriptHead(ctx, files, coords.ConversationID)
	if result != nil {
		if err := appendTerminalResultWithFilesTx(ctx, nil, *result, files, "", result.SentKeyframe, result.HostPromptAppends); err != nil {
			return err
		}
	}
	if err := settleDispatchIntentTx(ctx, nil, operationID, outcome); err != nil {
		return err
	}
	attrs := []any{"module", "conversation", "operation_id", operationID, "receipt_id", receiptID, "outcome", outcome,
		"conversation_id", coords.ConversationID, "head_advanced", false}
	if headErr == nil {
		attrs = append(attrs, "generation", head.Generation, "head_id", head.HeadID)
	}
	conversationLogger(log).Info("conversation receipt", attrs...)
	return nil
}
