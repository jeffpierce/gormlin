package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// stopClaim is what one Stop found, decided under Authority.mu in a single
// step so that two Stops racing each other cannot both act.
type stopClaim struct {
	disposition     string
	inFlight        bool
	op              *opState
	v               *liveInvocation
	handle          seam.ProviderLiveControl
	target          seam.LiveControlTarget
	cancel          context.CancelFunc
	cancelCause     context.CancelCauseFunc
	dispatchStarted bool
}

// claimStop finds the operation's owner and, when nothing has asked it to stop
// yet, marks it stopping. It reads the registered owner as it is now: there is
// no target to compare, so nothing can be "stale".
func (a *Authority) claimStop(operation seam.OpaqueID, cause CancellationCause) stopClaim {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := stopClaim{target: seam.LiveControlTarget{OperationID: operation}}
	op := a.inFlight[operation]
	if op == nil {
		return c
	}
	c.inFlight, c.op, c.dispatchStarted = true, op, op.dispatchStarted
	if v := a.live.invocations[operation]; v != nil && v.currentLocked() {
		c.v, c.handle, c.target = v, v.handle, cloneLiveControlTarget(v.target)
	}
	if op.cancelRequested && op.cancellationCause != cancellationCauseSteer {
		c.disposition = seam.LiveDispositionAlreadyStopping
		return c
	}
	op.cancelRequested, op.shutdownCancellation = true, false
	op.noteCancellationCause(cause)
	if c.v != nil && c.v.ordinary && c.v.host != nil {
		c.v.host.stopRequested = true
		c.v.host.phase = "stopping"
		c.v.target.Host = ptrLiveHost(c.v.host.hostSnapshot())
	}
	c.cancel, c.cancelCause = op.cancelFunc, op.cancelCauseFunc
	c.disposition = seam.LiveDispositionActed
	return c
}

// stopLive stops one operation by id. It cancels the operation first and
// records afterwards; a Stop that finds the operation already stopping, or
// already over, succeeds without doing anything.
func (a *Authority) stopLive(ctx context.Context, req seam.LiveControlBegin, arrived time.Time) (seam.LiveControlCommand, error) {
	operation := req.Target.OperationID
	a.logControlArrived(req)
	known, err := a.live.store.AuthorizeControl(ctx, req.Actor, operation)
	if err != nil {
		a.logWith(operation, "").Warn("live control actor refused", "receipt", true, "control_command_id", req.CommandID, "action", req.Action, "cause", err.Error())
		return seam.LiveControlCommand{}, err
	}
	request := seam.CancelRequest{Actor: liveControlActor(req.Actor), Via: "live_control.stop", Reason: "stop requested"}
	ctx = seam.WithCancelActor(ctx, request.Actor, request.Via)
	cause := CancellationCause(request.Describe())
	request.Cause = cause
	claim := a.claimStop(operation, cause)
	if claim.disposition == seam.LiveDispositionActed {
		// claimStop marked the operation cancelling under Authority.mu, now released.
		a.notifyWork(claim.op.conversationID)
	}
	if !claim.inFlight {
		disposition, reason := seam.LiveDispositionAlreadyEnded, "operation_already_ended"
		if !known {
			disposition, reason = seam.LiveDispositionNotFound, "operation_not_found"
		}
		a.logControlDecided(req, arrived, disposition, "operation_known", known)
		return a.settleControl(newControlCommand(req, claim.target, nil), noOpResult(disposition, reason), arrived, nil), nil
	}
	a.logControlDecided(req, arrived, claim.disposition, "live_owner", claim.v != nil, "native_handle", claim.handle != nil)
	command := newControlCommand(req, claim.target, nil)
	if claim.disposition != seam.LiveDispositionActed {
		return a.settleControl(command, noOpResult(claim.disposition, "operation_already_stopping"), arrived, nil), nil
	}
	result := a.applyStop(ctx, claim, command, request)
	return a.settleControl(command, result, arrived, func(recorded seam.LiveControlCommand) {
		if result.LocalCancellationRequested && !result.TerminalObserved && claim.v != nil {
			a.observeStopSettlement(claim.v, claim.handle, recorded, result)
		}
	}), nil
}

// applyStop is the Stop effect. The host operation is cancelled first; a
// native route then also gets its own Stop. Both are requests the operation
// finishes on its own, so a failed native Stop is a recorded cause, not a
// reason to undo the cancel.
func (a *Authority) applyStop(ctx context.Context, claim stopClaim, command seam.LiveControlCommand, request seam.CancelRequest) seam.LiveControlResult {
	result := seam.LiveControlResult{Target: command.Target, Disposition: seam.LiveDispositionActed, LocalCancellationRequested: true}
	claim.op.turn.NoteCancelRequest(request)
	if claim.cancelCause != nil {
		claim.cancelCause(request)
	} else if claim.cancel != nil {
		claim.cancel()
	}
	if claim.dispatchStarted {
		a.leaveTurnChildrenRunning(claim.op, "live_control")
	}
	if claim.handle != nil {
		expected := cleanProviderLiveState(claim.handle.Snapshot())
		native, err := claim.handle.Apply(ctx, seam.ProviderLiveCommand{CommandID: command.CommandID, Expected: expected, Action: seam.ProviderLiveStop},
			func(context.Context) error { return nil })
		result.Issued, result.Acknowledged, result.TerminalObserved = native.Issued, native.Acknowledged, native.TerminalObserved
		result.ReturnedTurnID, result.TerminalStatus = native.ReturnedTurnID, native.TerminalStatus
		result.ObservedProvider, result.Reason = cleanProviderLiveState(native.State), native.Reason
		stale := !native.Issued && !native.Acknowledged && !native.TerminalObserved && native.Reason == "control_target_stale_or_unavailable"
		switch {
		case err != nil && stale:
			result.Failure = liveControlFailure("provider_snapshot", err)
		case err != nil:
			result.Failure = liveControlFailure("provider_apply", err)
		case stale:
			result.Failure = liveControlFailure("provider_snapshot", errors.New(native.Reason))
		}
	}
	switch {
	case result.TerminalObserved:
		result.State = seam.LiveControlTerminal
	case result.Acknowledged:
		result.State = seam.LiveControlAcknowledged
	default:
		result.State, result.Reason = seam.LiveControlIssued, "local_cancellation_requested"
	}
	return result
}
