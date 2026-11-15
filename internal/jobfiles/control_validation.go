package jobfiles

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type controlBody struct {
	Record seam.JobRecord  `json:"record"`
	Waiter *seam.JobWaiter `json:"waiter,omitempty"`
	Anchor *seam.JobAction `json:"action_anchor,omitempty"`
}

// validateControlTransition grants extra capacity only to an exact command
// cancel, detach or foreground fence, not to a generic envelope replacement.
func validateControlTransition(before, after Job) error {
	if before.ID == "" || before.ID != after.ID || before.Kind != "command" || after.Kind != before.Kind ||
		before.Title != after.Title || before.State != after.State || before.Cause != after.Cause ||
		before.Owner != after.Owner || !before.CreatedAt.Equal(after.CreatedAt) {
		return fmt.Errorf("control envelope identity or metadata changed")
	}
	var old, next controlBody
	if json.Unmarshal(before.Body, &old) != nil || json.Unmarshal(after.Body, &next) != nil || next.Anchor == nil {
		return fmt.Errorf("control envelope body or action is invalid")
	}
	receipt := next.Anchor.Receipt
	if string(next.Record.JobID) != before.ID || next.Record.JobAttemptID == "" || receipt.JobTarget != next.Record.JobTarget ||
		receipt.CommandID == "" || receipt.ReceiptID == "" || receipt.ActionOperationID == "" || receipt.TraceID == "" ||
		receipt.AdmittedRevision != next.Record.ControlRevision || receipt.CreatedAt.IsZero() || next.Anchor.UpdatedAt.IsZero() {
		return fmt.Errorf("control action identity is incomplete")
	}
	if (next.Record.Producer.PrincipalID != "" && receipt.Actor.Endpoint.PrincipalID != next.Record.Producer.PrincipalID) ||
		(next.Record.Producer.HostID != "" && receipt.Actor.Endpoint.HostID != next.Record.Producer.HostID) {
		return fmt.Errorf("control action actor does not match its job")
	}
	if err := sameFieldsExcept(before.Body, after.Body, "record", "waiter", "action_anchor"); err != nil {
		return err
	}
	oldRecord, nextRecord, err := nestedFields(before.Body, after.Body, "record")
	if err != nil {
		return err
	}
	if err = sameFieldsExcept(oldRecord, nextRecord, "cancel_requested", "control_revision", "updated_at"); err != nil {
		return err
	}
	changedCancel := old.Record.CancelRequested != next.Record.CancelRequested
	if changedCancel {
		if old.Record.State == seam.JobTerminal || old.Record.CancelRequested || !next.Record.CancelRequested || next.Record.ControlRevision != old.Record.ControlRevision+1 || next.Record.UpdatedAt.IsZero() {
			return fmt.Errorf("control cancellation transition is invalid")
		}
	} else if old.Record.ControlRevision != next.Record.ControlRevision || !old.Record.UpdatedAt.Equal(next.Record.UpdatedAt) {
		return fmt.Errorf("control changed record without cancellation")
	}
	if receipt.Action == "detach" {
		if changedCancel || receipt.Waiter == nil || old.Waiter == nil || next.Waiter == nil || receipt.Waiter.JobWaiterIdentity != old.Waiter.JobWaiterIdentity {
			return fmt.Errorf("detach identity or cancellation is invalid")
		}
		if next.Anchor.State == seam.JobActionCompletedBeforeDetach {
			if (old.Record.State != seam.JobTerminal && old.Waiter.State != seam.JobWaiterTerminal) || !reflect.DeepEqual(old.Waiter, next.Waiter) {
				return fmt.Errorf("completed detach changed waiter")
			}
			return sameOptionalWaiter(before.Body, after.Body)
		}
		if next.Anchor.State != seam.JobActionDetached || old.Waiter.State != seam.JobWaiterAttached || next.Waiter.State != seam.JobWaiterTransferred ||
			next.Waiter.Revision != old.Waiter.Revision+1 || next.Waiter.TransferCommandID != receipt.CommandID ||
			next.Waiter.TransferReceiptID != receipt.ReceiptID || next.Waiter.TransferredAt.IsZero() {
			return fmt.Errorf("detach waiter transition is invalid")
		}
		return compareWaiterFields(before.Body, after.Body, "state", "revision", "transfer_command_id", "transfer_receipt_id", "transferred_at")
	}
	if receipt.Action != "" && receipt.Action != "cancel" {
		return fmt.Errorf("unsupported control action")
	}
	if receipt.Waiter == nil {
		if next.Anchor.State != seam.JobActionAdmitted && next.Anchor.State != seam.JobActionCompleted {
			return fmt.Errorf("cancel action state is invalid")
		}
		if !changedCancel && !old.Record.CancelRequested && old.Record.State != seam.JobTerminal {
			return fmt.Errorf("cancel did not apply to an eligible job")
		}
		return sameOptionalWaiter(before.Body, after.Body)
	}
	if old.Waiter == nil || next.Waiter == nil || receipt.Waiter.JobWaiterIdentity != old.Waiter.JobWaiterIdentity || !changedCancel ||
		next.Waiter.Revision != old.Waiter.Revision+1 || next.Waiter.FencedAt.IsZero() ||
		receipt.Waiter.Revision != next.Waiter.Revision || next.Anchor.State != seam.JobActionAdmitted ||
		(next.Waiter.FenceReason != seam.JobFenceParentCancelled && next.Waiter.FenceReason != seam.JobFenceExecutionDeadline) {
		return fmt.Errorf("foreground fence transition is invalid")
	}
	return compareWaiterFields(before.Body, after.Body, "revision", "fence_reason", "fenced_at")
}

func sameOptionalWaiter(before, after []byte) error {
	return compareWaiterFields(before, after)
}

func compareWaiterFields(before, after []byte, allowed ...string) error {
	a, b, err := nestedFields(before, after, "waiter")
	if err != nil {
		return err
	}
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	return sameFieldsExcept(a, b, allowed...)
}

func nestedFields(before, after []byte, key string) ([]byte, []byte, error) {
	var a, b map[string]json.RawMessage
	if json.Unmarshal(before, &a) != nil || json.Unmarshal(after, &b) != nil {
		return nil, nil, fmt.Errorf("control body is unreadable")
	}
	if (len(a[key]) == 0) != (len(b[key]) == 0) {
		return nil, nil, fmt.Errorf("control changed %s presence", key)
	}
	return a[key], b[key], nil
}

func sameFieldsExcept(before, after []byte, allowed ...string) error {
	var a, b map[string]json.RawMessage
	if json.Unmarshal(before, &a) != nil || json.Unmarshal(after, &b) != nil {
		return fmt.Errorf("control object is unreadable")
	}
	for _, key := range allowed {
		delete(a, key)
		delete(b, key)
	}
	if len(a) != len(b) {
		return fmt.Errorf("control changes unrelated fields")
	}
	for key, av := range a {
		bv, ok := b[key]
		if !ok || !equalJSON(av, bv) {
			return fmt.Errorf("control changes unrelated field %s", key)
		}
	}
	return nil
}

func equalJSON(a, b []byte) bool {
	var av, bv any
	da, db := json.NewDecoder(bytes.NewReader(a)), json.NewDecoder(bytes.NewReader(b))
	da.UseNumber()
	db.UseNumber()
	return da.Decode(&av) == nil && db.Decode(&bv) == nil && reflect.DeepEqual(av, bv)
}
