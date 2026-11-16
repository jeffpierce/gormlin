package message

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) applyLiveControl(ctx context.Context, v *liveInvocation, handle seam.ProviderLiveControl, command seam.LiveControlCommand, current seam.LiveControlTarget) seam.LiveControlResult {
	result := seam.LiveControlResult{Target: command.Target}
	reserved := false
	beforeCalled := false
	var reservationErr error
	before := func(reserveCtx context.Context) error {
		beforeCalled = true
		// This is a fresh, one-shot control reservation, never usage MarkEffect.
		a.mu.Lock()
		validOwner := v.currentLocked() && !a.closing && !v.op.cancelRequested && v.stopCommand == command.CommandID && seam.SameLiveStopOwner(command.Target, v.target)
		reservationTarget := cloneLiveControlTarget(v.target)
		a.mu.Unlock()
		if !validOwner {
			return errors.New("live control owner changed before reservation")
		}
		if err := a.live.store.BeforeEffect(reserveCtx, command.Actor, command.CommandID, reservationTarget); err != nil {
			reservationErr = err
			return err
		}
		reserved = true
		a.mu.Lock()
		valid := v.currentLocked() && !a.closing && !v.op.terminal && !v.op.cancelRequested
		valid = valid && command.Action == seam.LiveControlStop && v.stopCommand == command.CommandID
		var cancel context.CancelFunc
		var cancelCause context.CancelCauseFunc
		if valid && command.Action == seam.LiveControlStop {
			v.op.cancelRequested = true
			v.op.cancellationCause = CancellationCauseOperatorStop
			if v.ordinary && v.host != nil {
				v.host.stopRequested = true
				v.host.phase = "stopping"
				v.target.Host = ptrLiveHost(v.host.hostSnapshot())
			}
			cancel = v.op.cancelFunc
			cancelCause = v.op.cancelCauseFunc
			result.LocalCancellationRequested = true
		}
		a.mu.Unlock()
		if !valid {
			return errors.New("live control owner changed before effect")
		}
		// Cancellation is an actual host control effect even if native cleanup wins
		// the race to the shared interrupt owner before Apply's second native CAS.
		if cancelCause != nil {
			cancelCause(CancellationCauseOperatorStop)
		} else if cancel != nil {
			cancel()
		}
		a.leaveTurnChildrenRunning(v.op, "live_control")
		return nil
	}
	var native seam.ProviderLiveResult
	var err error
	if handle == nil {
		err = before(ctx)
		result.Reason = "local_stop_requested"
	} else {
		native, err = handle.Apply(ctx, seam.ProviderLiveCommand{CommandID: command.CommandID, Expected: current.Provider, Action: seam.ProviderLiveStop}, before)
		result.Issued, result.Acknowledged, result.TerminalObserved = native.Issued, native.Acknowledged, native.TerminalObserved
		result.ReturnedTurnID, result.TerminalStatus = native.ReturnedTurnID, native.TerminalStatus
		result.ObservedProvider, result.Reason = cleanProviderLiveState(native.State), native.Reason
		// A native snapshot can advance before its pre-reservation CAS. No
		// native effect has occurred in this branch; reserve the same command
		// and cancel its still-current host operation instead.
		if !beforeCalled && !native.Issued && !native.Acknowledged && !native.TerminalObserved && native.Reason == "control_target_stale_or_unavailable" {
			observed := err
			if observed == nil {
				observed = errors.New(native.Reason)
			}
			result.Failure = liveControlFailure("provider_snapshot", observed)
			err = before(ctx)
			if err == nil {
				result.Reason = "local_cancellation_requested"
			}
		}
	}
	if err != nil {
		source := "provider_apply"
		cause := err
		if reservationErr != nil {
			source = "reservation"
			cause = reservationErr
			if result.PriorFailure == nil && result.Failure == nil && err.Error() != reservationErr.Error() {
				result.PriorFailure = liveControlFailure("provider_apply", err)
			}
		}
		if result.Failure != nil {
			result.PriorFailure = result.Failure
		}
		result.Failure = liveControlFailure(source, cause)
		a.logWith(command.Target.OperationID, command.Target.TraceID).Warn("live control failed", "receipt", true, "control_command_id", command.CommandID, "source", result.Failure.Source, "cause_type", result.Failure.Code, "cause", result.Failure.Message)
	}
	switch {
	case !reserved && !result.Issued && !result.LocalCancellationRequested:
		result.State, result.NoEffect = seam.LiveControlRefused, true
		if result.TerminalObserved {
			result.Reason = "terminal_before_control"
		} else if reservationErr != nil {
			result.Reason = "control_reservation_failed"
		} else if err != nil {
			result.Reason = "provider_control_failed"
		} else {
			result.Reason = "control_not_reserved"
		}
	case result.TerminalObserved:
		result.State = seam.LiveControlTerminal
	case result.Acknowledged:
		result.State = seam.LiveControlAcknowledged
	case result.LocalCancellationRequested:
		result.State, result.Reason = seam.LiveControlIssued, "local_cancellation_requested"
	case result.Issued && result.Reason == "steer_rejected":
		result.State = seam.LiveControlRejected
	case result.Issued:
		result.State = seam.LiveControlInterrupted
	case err != nil:
		result.State, result.NoEffect = seam.LiveControlRefused, true
		if !reserved {
			result.Reason = "control_reservation_failed"
		} else {
			result.Reason = "control_changed_before_issue"
		}
	default:
		result.State = seam.LiveControlInterrupted
	}
	return result
}
