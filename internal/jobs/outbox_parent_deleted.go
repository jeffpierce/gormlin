package jobs

import (
	"context"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// jobResultParentDeleted is the held reason of a result whose parent conversation is in neither the active
// folder nor the archive. A deleted chat never comes back, so the result is settled once as undeliverable,
// kept in the job, and not looked for again (JobResultHoldIsFinal).
const jobResultParentDeleted = "job_result_parent_deleted"

// parentArchivedCause matches conversation.ParentArchivedCause: the parent is missing from the active folder
// but is in the archive, so its result waits for it to come back (unarchive starts a recovery pass).
const parentArchivedCause = "conversation_archived"

func parentArchived(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing && typed.UnderlyingCause.Type == parentArchivedCause
}

// parentDeleted: the parent read said missing and the conversation is not in the archive either.
func parentDeleted(err error) bool { return parentGone(err) && !parentArchived(err) }

// settleParentDeleted records, once, that a job's result cannot be delivered because its parent conversation
// was deleted. The result stays in the job file (Jobs and Board show it); any earlier publication receipt is
// kept. One INFO receipt names the job and the conversation.
func (s *Store) settleParentDeleted(ctx context.Context, snapshot body, parent seam.OpaqueID, cause string, notices *[]func()) error {
	finish, err := s.beginMutation(ctx, snapshot.Record.JobID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer func() { *notices = append(*notices, s.detachMutation(finish)...) }()
	fresh, err := s.load(snapshot.Record.JobTarget)
	if err != nil {
		return err
	}
	if fresh.Record.State != seam.JobTerminal || fresh.Record.ReceiptID != snapshot.Record.ReceiptID || fresh.Waiter == nil ||
		snapshot.Waiter == nil || fresh.Waiter.WaiterID != snapshot.Waiter.WaiterID || fresh.Waiter.TransferCommandID != snapshot.Waiter.TransferCommandID ||
		!reflect.DeepEqual(fresh.Waiter.Parent, snapshot.Waiter.Parent) {
		return nil // the job changed while the parent was read; the next pass looks at what it is now
	}
	if fresh.Delivery != nil && fresh.Delivery.State == seam.JobResultDismissed && fresh.Delivery.ReasonCode == "parent_ended" {
		return nil
	}
	if fresh.Delivery != nil && fresh.Delivery.Resolution != nil && fresh.Delivery.Resolution.State == seam.JobResultResolutionPrepared {
		return nil
	}
	if fresh.Delivery != nil && fresh.Delivery.State == seam.JobResultEnrolled && fresh.DeliveryEpoch == s.deliveryEpoch {
		return nil // this run published it; nothing to settle
	}
	prior := "none"
	if fresh.Delivery == nil {
		r, w := fresh.Record, fresh.Waiter
		result := seam.JobTerminalResult{SchemaVersion: seam.JobTerminalResultSchema, Source: r.JobTarget, SourceReceiptID: r.ReceiptID, WaiterID: w.WaiterID,
			Parent: w.Parent, Outcome: r.Outcome, ReasonCode: r.ReasonCode, Exit: cloneExit(r.Exit), ObservedAt: r.UpdatedAt}
		fresh.Delivery = &seam.JobResultOutboxRecord{ResultID: resultIdentity(result), Result: result, CreatedAt: r.UpdatedAt}
	} else {
		prior = string(fresh.Delivery.State) + ":" + fresh.Delivery.ReasonCode
	}
	settledAt := now()
	fresh.Delivery.State, fresh.Delivery.ReasonCode, fresh.Delivery.UpdatedAt = seam.JobResultDismissed, "parent_ended", settledAt
	fresh.Delivery.Resolution = &seam.JobResultResolution{Choice: seam.JobResultChoiceDismiss, Actor: "system",
		State: seam.JobResultResolutionSettled, Cause: "parent_ended", CreatedAt: settledAt, ResolvedAt: settledAt}
	fresh.Delivery.Revision++
	fresh.DeliveryEpoch = ""
	if err := s.saveMutation(fresh); err != nil {
		return err
	}
	if id, queued := s.outboxByJob[fresh.Record.JobTarget]; queued {
		delete(s.outbox, id) // a row queued meanwhile would only be refused by the deleted parent
		delete(s.outboxByJob, fresh.Record.JobTarget)
	}
	jobID, resultID := fresh.Record.JobID, fresh.Delivery.ResultID
	*notices = append(*notices, func() {
		s.log.Info("job result auto-dismissed because parent work ended", "module", "jobs", "receipt", true,
			"job_id", jobID, "result_id", resultID, "parent_conversation_id", parent,
			"parent_operation_id", fresh.Delivery.Result.Parent.OperationID,
			"parent_work_origin_id", fresh.Delivery.Result.Parent.ParentWorkOriginID,
			"choice", seam.JobResultChoiceDismiss, "actor", "system", "cause", "parent_ended",
			"parent_state", seam.JobResultParentConversationGone, "evidence_source", "conversation_lookup",
			"cause_detail", cause, "prior_delivery", prior)
	})
	return nil
}
