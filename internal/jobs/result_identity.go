package jobs

import (
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateResultIdentity and validateTransferredResult check that a command
// job file's foreground result names this exact job and waiter, before
// ResultOwed (the archive check) reads its delivery.
func validateResultIdentity(b body) error {
	if b.Record.JobID == "" || b.Record.JobAttemptID == "" || b.Record.ReceiptID == "" {
		return fmt.Errorf("command job identity is incomplete")
	}
	w := b.Waiter
	if w != nil && (w.JobTarget != b.Record.JobTarget || w.WaiterID == "") {
		return fmt.Errorf("foreground waiter identity does not match this job")
	}
	return nil
}

func validateTransferredResult(b body) error {
	w := b.Waiter
	if b.Record.State != seam.JobTerminal || w.State != seam.JobWaiterTerminal || w.TransferReceiptID == "" || w.Parent.Conversation.ConversationID == "" || b.Delivery == nil {
		return fmt.Errorf("transferred foreground result is not completely retained")
	}
	result := b.Delivery.Result
	if result.SchemaVersion != seam.JobTerminalResultSchema || result.Source != b.Record.JobTarget || result.SourceReceiptID != b.Record.ReceiptID || result.WaiterID != w.WaiterID ||
		!reflect.DeepEqual(result.Parent, w.Parent) || result.Outcome != b.Record.Outcome || result.ReasonCode != b.Record.ReasonCode || !reflect.DeepEqual(result.Exit, b.Record.Exit) ||
		b.Delivery.ResultID != resultIdentity(result) {
		return fmt.Errorf("retained result does not match the exact job and waiter")
	}
	return nil
}
