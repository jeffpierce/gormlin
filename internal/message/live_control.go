package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// QueryLiveControl projects one exact invocation after durable actor and source
// qualification. It never resolves a replacement using a saved thread or home.
// It is a read: Stop and Detach do not need its answer first.
func (a *Authority) QueryLiveControl(ctx context.Context, actor seam.LiveControlActor, operation seam.OpaqueID) (seam.LiveControlTarget, error) {
	v, target, _, err := a.snapshotLiveInvocation(ctx, operation)
	if err != nil {
		return seam.LiveControlTarget{}, err
	}
	qualified, err := a.live.store.Qualify(ctx, actor, target)
	if err != nil {
		return seam.LiveControlTarget{}, err
	}
	if err := a.attachForegroundWaiters(ctx, actor, operation, &qualified); err != nil {
		return seam.LiveControlTarget{}, err
	}
	a.mu.Lock()
	valid := v.currentLocked() && !a.closing && v.target.ControlGeneration == target.ControlGeneration
	a.mu.Unlock()
	if !valid {
		return seam.LiveControlTarget{}, errors.New("live invocation changed during qualification")
	}
	return qualified, nil
}

// ControlLive is shared by host-stamped GUI and AI ingress. Stop and Detach
// name only the operation (Detach also the waiting command); the host finds
// the live owner or waiter itself, acts at once, and records the control
// afterwards. Neither compares a target, a generation or a revision, and a
// repeat is a success whose disposition says what it found.
func (a *Authority) ControlLive(ctx context.Context, req seam.LiveControlBegin) (seam.LiveControlCommand, error) {
	if ctx == nil {
		return seam.LiveControlCommand{}, errors.New("live control context unavailable")
	}
	if req.Action == seam.LiveControlSteer {
		store, ok := a.store.(seam.InboxControlStore)
		if !ok {
			return seam.LiveControlCommand{}, errors.New("conversation inbox steering is unavailable")
		}
		return a.controlInboxSteer(ctx, store, req)
	}
	if a.live == nil {
		return seam.LiveControlCommand{}, errors.New("live control authority unavailable")
	}
	if req.CommandID == "" || req.Target.OperationID == "" {
		return seam.LiveControlCommand{}, errors.New("live control needs a command id and the operation to control")
	}
	arrived := time.Now()
	switch req.Action {
	case seam.LiveControlStop:
		return a.stopLive(ctx, req, arrived)
	case seam.LiveControlDetach:
		return a.detachLive(ctx, req, arrived)
	}
	return seam.LiveControlCommand{}, errors.New("live control action must be stop, steer or detach")
}

func (a *Authority) ReadLiveControl(ctx context.Context, actor seam.LiveControlActor, command seam.OpaqueID) (seam.LiveControlCommand, error) {
	if a.live == nil {
		return seam.LiveControlCommand{}, errors.New("live control authority unavailable")
	}
	loaded, err := a.live.store.Load(ctx, actor, command)
	if err != nil {
		// A steer delivered at once is settled when it returns; it is read
		// back from this process's record of it.
		a.mu.Lock()
		now, delivered := a.steersNow[command]
		a.mu.Unlock()
		if delivered {
			return now, nil
		}
		return loaded, err
	}
	return a.reconcileDetachedRead(ctx, actor, loaded)
}

func (a *Authority) LiveControlHistory(ctx context.Context, actor seam.LiveControlActor, query seam.LiveControlHistoryQuery) ([]seam.LiveControlReceipt, error) {
	if a.live == nil {
		return nil, errors.New("live control authority unavailable")
	}
	return a.live.store.History(ctx, actor, query)
}
func (a *Authority) finishControl(ctx context.Context, command seam.LiveControlCommand, result seam.LiveControlResult) (seam.LiveControlCommand, error) {
	result.Target = command.Target
	result.FinishedAt = time.Now().UTC()
	capture, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err := a.live.store.Finish(capture, command.Actor, command.CommandID, result)
	if err != nil {
		a.logWith(command.Target.OperationID, command.Target.TraceID).Error("live control settlement retention failed", "receipt", true, "control_command_id", command.CommandID, "registration_id", command.Target.RegistrationID, "cause_type", "control_settlement_failed", "cause", err.Error())
		return command, err
	}
	command.Result, command.State, command.UpdatedAt = &result, result.State, result.FinishedAt
	if result.Failure != nil {
		a.logWith(command.Target.OperationID, command.Target.TraceID).Warn("live control failure observed", "receipt", true, "control_command_id", command.CommandID, "source", result.Failure.Source, "cause_type", result.Failure.Code, "cause", result.Failure.Message)
	}
	a.logWith(command.Target.OperationID, command.Target.TraceID).Info("live control settled", "receipt", true, "control_command_id", command.CommandID, "registration_id", command.Target.RegistrationID, "action", command.Action, "state", result.State, "local_cancel_requested", result.LocalCancellationRequested, "issued", result.Issued, "acknowledged", result.Acknowledged, "terminal_observed", result.TerminalObserved, "reason", result.Reason)
	return command, nil
}
