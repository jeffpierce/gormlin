package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A release frame cannot manufacture recovery merely by naming its schema.
// The release this process recorded, with both of its owner observations,
// must exist and carry the same payload before the frame is appended.
func validateOrphanReleaseFrameTx(_ context.Context, _ *ledger.WriteTx, frame seam.ConversationFrame) error {
	var reply seam.OrphanReleaseReply
	if err := json.Unmarshal(frame.Payload, &reply); err != nil {
		return err
	}
	if reply.OperationID != frame.OperationID || reply.ConversationID != frame.ConversationID || reply.ReceiptID == "" || reply.ActionOperationID == "" || reply.CommandID == "" || reply.Outcome != "released_uncertain" || reply.RemoteOutcome != "unknown" || frame.EventKey != orphanReleaseAction+":"+string(reply.ReceiptID) {
		return orphanHeld("release_frame_identity_invalid", "The release frame does not match its recovery action.")
	}
	rec, ok := orphanReleaseByCommand(reply.CommandID)
	if !ok || rec.SourceOperationID != reply.OperationID || rec.Reply.ReceiptID != reply.ReceiptID || rec.Reply.ActionOperationID != reply.ActionOperationID || rec.Reply.ConversationID != reply.ConversationID {
		return orphanHeld("release_receipt_missing", "The release action receipt has not been retained.")
	}
	if _, ok := orphanObservation(rec.PriorObservationID); !ok {
		return orphanHeld("release_receipt_missing", "The release action's prior owner observation is not retained.")
	}
	if _, ok := orphanObservation(rec.FreshObservationID); !ok {
		return orphanHeld("release_receipt_missing", "The release action's fresh owner observation is not retained.")
	}
	if rec.Raw != string(frame.Payload) {
		return orphanHeld("release_receipt_mismatch", "The release frame differs from the recorded recovery receipt.")
	}
	return nil
}
