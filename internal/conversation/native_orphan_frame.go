package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateNativeOrphanFrameTx(ctx context.Context, tx *ledger.WriteTx, frame seam.ConversationFrame) error {
	var reply seam.NativeOrphanReleaseReply
	if err := json.Unmarshal(frame.Payload, &reply); err != nil {
		return err
	}
	base := reply.OrphanReleaseReply
	if base.OperationID != frame.OperationID || base.ConversationID != frame.ConversationID || base.ReceiptID == "" || base.ActionOperationID == "" || base.CommandID == "" || base.Outcome != "abandoned_unknown" || base.RemoteOutcome != "unknown" || reply.Context.ReceiptID != base.ReceiptID || reply.Context.OperationID != base.OperationID || reply.Context.HeadID != base.HeadID || reply.Context.Generation != base.Generation || frame.EventKey != nativeOrphanAction+":"+string(base.ReceiptID) {
		return orphanHeld("native_abandon_frame_identity_invalid", "The native abandonment frame does not match its action receipt.")
	}
	var saved string
	err := tx.QueryRow(ctx, `SELECT a.result_json FROM conversation_actions a JOIN orphan_releases r ON r.command_id=a.command_id WHERE a.command_id=? AND a.action=? AND a.operation_id=? AND a.receipt_id=? AND a.conversation_id=? AND r.source_operation_id=?`, base.CommandID, nativeOrphanAction, base.ActionOperationID, base.ReceiptID, base.ConversationID, base.OperationID).Scan(&saved)
	if errors.Is(err, sql.ErrNoRows) {
		return orphanHeld("native_abandon_receipt_missing", "The native abandonment action receipt has not been retained.")
	}
	if err != nil {
		return err
	}
	if saved != string(frame.Payload) {
		return orphanHeld("native_abandon_receipt_mismatch", "The native abandonment frame differs from its saved action receipt.")
	}
	return nil
}
