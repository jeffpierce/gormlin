package jobs

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// FenceForeground applies a parent-cancelled or deadline fence once per waiter
// and reason; repeating it returns the first action.
func (s *Store) FenceForeground(_ context.Context, target seam.JobWaiterIdentity, owner seam.HostProcessIdentity, reason string) (seam.JobForegroundFence, error) {
	if err := validateWaiterIdentity(target); err != nil {
		return seam.JobForegroundFence{}, err
	}
	if reason != seam.JobFenceParentCancelled && reason != seam.JobFenceExecutionDeadline {
		return seam.JobForegroundFence{}, jobErr(seam.CodeJobInvalid, "foreground fence reason is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.load(target.JobTarget)
	if err != nil {
		return seam.JobForegroundFence{}, err
	}
	job := b.Record
	if !sameOwner(job.Owner, owner) {
		return seam.JobForegroundFence{}, jobErr(seam.CodeJobDenied, "foreground fence owner does not match job admission")
	}
	waiter, err := waiterOf(b, target.WaiterID)
	if err != nil {
		return seam.JobForegroundFence{}, err
	}
	commandID := stableFenceID(target, reason)
	if i := s.findAction(job.JobTarget, commandID); i >= 0 {
		action := s.actions[job.JobTarget][i]
		return seam.JobForegroundFence{Job: job, Waiter: waiter, Action: &action, Applied: true}, nil
	}
	if job.State == seam.JobTerminal || (waiter.State != seam.JobWaiterAttached && waiter.State != seam.JobWaiterTransferred) || job.CancelRequested || job.ShutdownRequested || (reason == seam.JobFenceParentCancelled && waiter.State == seam.JobWaiterTransferred) {
		s.log.Info("foreground fence not applied", "job_id", job.JobID, "waiter_id", waiter.WaiterID, "reason", reason,
			"decision", "already_decided", "job_state", job.State, "waiter_state", waiter.State)
		return seam.JobForegroundFence{Job: job, Waiter: waiter}, nil
	}
	created := now()
	b.Record.CancelRequested, b.Record.UpdatedAt = true, created
	b.Record.ControlRevision++
	waiter.FenceReason, waiter.FencedAt, waiter.Revision = reason, created, waiter.Revision+1
	b.Waiter = &waiter
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: job.Producer.PrincipalID, HostID: job.Producer.HostID}}
	waiterTarget := seam.JobWaiterTarget{JobWaiterIdentity: target, Revision: waiter.Revision}
	action := seam.JobAction{Receipt: seam.JobActionReceipt{JobTarget: job.JobTarget, Waiter: &waiterTarget, CommandID: commandID, ReceiptID: seam.NewOpaqueID(), ActionOperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), Actor: actor, ExpectedRevision: waiter.Revision, AdmittedRevision: b.Record.ControlRevision, CreatedAt: created}, State: seam.JobActionAdmitted, UpdatedAt: created}
	if err = s.addAction(job.JobTarget, action); err != nil {
		return seam.JobForegroundFence{}, err
	}
	if err = s.save(b); err != nil {
		s.actions[job.JobTarget] = s.actions[job.JobTarget][:len(s.actions[job.JobTarget])-1]
		return seam.JobForegroundFence{}, err
	}
	s.logState(b.Record, "foreground-fence-admitted")
	return seam.JobForegroundFence{Job: b.Record, Waiter: waiter, Action: &action, Applied: true}, nil
}
