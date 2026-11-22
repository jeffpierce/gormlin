package jobcontrol

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) QualifyJobProducer(ctx context.Context, p seam.JobProducer) (seam.JobProducer, seam.JobParent, error) {
	if a.Sources == nil {
		return p, seam.JobParent{}, problem(seam.CodeJobDenied, "foreground job source authority is unavailable")
	}
	return a.Sources.QualifyJobProducer(ctx, p)
}
func (a *Authority) QualifyJobActor(ctx context.Context, actor seam.JobControlActor) (seam.JobControlActor, error) {
	if a.Sources != nil {
		return a.Sources.QualifyJobActor(ctx, actor)
	}
	return actor, nil
}

func (a *Authority) StartForeground(ctx, parentLifetime context.Context, intent seam.JobStartIntent, spec seam.JobProcessSpec, foreground seam.JobForegroundIntent) (seam.JobForegroundAdmission, error) {
	repo, ok := a.Store.(seam.ForegroundJobRepository)
	// A zero ExecutionDeadline means no time limit: only an explicit
	// timeout_seconds or the parent's own deadline sets one.
	if !ok || parentLifetime == nil {
		return seam.JobForegroundAdmission{}, problem(seam.CodeJobInvalid, "foreground job authority and parent lifetime are required")
	}
	producer, parent, err := a.QualifyJobProducer(ctx, intent.Producer)
	if err != nil {
		return seam.JobForegroundAdmission{}, err
	}
	if !compatibleJobParent(parent, foreground.Parent) {
		return seam.JobForegroundAdmission{}, problem(seam.CodeJobConflict, "foreground parent differs from the accepted source")
	}
	foreground.SourceQualified = true
	intent.Producer = producer
	if err := validateProducer(producer); err != nil {
		return seam.JobForegroundAdmission{}, err
	}
	intent.Owner = a.Owner
	intent.Command.Executable, intent.Command.ResolvedWorkdir = spec.Executable, spec.Workdir
	intent.LaunchTemp = spec.TempDir
	intent.Command.Argv = append([]string(nil), spec.Args...)
	spec.Args, spec.Env = append([]string(nil), spec.Args...), cloneEnv(spec.Env)
	a.admitMu.RLock()
	defer a.admitMu.RUnlock()
	if a.closing.Load() {
		return seam.JobForegroundAdmission{}, problem(seam.CodeJobDenied, "command-job owner is shutting down")
	}
	admission, err := repo.AdmitForeground(ctx, intent, foreground)
	if err != nil {
		return admission, err
	}
	launchCtx, cancel := context.WithCancel(context.Background())
	e := &execution{job: admission.Job, launchCancel: cancel, ready: make(chan struct{}), done: make(chan struct{}), transferred: make(chan struct{}),
		waiter: admission.Waiter.JobWaiterIdentity}
	a.mu.Lock()
	a.live[e.job.JobTarget] = e
	a.wg.Add(1)
	a.controls.Add(1)
	a.mu.Unlock()
	go a.run(launchCtx, e, spec)
	go a.watchForeground(parentLifetime, e, admission.Waiter)
	a.Logger.Info("foreground job admitted", "receipt", true, "job_id", e.job.JobID,
		"job_attempt_id", e.job.JobAttemptID, "operation_id", producer.OperationID,
		"usage_attempt_id", producer.UsageAttemptID, "waiter_id", admission.Waiter.WaiterID,
		"execution_deadline", admission.Waiter.ExecutionDeadline, "time_limit", !admission.Waiter.ExecutionDeadline.IsZero())
	return admission, nil
}

func (a *Authority) WaitForeground(ctx context.Context, actor seam.JobControlActor, target seam.JobWaiterIdentity) (seam.JobForegroundResult, error) {
	repo, ok := a.Store.(seam.ForegroundJobRepository)
	if !ok {
		return seam.JobForegroundResult{}, problem(seam.CodeJobDenied, "foreground waiters are unavailable")
	}
	actor, err := a.QualifyJobActor(ctx, actor)
	if err != nil {
		return seam.JobForegroundResult{}, err
	}
	if _, err = a.Store.Get(ctx, target.JobTarget); err != nil {
		return seam.JobForegroundResult{}, err
	}
	ownerDone, moveTried := false, false
	poll := time.NewTicker(rootExitPoll)
	defer poll.Stop()
	for {
		waiter, err := repo.ReadWaiter(ctx, target)
		if err != nil {
			return seam.JobForegroundResult{}, err
		}
		if waiter.State != seam.JobWaiterAttached {
			status, err := a.Status(ctx, actor, target.JobTarget)
			return seam.JobForegroundResult{Status: status, Waiter: waiter}, err
		}
		e := a.lookup(target.JobTarget)
		if e == nil || ownerDone {
			return seam.JobForegroundResult{}, problem(seam.CodeJobDenied, "foreground owner unavailable; inspect retained recovery state")
		}
	wait:
		for {
			select {
			case <-ctx.Done():
				return seam.JobForegroundResult{}, ctx.Err()
			case <-e.done:
				ownerDone = true
				break wait
			case <-e.transferred:
				break wait
			case <-poll.C:
				// Root gone, descendants alive past the grace: move, don't block.
				if !moveTried && a.moveRootExited(ctx, actor, waiter, e) {
					moveTried = true
					break wait
				}
			}
		}
	}
}

