package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reconcileDetachedRead only observes the exact admitted job action. It never
// retries Detach: a cold read may settle an uncertain journal from the durable
// Jobs action/status projection, but it cannot create a new provider effect.
func (a *Authority) reconcileDetachedRead(ctx context.Context, actor seam.LiveControlActor, command seam.LiveControlCommand) (seam.LiveControlCommand, error) {
	if command.Action != seam.LiveControlDetach || command.Waiter == nil || a.live == nil || a.live.jobs == nil {
		return command, nil
	}
	if command.Result != nil && (command.Result.State == seam.LiveControlDetached || command.Result.TerminalObserved || command.Result.NoEffect) {
		return command, nil
	}
	statusCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	status, err := a.live.jobs.Status(statusCtx, jobActor(actor), command.Waiter.JobTarget)
	if err != nil {
		return command, err
	}
	if !sameDetachSource(status.Job, command.Target) {
		return command, nil
	}
	var matched *seam.JobAction
	for i := range status.Actions {
		action := &status.Actions[i]
		if action.Receipt.CommandID != command.CommandID || action.Receipt.Waiter == nil || *action.Receipt.Waiter != *command.Waiter {
			continue
		}
		matched = action
		break
	}
	if matched == nil {
		return command, nil
	}
	result := seam.LiveControlResult{Target: command.Target}
	switch matched.State {
	case seam.JobActionDetached:
		if status.Waiter == nil || (status.Waiter.State != seam.JobWaiterTransferred &&
			!(status.Waiter.State == seam.JobWaiterTerminal && status.Waiter.TransferCommandID == command.CommandID && status.Waiter.TransferReceiptID == matched.Receipt.ReceiptID)) {
			return command, nil
		}
		result.State, result.Reason = seam.LiveControlDetached, "transfer_receipt_reconciled"
		result.Detach = &seam.JobDetachAdmission{Job: status.Job, Waiter: *status.Waiter, Action: *matched, Replayed: true}
	case seam.JobActionCompletedBeforeDetach:
		result.State, result.NoEffect, result.Reason = seam.LiveControlRefused, true, "job_completed_before_detach_reconciled"
		result.Detach = &seam.JobDetachAdmission{Job: status.Job, Action: *matched, Replayed: true}
		if status.Waiter != nil {
			result.Detach.Waiter = *status.Waiter
		}
	default:
		return command, nil
	}
	settled, finishErr := a.finishControl(ctx, command, result)
	if finishErr != nil {
		return command, finishErr
	}
	return settled, nil
}
