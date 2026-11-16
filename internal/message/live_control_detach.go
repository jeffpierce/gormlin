package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) attachForegroundWaiters(ctx context.Context, actor seam.LiveControlActor, operation seam.OpaqueID, target *seam.LiveControlTarget) error {
	if a.live == nil || a.live.foreground == nil || target == nil {
		return nil
	}
	waiters, err := a.live.foreground.ListForeground(ctx, jobActor(actor), operation)
	if err != nil {
		return err
	}
	target.ForegroundWaiters = make([]seam.JobWaiterTarget, 0, len(waiters))
	for i := range waiters {
		// A fenced waiter (its deadline fired or its turn stopped) is already
		// ending its job, so it is not offered as something to move.
		if waiters[i].State == seam.JobWaiterAttached && waiters[i].FenceReason == "" {
			target.ForegroundWaiters = append(target.ForegroundWaiters, waiters[i].JobWaiterTarget)
		}
	}
	return nil
}

func jobActor(actor seam.LiveControlActor) seam.JobControlActor {
	out := seam.JobControlActor{OperationID: actor.OperationID, ToolCallID: seam.OpaqueID(actor.ToolCallID)}
	if actor.Endpoint != nil {
		out.Endpoint = *actor.Endpoint
	}
	return out
}

func waiterSelected(target seam.LiveControlTarget, selected *seam.JobWaiterTarget) bool {
	if selected == nil || selected.WaiterID == "" || selected.JobID == "" || selected.JobAttemptID == "" || selected.Revision < 1 {
		return false
	}
	for _, candidate := range target.ForegroundWaiters {
		if candidate == *selected {
			return true
		}
	}
	return false
}

func (a *Authority) applyDetach(ctx context.Context, actor seam.LiveControlActor, v *liveInvocation, current seam.LiveControlTarget, command seam.LiveControlCommand, selected *seam.JobWaiterTarget) (settled seam.LiveControlCommand, err error) {
	var status seam.JobStatus
	// One receipt per Detach decision, whichever branch below settles it.
	defer func() { a.logDetachDecision(actor, command, selected, status.Job, settled, err) }()
	if a.live.foreground == nil || a.live.jobs == nil || !waiterSelected(command.Target, selected) {
		return a.finishControl(ctx, command, noEffectControl(command, "foreground_waiter_stale"))
	}
	a.mu.Lock()
	if v == nil || !v.currentLocked() || a.closing || v.op.cancelRequested || v.target.ControlGeneration != current.ControlGeneration || v.stopCommand != "" || v.detachCommand != "" {
		a.mu.Unlock()
		return a.finishControl(ctx, command, noEffectControl(command, "target_stale_or_busy"))
	}
	v.detachCommand = command.CommandID
	v.target.ControlGeneration++
	a.live.controlWG.Add(1)
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if v.detachCommand == command.CommandID {
			v.detachCommand = ""
		}
		a.mu.Unlock()
		a.live.controlWG.Done()
	}()
	statusCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	observed, statusErr := a.live.jobs.Status(statusCtx, jobActor(actor), selected.JobTarget)
	cancel()
	status = observed
	if statusErr != nil {
		return a.finishControl(ctx, command, noEffectControl(command, "foreground_status_unavailable"))
	}
	if !sameDetachSource(status.Job, current) {
		return a.finishControl(ctx, command, noEffectControl(command, "foreground_source_changed"))
	}
	if status.Waiter != nil && status.Waiter.JobWaiterIdentity != selected.JobWaiterIdentity {
		return a.finishControl(ctx, command, noEffectControl(command, "foreground_waiter_changed"))
	}
	reserveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	_, reserveErr := a.live.store.Reserve(reserveCtx, command.Actor, command.CommandID, command.Target)
	cancel()
	if reserveErr != nil {
		return command, reserveErr
	}
	admission, detachErr := a.live.foreground.Detach(ctx, seam.JobDetachCommand{CommandID: command.CommandID, Target: *selected, Actor: jobActor(actor)})
	result := seam.LiveControlResult{Target: command.Target, Detach: &admission}
	if detachErr != nil {
		return a.finishControl(ctx, command, uncertainDetach(command, &admission))
	}
	if admission.Refusal != "" {
		// The job was already decided (its deadline fired first, a cancel or
		// shutdown, or another move): that outcome stands and nothing was moved.
		result.State, result.NoEffect = seam.LiveControlRefused, true
		result.Reason = detachRefusalReason(admission.Refusal)
	} else if admission.Waiter.State == seam.JobWaiterTransferred || admission.Action.State == seam.JobActionDetached {
		result.State, result.Reason = seam.LiveControlDetached, "transfer_receipt_observed"
	} else {
		result.State, result.NoEffect = seam.LiveControlRefused, true
		result.Reason = "job_completed_before_detach"
	}
	return a.finishControl(ctx, command, result)
}

func detachRefusalReason(refusal seam.JobDetachRefusal) string {
	switch refusal {
	case seam.JobDetachRefusedDeadline:
		return "execution_deadline_before_detach"
	case seam.JobDetachRefusedShutdown:
		return "shutdown_before_detach"
	case seam.JobDetachRefusedMoved:
		return "moved_before_detach"
	default:
		return "cancel_before_detach"
	}
}

func sameDetachSource(job seam.JobRecord, target seam.LiveControlTarget) bool {
	return job.Producer.OperationID == target.OperationID && job.Producer.UsageAttemptID == target.UsageAttemptID
}

func uncertainDetach(command seam.LiveControlCommand, admission ...*seam.JobDetachAdmission) seam.LiveControlResult {
	result := seam.LiveControlResult{State: seam.LiveControlInterrupted, Target: command.Target, Reason: "detach_outcome_not_observed"}
	if len(admission) > 0 && admission[0] != nil && admission[0].Job.JobID != "" {
		result.Detach = admission[0]
	}
	return result
}
