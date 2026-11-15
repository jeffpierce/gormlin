package jobs

import (
	"context"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// DeleteResultToPreserve returns the exact transferred result whose parent
// transcript must remain protected through the final job removal.
func DeleteResultToPreserve(job jobfiles.Job) (*seam.JobResultOutboxRecord, error) {
	b, err := decodeBody(job, seam.JobTarget{})
	if err != nil {
		return nil, err
	}
	if b.Record.JobID == "" || b.Record.JobAttemptID == "" || b.Record.ReceiptID == "" {
		return nil, fmt.Errorf("command job identity is incomplete")
	}
	w := b.Waiter
	if w == nil {
		if b.Delivery != nil {
			return nil, fmt.Errorf("result delivery exists without its foreground waiter")
		}
		return nil, nil
	}
	if w.JobTarget != b.Record.JobTarget || w.WaiterID == "" {
		return nil, fmt.Errorf("foreground waiter identity does not match this job")
	}
	if w.TransferCommandID == "" {
		return nil, fmt.Errorf("foreground result delivery to its waiting caller is not verified")
	}
	if b.Record.State != seam.JobTerminal || w.State != seam.JobWaiterTerminal || w.TransferReceiptID == "" || w.Parent.Conversation.ConversationID == "" || b.Delivery == nil {
		return nil, fmt.Errorf("transferred foreground result is not completely retained")
	}
	result := b.Delivery.Result
	if result.SchemaVersion != seam.JobTerminalResultSchema || result.Source != b.Record.JobTarget || result.SourceReceiptID != b.Record.ReceiptID || result.WaiterID != w.WaiterID ||
		!reflect.DeepEqual(result.Parent, w.Parent) || result.Outcome != b.Record.Outcome || result.ReasonCode != b.Record.ReasonCode || !reflect.DeepEqual(result.Exit, b.Record.Exit) ||
		b.Delivery.ResultID != resultIdentity(result) {
		return nil, fmt.Errorf("retained result does not match the exact job and waiter")
	}
	return b.Delivery, nil
}

// VerifyDeleteResult is the conservative fallback when the conversation
// lifecycle fence has not been composed. Its verifier cannot pin the proof.
func VerifyDeleteResult(ctx context.Context, job jobfiles.Job, preserved func(context.Context, seam.JobResultOutboxRecord) error) error {
	result, err := DeleteResultToPreserve(job)
	if err != nil || result == nil {
		return err
	}
	if preserved == nil {
		return fmt.Errorf("the parent conversation result verifier is unavailable")
	}
	// The parent transcript may be deleted after a successful read and before
	// job removal. Until the lifecycle lease is joined to the final job CAS,
	// that observation alone cannot establish preservation at deletion time.
	return fmt.Errorf("cannot keep the original parent transcript stable through job deletion; keep or archive this job")
}
