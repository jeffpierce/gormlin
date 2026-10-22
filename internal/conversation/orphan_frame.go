package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A release frame cannot manufacture recovery merely by naming its schema.
// Its immutable action receipt and both observations must already be retained
// in the same transaction before this frame is appended.
func validateOrphanReleaseFrameTx(ctx context.Context, tx *ledger.WriteTx, frame seam.ConversationFrame) error {
	var reply seam.OrphanReleaseReply
	if err := json.Unmarshal(frame.Payload, &reply); err != nil {
		return err
	}
	if reply.OperationID != frame.OperationID || reply.ConversationID != frame.ConversationID || reply.ReceiptID == "" || reply.ActionOperationID == "" || reply.CommandID == "" || reply.Outcome != "released_uncertain" || reply.RemoteOutcome != "unknown" || frame.EventKey != orphanReleaseAction+":"+string(reply.ReceiptID) {
		return orphanHeld("release_frame_identity_invalid", "The release frame does not match its recovery action.")
	}
	var saved string
	err := tx.QueryRow(ctx, `SELECT a.result_json FROM conversation_actions a JOIN orphan_releases r ON r.command_id=a.command_id
		JOIN orphan_observations p ON p.observation_id=r.prior_observation_id
		JOIN orphan_observations f ON f.observation_id=r.fresh_observation_id
		WHERE a.command_id=? AND a.action=? AND a.operation_id=? AND a.receipt_id=? AND a.conversation_id=? AND r.source_operation_id=?`, reply.CommandID, orphanReleaseAction, reply.ActionOperationID, reply.ReceiptID, reply.ConversationID, reply.OperationID).Scan(&saved)
	if errors.Is(err, sql.ErrNoRows) {
		return orphanHeld("release_receipt_missing", "The release action receipt has not been retained.")
	}
	if err != nil {
		return err
	}
	if saved != string(frame.Payload) {
		return orphanHeld("release_receipt_mismatch", "The release frame differs from the saved recovery receipt.")
	}
	return nil
}
