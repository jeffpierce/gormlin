package jobs

import (
	"context"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) settleParentEnded(ctx context.Context, snapshot body, status seam.JobResultParentStatus, notices *[]func()) error {
	if snapshot.Delivery == nil {
		return nil
	}
	finish, err := s.beginMutation(ctx, snapshot.Record.JobID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer func() {
		if notices != nil {
			*notices = append(*notices, s.detachMutation(finish)...)
		} else {
			s.unlockMutation(finish)
		}
	}()
	fresh, err := s.loadRetained(snapshot.Record.JobTarget)
	if err != nil {
		return err
	}
	if fresh.Record.State != seam.JobTerminal || fresh.Record.ReceiptID != snapshot.Record.ReceiptID ||
		fresh.Delivery == nil || fresh.Delivery.ResultID != snapshot.Delivery.ResultID ||
		fresh.Delivery.State != seam.JobResultHeld || !reflect.DeepEqual(fresh.Delivery.Result.Parent, snapshot.Delivery.Result.Parent) {
		return nil
	}
	if fresh.Delivery.Resolution != nil && fresh.Delivery.Resolution.State == seam.JobResultResolutionPrepared {
		return nil // finish the operator's already-admitted delivery using its stable inbox item id
	}
	now := now()
	fresh.Delivery.State = seam.JobResultDismissed
	fresh.Delivery.ReasonCode = "parent_ended"
	fresh.Delivery.Resolution = &seam.JobResultResolution{Choice: seam.JobResultChoiceDismiss, Actor: "system",
		State: seam.JobResultResolutionSettled, Cause: "parent_ended", CreatedAt: now, ResolvedAt: now}
	fresh.Delivery.UpdatedAt = now
	fresh.Delivery.Revision++
	fresh.DeliveryEpoch = ""
	if err := s.saveMutation(fresh); err != nil {
		return err
	}
	if id, queued := s.outboxByJob[fresh.Record.JobTarget]; queued {
		delete(s.outbox, id)
		delete(s.outboxByJob, fresh.Record.JobTarget)
	}
	jobID, resultID, parent := fresh.Record.JobID, fresh.Delivery.ResultID, fresh.Delivery.Result.Parent
	notice := func() {
		s.log.Info("job result auto-dismissed because parent work ended", "module", "jobs", "receipt", true,
			"result_id", resultID, "job_id", jobID, "parent_conversation_id", parent.Conversation.ConversationID,
			"parent_operation_id", parent.OperationID, "parent_work_origin_id", parent.ParentWorkOriginID,
			"choice", seam.JobResultChoiceDismiss, "actor", "system", "cause", "parent_ended",
			"parent_state", status.State, "evidence_source", status.EvidenceSource,
			"parent_run_id", status.RunID, "parent_task_id", status.TaskID, "parent_attempt_id", status.AttemptID)
	}
	if notices != nil {
		*notices = append(*notices, notice)
	} else {
		s.afterMutation(notice)
	}
	return nil
}

func resultResolutionRefusal(cause string) error {
	return seam.TypedError{Code: seam.CodeJobConflict, Message: "The held result cannot be delivered.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/jobs", Type: cause}}
}

func alreadyResolvedReply(row body) seam.HeldJobResultResolveReply {
	resolution := row.Delivery.Resolution
	return resolutionReply(row, *resolution, "already_resolved")
}

func resolutionReply(row body, resolution seam.JobResultResolution, disposition string) seam.HeldJobResultResolveReply {
	parent := row.Delivery.Result.Parent
	return seam.HeldJobResultResolveReply{ResultID: row.Delivery.ResultID, JobID: row.Record.JobID,
		ParentConversationID: parent.Conversation.ConversationID, ParentOperationID: parent.OperationID,
		ParentWorkOriginID: idValue(parent.ParentWorkOriginID), Choice: resolution.Choice, Actor: resolution.Actor,
		Disposition: disposition, InboxItemID: resolution.InboxItemID, DuplicateAccepted: resolution.DuplicateAccepted}
}

func idValue(id *seam.OpaqueID) seam.OpaqueID {
	if id == nil {
		return ""
	}
	return *id
}
