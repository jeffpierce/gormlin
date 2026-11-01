package message

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

// The control caller can leave immediately after requesting Stop. The accepted
// invocation still owns cleanup and this bounded receipt observation.
func (a *Authority) observeStopSettlement(v *liveInvocation, handle seam.ProviderLiveControl, command seam.LiveControlCommand, result seam.LiveControlResult) {
	timer := time.NewTimer(100 * time.Second)
	defer timer.Stop()
	observed := false
	select {
	case <-v.finished:
		observed = true
	case <-timer.C:
	}
	if observed {
		if handle != nil {
			state := cleanProviderLiveState(handle.Snapshot())
			if state.ParticipantID == command.Target.Provider.ParticipantID {
				result.ObservedProvider = state
				result.TerminalObserved = state.Phase == seam.ProviderLiveTerminal
				result.TerminalStatus = state.TerminalStatus
			}
		} else {
			a.mu.Lock()
			event := v.finalEvent
			a.mu.Unlock()
			switch event {
			case seam.StreamMessageCompleted:
				result.TerminalObserved, result.TerminalStatus = true, "completed"
			case seam.StreamMessageCancelled:
				result.TerminalObserved, result.TerminalStatus = true, "cancelled"
			case seam.StreamMessageFailed:
				result.TerminalObserved, result.TerminalStatus = true, "failed"
			}
		}
	}
	if result.TerminalObserved {
		result.State, result.Reason = seam.LiveControlTerminal, "operation_terminal_observed"
	} else {
		result.State, result.Reason = seam.LiveControlInterrupted, "stop_terminal_unobserved"
	}
	// FinishedAt and append-only transition are retained even if the original
	// endpoint/tool request has disappeared. This callback carries admitted proof.
	_, _ = a.finishControl(context.Background(), command, result)
}