func (a *Authority) ListForeground(ctx context.Context, actor seam.JobControlActor, operation seam.OpaqueID) ([]seam.JobWaiter, error) {
	repo, ok := a.Store.(seam.ForegroundJobRepository)
	if !ok {
		return nil, problem(seam.CodeJobDenied, "foreground waiters are unavailable")
	}
	actor, err := a.QualifyJobActor(ctx, actor)
	if err != nil {
		return nil, err
	}
	if operation == "" {
		return nil, problem(seam.CodeJobInvalid, "exact source operation is required")
	}
	waiters, err := repo.ListWaiters(ctx, actor.Endpoint.PrincipalID, operation)
	if err != nil {
		return nil, err
	}
	visible := make([]seam.JobWaiter, 0, len(waiters))
	for _, waiter := range waiters {
		if _, err := a.Store.Get(ctx, waiter.JobTarget); err != nil {
			return nil, err
		}
		visible = append(visible, waiter)
	}
	return visible, nil
}

func (a *Authority) Detach(ctx context.Context, command seam.JobDetachCommand) (seam.JobDetachAdmission, error) {
	repo, ok := a.Store.(seam.ForegroundJobRepository)
	if !ok {
		return seam.JobDetachAdmission{}, problem(seam.CodeJobDenied, "foreground transfer is unavailable")
	}
	actor, err := a.QualifyJobActor(ctx, command.Actor)
	if err != nil {
		return seam.JobDetachAdmission{}, err
	}
	command.Actor = actor
	a.admitMu.RLock()
	defer a.admitMu.RUnlock()
	if a.closing.Load() {
		return seam.JobDetachAdmission{}, problem(seam.CodeJobDenied, "command-job owner is shutting down")
	}
	if _, err := a.Store.Get(ctx, command.Target.JobTarget); err != nil {
		return seam.JobDetachAdmission{}, err
	}
	admission, err := repo.TransferWaiter(ctx, command, a.Owner)
	if err != nil {
		return admission, err
	}
	if admission.Waiter.TransferReceiptID != "" {
		if e := a.lookup(command.Target.JobTarget); e != nil && e.transferred != nil {
			e.transferOnce.Do(func() { close(e.transferred) })
		}
	}
	a.Logger.Info("foreground transfer observed", "receipt", true, "job_id", admission.Job.JobID,
		"job_attempt_id", admission.Job.JobAttemptID, "waiter_id", admission.Waiter.WaiterID,
		"command_id", command.CommandID, "action_state", admission.Action.State, "refusal", admission.Refusal,
		"execution_deadline_ended", admission.Waiter.TransferReceiptID != "")
	return admission, nil
}

// Parent cancellation and the absolute execution deadline are separate signals,
// and a transfer (the move to the background) ends both. Only the durable
// writer decides which came first; a fence asked for after the transfer is
// refused there, so the moment between the two cannot cancel a moved job.
func (a *Authority) watchForeground(parent context.Context, e *execution, waiter seam.JobWaiter) {
	defer a.controls.Done()
	// No deadline, no timer: the job runs until it ends, moves or is stopped.
	var deadline <-chan time.Time
	if !waiter.ExecutionDeadline.IsZero() {
		timer := time.NewTimer(time.Until(waiter.ExecutionDeadline))
		defer timer.Stop()
		deadline = timer.C
	}
	parentDone := parent.Done()
	for {
		select {
		case <-e.done:
			return
		case <-e.transferred:
			a.Logger.Info("foreground execution deadline ended", "receipt", true, "job_id", e.job.JobID,
				"waiter_id", waiter.WaiterID, "cause", "moved_to_background", "deadline_was", waiter.ExecutionDeadline)
			return
		case <-parentDone:
			parentDone = nil
			a.fenceForeground(e, waiter.JobWaiterIdentity, seam.JobFenceParentCancelled)
		case <-deadline:
			a.fenceForeground(e, waiter.JobWaiterIdentity, seam.JobFenceExecutionDeadline)
			return
		}
	}
}

func (a *Authority) fenceForeground(e *execution, target seam.JobWaiterIdentity, cause string) {
	repo := a.Store.(seam.ForegroundJobRepository)
	for {
		ctx, cancel := durableContext()
		fence, err := repo.FenceForeground(ctx, target, a.Owner, cause)
		cancel()
		if err == nil {
			if fence.Applied && fence.Action != nil {
				a.executeCancel(seam.JobCancelAdmission{Job: fence.Job, Action: *fence.Action})
			}
			a.Logger.Info("foreground lifetime fence observed", "receipt", true, "job_id", e.job.JobID,
				"waiter_id", target.WaiterID, "cause", cause, "applied", fence.Applied, "waiter_state", fence.Waiter.State,
				"decision", fenceDecision(cause, fence))
			return
		}
		a.recordError(e, "foreground_lifetime_fence", err)
		timer := time.NewTimer(time.Second)
		select {
		case <-e.done:
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// fenceDecision names what won: this fence, or the decision the Jobs writer
// found already recorded (a move to the background, the other fence, a
// cancel, shutdown or the job's end). A refused fence is an outcome, not a
// failure, and is never retried.
func fenceDecision(cause string, fence seam.JobForegroundFence) string {
	switch {
	case fence.Applied:
		return cause + "_first"
	case fence.Refusal != "":
		return string(fence.Refusal)
	default:
		return "already_decided"
	}
}

var _ seam.ForegroundCommandJobs = (*Authority)(nil)
var _ seam.JobSourceAuthority = (*Authority)(nil)
