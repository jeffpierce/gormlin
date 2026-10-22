package jobs

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) FenceForeground(ctx context.Context, target seam.JobWaiterIdentity, owner seam.HostProcessIdentity, reason string) (seam.JobForegroundFence, error) {
	if err := validateWaiterIdentity(target); err != nil {
		return seam.JobForegroundFence{}, err
	}
	if reason != seam.JobFenceParentCancelled && reason != seam.JobFenceExecutionDeadline {
		return seam.JobForegroundFence{}, jobErr(seam.CodeJobInvalid, "foreground fence reason is invalid")
	}
	tx, err := s.write(ctx)
	if err != nil {
		return seam.JobForegroundFence{}, safeDBError("begin foreground fence", err)
	}
	defer tx.Rollback()
	commandID := stableFenceID(target, reason)
	var actionRaw string
	err = tx.QueryRow(ctx, `SELECT state_json FROM command_job_actions WHERE command_id=? LIMIT 1`, commandID).Scan(&actionRaw)
	if err == nil {
		var action seam.JobAction
		if decode(actionRaw, &action) != nil || action.Receipt.Action != "" || action.Receipt.Waiter == nil || action.Receipt.Waiter.JobTarget != target.JobTarget || action.Receipt.Waiter.WaiterID != target.WaiterID {
			return seam.JobForegroundFence{}, jobErr(seam.CodeJobConflict, "foreground fence ID was reused with different semantics")
		}
		job, readErr := loadJob(ctx, tx, action.Receipt.JobTarget)
		if readErr != nil {
			return seam.JobForegroundFence{}, readErr
		}
		if !sameOwner(job.Owner, owner) {
			return seam.JobForegroundFence{}, jobErr(seam.CodeJobDenied, "foreground fence replay owner does not match job admission")
		}
		waiter, readErr := loadWaiterForJob(ctx, tx, job.JobTarget, target.WaiterID)
		if readErr != nil {
			return seam.JobForegroundFence{}, readErr
		}
		if waiter.FenceReason != reason {
			return seam.JobForegroundFence{}, jobErr(seam.CodeJobConflict, "foreground fence replay reason does not match waiter")
		}
		_ = tx.Rollback()
		return seam.JobForegroundFence{Job: job, Waiter: waiter, Action: &action, Applied: true}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return seam.JobForegroundFence{}, safeDBError("lookup foreground fence", err)
	}
	job, err := loadJob(ctx, tx, target.JobTarget)
	if err != nil {
		return seam.JobForegroundFence{}, err
	}
	if !sameOwner(job.Owner, owner) {
		return seam.JobForegroundFence{}, jobErr(seam.CodeJobDenied, "foreground fence owner does not match job admission")
	}
	waiter, err := loadWaiterForJob(ctx, tx, target.JobTarget, target.WaiterID)
	if err != nil {
		return seam.JobForegroundFence{}, err
	}
	if job.State == seam.JobTerminal || (waiter.State != seam.JobWaiterAttached && waiter.State != seam.JobWaiterTransferred) || job.CancelRequested || job.ShutdownRequested || (reason == seam.JobFenceParentCancelled && waiter.State == seam.JobWaiterTransferred) {
		_ = tx.Rollback()
		return seam.JobForegroundFence{Job: job, Waiter: waiter}, nil
	}
	if err = checkFenceCapacity(ctx, tx, job.JobTarget, target); err != nil {
		return seam.JobForegroundFence{}, err
	}
	created := now()
	job.CancelRequested, job.UpdatedAt = true, created
	job.ControlRevision++
	waiter.FenceReason, waiter.FencedAt, waiter.Revision = reason, created, waiter.Revision+1
	if err = putJob(ctx, tx, job); err != nil {
		return seam.JobForegroundFence{}, err
	}
	if err = putWaiter(ctx, tx, waiter); err != nil {
		return seam.JobForegroundFence{}, err
	}
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: job.Producer.PrincipalID, HostID: job.Producer.HostID}}
	waiterTarget := seam.JobWaiterTarget{JobWaiterIdentity: target, Revision: waiter.Revision}
	action := seam.JobAction{Receipt: seam.JobActionReceipt{JobTarget: job.JobTarget, Waiter: &waiterTarget, CommandID: commandID, ReceiptID: seam.NewOpaqueID(), ActionOperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), Actor: actor, ExpectedRevision: waiter.Revision, AdmittedRevision: job.ControlRevision, CreatedAt: created}, State: seam.JobActionAdmitted, UpdatedAt: created}
	if err = insertAction(ctx, tx, action, string(commandID)); err != nil {
		return seam.JobForegroundFence{}, err
	}
	if err = tx.Commit(); err != nil {
		return seam.JobForegroundFence{}, safeDBError("commit foreground fence", err)
	}
	s.logState(job, "foreground-fence-admitted")
	return seam.JobForegroundFence{Job: job, Waiter: waiter, Action: &action, Applied: true}, nil
}
