package jobs

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// FenceForeground applies a parent-cancelled or deadline fence once per waiter
// and reason; repeating it returns the first action.
func (s *Store) FenceForeground(ctx context.Context, target seam.JobWaiterIdentity, owner seam.HostProcessIdentity, reason string) (seam.JobForegroundFence, error) {
	ctx, flush := actionNoticeContext(ctx)
	defer flush()
	if err := validateWaiterIdentity(target); err != nil {
		return seam.JobForegroundFence{}, err
	}
	if reason != seam.JobFenceParentCancelled && reason != seam.JobFenceExecutionDeadline {
		return seam.JobForegroundFence{}, jobErr(seam.CodeJobInvalid, "foreground fence reason is invalid")
	}
	// The fence id is derived from the waiter and reason, so the only replay to
	// find is this job's own journal; no other job's files are read.
	commandID := stableFenceID(target, reason)
	if s == nil || s.jobs == nil {
		return seam.JobForegroundFence{}, jobErr(seam.CodeJobInvalid, "job files are unavailable")
	}
	arrived := time.Now()
	finish, err := s.beginMutation(ctx, target.JobID)
	if err != nil {
		return seam.JobForegroundFence{}, err
	}
	waited := time.Since(arrived)
	defer s.unlockMutation(finish)
	looked := time.Now()
	b, action, _, committed, err := s.lockActionLookup(ctx, target.JobTarget, commandID, foregroundAction)
	if err != nil {
		return seam.JobForegroundFence{}, err
	}
	lookupMS := time.Since(looked).Milliseconds()
	job := b.Record
	if !sameOwner(job.Owner, owner) {
		return seam.JobForegroundFence{}, jobErr(seam.CodeJobDenied, "foreground fence owner does not match job admission")
	}
	waiter, err := waiterOf(b, target.WaiterID)
	if err != nil {
		return seam.JobForegroundFence{}, err
	}
	if committed {
		observed := s.observeActionReplay(job.JobTarget, action)
		return seam.JobForegroundFence{Job: job, Waiter: waiter, Action: &observed, Applied: true}, nil
	}
	// A transferred waiter (moved to the background) has neither a parent to
	// follow nor a deadline: this writer recorded the move first, so it won.
	// Likewise a cancel, the other fence, shutdown or the job's end recorded
	// first stands; the fence is refused and names that decision.
	if refusal := decidedFirst(job, &waiter); refusal != "" || waiter.State != seam.JobWaiterAttached {
		if refusal == "" {
			refusal = seam.JobFenceRefusedEnded
		}
		s.afterMutation(func() {
			s.log.Info("foreground fence not applied", "receipt", true, "job_id", job.JobID, "waiter_id", waiter.WaiterID, "reason", reason,
				"decision", refusal, "job_state", job.State, "waiter_state", waiter.State)
		})
		return seam.JobForegroundFence{Job: job, Waiter: waiter, Refusal: refusal}, nil
	}
	uncertainties, err := s.actionIdentityUncertainties(job.JobTarget)
	if err != nil {
		return seam.JobForegroundFence{}, err
	}
	created := now()
	b.Record.CancelRequested, b.Record.UpdatedAt = true, created
	b.Record.ControlRevision++
	waiter.FenceReason, waiter.FencedAt, waiter.Revision = reason, created, waiter.Revision+1
	b.Waiter = &waiter
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: job.Producer.PrincipalID, HostID: job.Producer.HostID}}
	waiterTarget := seam.JobWaiterTarget{JobWaiterIdentity: target, Revision: waiter.Revision}
	action = seam.JobAction{Receipt: seam.JobActionReceipt{JobTarget: job.JobTarget, Waiter: &waiterTarget, CommandID: commandID, ReceiptID: seam.NewOpaqueID(), ActionOperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), Actor: actor, ExpectedRevision: waiter.Revision, AdmittedRevision: b.Record.ControlRevision, CreatedAt: created}, State: seam.JobActionAdmitted, UpdatedAt: created}
	action.Receipt.ReplayIdentityUncertainties = uncertainties
	wrote := time.Now()
	if err = s.commitAction(ctx, &b, action); err != nil {
		return seam.JobForegroundFence{}, err
	}
	recordMS := time.Since(wrote).Milliseconds()
	s.afterMutation(func() {
		s.log.Info("foreground fence recorded", "receipt", true, "job_id", job.JobID, "waiter_id", waiter.WaiterID,
			"reason", reason, "command_id", commandID, "wait_ms", waited.Milliseconds(), "lookup_ms", lookupMS, "record_ms", recordMS)
	})
	s.logState(b.Record, "foreground-fence-admitted")
	return seam.JobForegroundFence{Job: b.Record, Waiter: waiter, Action: &action, Applied: true}, nil
}
