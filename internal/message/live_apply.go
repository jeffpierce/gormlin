package message

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) applyLiveControl(ctx context.Context, v *liveInvocation, handle seam.ProviderLiveControl, command seam.LiveControlCommand) seam.LiveControlResult {
	result := seam.LiveControlResult{Target: command.Target}
	reserved := false
	before := func(reserveCtx context.Context) error {
		// This is a fresh, one-shot control reservation, never usage MarkEffect.
		if err := a.live.store.BeforeEffect(reserveCtx, command.Actor, command.CommandID, command.Target); err != nil {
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
		a.stopOwnedTurnChildren(ctx, v.op)
		return nil
	}
	var native seam.ProviderLiveResult
	var err error
	if handle == nil {
		err = before(ctx)
		result.Reason = "local_stop_requested"
	} else {
		native, err = handle.Apply(ctx, seam.ProviderLiveCommand{CommandID: command.CommandID, Expected: command.Target.Provider, Action: seam.ProviderLiveStop}, before)
		result.Issued, result.Acknowledged, result.TerminalObserved = native.Issued, native.Acknowledged, native.TerminalObserved
		result.ReturnedTurnID, result.TerminalStatus = native.ReturnedTurnID, native.TerminalStatus
		result.ObservedProvider, result.Reason = cleanProviderLiveState(native.State), native.Reason
	}
	switch {
	case !reserved && !result.Issued && !result.LocalCancellationRequested:
		result.State, result.NoEffect = seam.LiveControlRefused, true
		if result.TerminalObserved {
			result.Reason = "terminal_before_control"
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
