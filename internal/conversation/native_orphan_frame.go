package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateNativeOrphanFrameTx checks that an abandonment frame names a local
// abandonment this process recorded and carries exactly its reply.
func validateNativeOrphanFrameTx(_ context.Context, _ *ledger.WriteTx, frame seam.ConversationFrame) error {
	var reply seam.NativeOrphanReleaseReply
	if err := json.Unmarshal(frame.Payload, &reply); err != nil {
		return err
	}
	base := reply.OrphanReleaseReply
	if base.OperationID != frame.OperationID || base.ConversationID != frame.ConversationID || base.ReceiptID == "" || base.ActionOperationID == "" || base.CommandID == "" || base.Outcome != "abandoned_unknown" || base.RemoteOutcome != "unknown" || reply.Context.ReceiptID != base.ReceiptID || reply.Context.OperationID != base.OperationID || reply.Context.HeadID != base.HeadID || reply.Context.Generation != base.Generation || frame.EventKey != nativeOrphanAction+":"+string(base.ReceiptID) {
		return orphanHeld("native_abandon_frame_identity_invalid", "The native abandonment frame does not match its action receipt.")
	}
	live.mu.Lock()
	saved, ok := live.abandoned[base.OperationID]
	live.mu.Unlock()
	if !ok {
		return orphanHeld("native_abandon_receipt_missing", "The native abandonment has not been recorded.")
	}
	left, _ := json.Marshal(saved)
	if string(left) != string(frame.Payload) {
		return orphanHeld("native_abandon_receipt_mismatch", "The native abandonment frame differs from the recorded abandonment.")
	}
	return nil
}
