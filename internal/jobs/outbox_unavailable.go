package jobs

import (
	"context"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Keep an inspectable cause while the parent transcript is unreadable. The
// recovery cursor still retries it, without putting an unverified item in the
// runnable delivery queue.
func (s *Store) retainUnreadableParent(ctx context.Context, snapshot body, notices *[]func()) error {
	finish, err := s.beginMutation(ctx, snapshot.Record.JobID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer func() { *notices = append(*notices, s.detachMutation(finish)...) }()
	fresh, err := s.loadRetained(snapshot.Record.JobTarget)
	if err != nil {
		return err
	}
	if fresh.Record.State != seam.JobTerminal || fresh.Record.ReceiptID != snapshot.Record.ReceiptID || fresh.Waiter == nil || snapshot.Waiter == nil || fresh.Waiter.WaiterID != snapshot.Waiter.WaiterID || fresh.Waiter.TransferCommandID == "" || fresh.Waiter.TransferCommandID != snapshot.Waiter.TransferCommandID || fresh.Waiter.TransferReceiptID != snapshot.Waiter.TransferReceiptID || !reflect.DeepEqual(fresh.Waiter.Parent, snapshot.Waiter.Parent) {
		return nil
	}
	if fresh.Delivery != nil && (fresh.Delivery.State == seam.JobResultEnrolled || (fresh.Delivery.State == seam.JobResultHeld && fresh.Delivery.ReasonCode == "job_result_source_evidence_unavailable")) {
		return nil
	}
	if fresh.Delivery == nil {
		r, w := fresh.Record, fresh.Waiter
		result := seam.JobTerminalResult{SchemaVersion: seam.JobTerminalResultSchema, Source: r.JobTarget, SourceReceiptID: r.ReceiptID, WaiterID: w.WaiterID, Parent: w.Parent, Outcome: r.Outcome, ReasonCode: r.ReasonCode, Exit: cloneExit(r.Exit), ObservedAt: r.UpdatedAt}
		fresh.Delivery = &seam.JobResultOutboxRecord{ResultID: resultIdentity(result), Result: result, CreatedAt: r.UpdatedAt}
	}
	fresh.Delivery.State = seam.JobResultHeld
	fresh.Delivery.ReasonCode = "job_result_source_evidence_unavailable"
	fresh.Delivery.UpdatedAt = now()
	fresh.Delivery.Revision++
	return s.saveMutation(fresh)
}
