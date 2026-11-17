package message

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

// QueryLiveControl projects one exact invocation after durable actor and source
// qualification. It never resolves a replacement using a saved thread or home.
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

// ControlLive is shared by host-stamped GUI and AI ingress. Replay is answered
// by the durable journal before consulting this process's mutable live owner.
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
	if ctx == nil || a.live == nil {
		return seam.LiveControlCommand{}, errors.New("live control authority unavailable")
	}
	command, err := a.live.store.Begin(ctx, req)
	if err != nil || command.State != seam.LiveControlIntentRecorded {
		return command, err
	}
	var v *liveInvocation
	var current seam.LiveControlTarget
	var handle seam.ProviderLiveControl
	for {
		v, current, handle, err = a.snapshotLiveInvocation(ctx, req.Target.OperationID)
		if req.Action != seam.LiveControlStop || !errors.Is(err, errLiveSnapshotChanged) || ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		return a.finishControl(ctx, command, failedLiveControl(command, "owner_unavailable", "owner", err))
	}
	if req.Action == seam.LiveControlDetach {
		if err := a.attachForegroundWaiters(ctx, req.Actor, req.Target.OperationID, &current); err != nil {
			return a.finishControl(ctx, command, failedLiveControl(command, "waiters_unavailable", "waiters", err))
		}
	}
	qualified, err := a.live.store.Qualify(ctx, req.Actor, current)
	if err != nil {
		return a.finishControl(ctx, command, failedLiveControl(command, "source_qualification_refused", "qualification", err))
	}
	if req.Action == seam.LiveControlDetach && !sameControlTarget(qualified, req.Target) {
		return a.finishControl(ctx, command, noEffectControl(command, "target_changed"))
	}
	if req.Action == seam.LiveControlDetach {
		return a.applyDetach(ctx, req.Actor, v, current, command, req.Waiter)
	}
	if !seam.SameLiveStopOwner(qualified, req.Target) {
		return a.finishControl(ctx, command, noEffectControl(command, "target_changed"))
	}
	a.mu.Lock()
	stale := !v.currentLocked() || a.closing || v.op.cancelRequested
	// Stop remains independently admissible while Detach is doing status/DB I/O.
	// The Jobs writer arbitrates cancellation versus transfer.
	busy := v.stopCommand != ""
	if !stale && !busy {
		v.stopCommand = req.CommandID
		v.target.ControlGeneration++
		a.live.controlWG.Add(1)
	}
	a.mu.Unlock()
	if stale || busy {
		return a.finishControl(ctx, command, noEffectControl(command, "target_stale_or_busy"))
	}
	settlementTransferred := false
	defer func() {
		if !settlementTransferred {
			a.live.controlWG.Done()
		}
		a.mu.Lock()
		if v.stopCommand == req.CommandID {
			v.stopCommand = ""
		}
		a.mu.Unlock()
	}()
	result := a.applyLiveControl(ctx, v, handle, command, current)
	settled, finishErr := a.finishControl(ctx, command, result)
	if result.LocalCancellationRequested && !result.TerminalObserved {
		settlementTransferred = true
		go func() { defer a.live.controlWG.Done(); a.observeStopSettlement(v, handle, command, result) }()
	}
	return settled, finishErr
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
		a.logWith(command.Target.OperationID, command.Target.TraceID).Error("live control settlement retention failed", "receipt", true, "control_command_id", command.CommandID, "registration_id", command.Target.RegistrationID, "cause_type", "control_settlement_failed")
		return command, err
	}
	command.Result, command.State, command.UpdatedAt = &result, result.State, result.FinishedAt
	if result.Failure != nil {
		a.logWith(command.Target.OperationID, command.Target.TraceID).Warn("live control failure observed", "receipt", true, "control_command_id", command.CommandID, "source", result.Failure.Source, "cause_type", result.Failure.Code, "cause", result.Failure.Message)
	}
	a.logWith(command.Target.OperationID, command.Target.TraceID).Info("live control settled", "receipt", true, "control_command_id", command.CommandID, "registration_id", command.Target.RegistrationID, "action", command.Action, "state", result.State, "local_cancel_requested", result.LocalCancellationRequested, "issued", result.Issued, "acknowledged", result.Acknowledged, "terminal_observed", result.TerminalObserved, "reason", result.Reason)
	return command, nil
}
func noEffectControl(command seam.LiveControlCommand, reason string) seam.LiveControlResult {
	return seam.LiveControlResult{State: seam.LiveControlRefused, Target: command.Target, NoEffect: true, Reason: reason}
}
func sameControlTarget(a, b seam.LiveControlTarget) bool {
	a.ForegroundWaiters = nil
	b.ForegroundWaiters = nil
	left, le := json.Marshal(a)
	right, re := json.Marshal(b)
	return le == nil && re == nil && string(left) == string(right)
}
