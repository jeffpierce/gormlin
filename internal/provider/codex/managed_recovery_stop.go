package codex

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedhome"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func stopConnected(
	ctx context.Context,
	inspector *RecoveryInspector,
	transport Transport,
	attempt seam.SavedProviderAttempt,
	out seam.ProviderStopResult,
	allowInterrupt bool,
	beforeInterrupt func(context.Context) error,
) seam.ProviderStopResult {
	out.Observation = inspector.inspectConnected(ctx, transport, out.Observation)
	if !out.Observation.Qualified {
		out.Reason = out.Observation.Reason
		return out
	}
	if isTerminalState(out.Observation.State) {
		out.Reason = "terminal_observed_without_interrupt"
		return out
	}
	if out.Observation.State != "active" {
		out.Reason = "turn_not_active"
		return out
	}
	if !allowInterrupt {
		out.Reason = "interrupt_already_reserved_reconcile_only"
		return out
	}
	if beforeInterrupt == nil {
		out.Reason = "interrupt_reservation_callback_missing"
		return out
	}
	live := false
	if owner, ok := transport.(interface{ ControlsLiveTurn() bool }); ok {
		live = owner.ControlsLiveTurn()
	}
	if !live {
		var resumed recoveryResumeResult
		raw, err := transport.Do(ctx, methodThreadResume, recoveryResumeParams{
			ThreadID: out.Observation.ThreadID, ExcludeTurns: true,
		})
		if err != nil || json.Unmarshal(raw, &resumed) != nil || resumed.Thread.ID != out.Observation.ThreadID {
			out.Reason = "stop_rejoin_unavailable"
			return out
		}
	}
	out.Observation = inspector.inspectConnected(ctx, transport, out.Observation)
	if isTerminalState(out.Observation.State) {
		out.Reason = "terminal_observed_after_rejoin"
		return out
	}
	if !out.Observation.Qualified {
		out.Reason = out.Observation.Reason
		return out
	}
	if out.Observation.State != "active" || out.Observation.ThreadStatus != "active" {
		out.Reason = "remote_owner_not_controllable"
		return out
	}
	if err := beforeInterrupt(ctx); err != nil {
		out.Reason = "interrupt_reservation_failed"
		return out
	}
	out.InterruptRequested = true
	rpcCtx, rpcCancel := context.WithTimeout(ctx, interruptTimeout)
	_, err := transport.Do(rpcCtx, methodTurnInterrupt, turnInterruptParams{
		ThreadID: out.Observation.ThreadID, TurnID: out.Observation.TurnID,
	})
	rpcCancel()
	if err != nil {
		out.Reason = "interrupt_request_failed"
		return out
	}
	out.InterruptAcknowledged = true
	terminal, reason := waitRecoveryTerminal(ctx, transport, out.Observation)
	if reason != "" {
		out.Reason = reason
		return out
	}
	out.TerminalNotification = true
	out.Observation = inspector.inspectConnected(ctx, transport, out.Observation)
	if !out.Observation.Qualified || out.Observation.TipTurnID != attempt.Session.ProviderTurnID ||
		!isTerminalState(out.Observation.State) || out.Observation.State != terminal {
		out.Observation.Qualified = false
		out.Observation.Reason = "terminal_status_mismatch"
		out.Reason = "terminal_reconciliation_unqualified"
		return out
	}
	out.Reason = "terminal_reconciled_" + terminal
	return out
}

func (p *managedRecoveryProvider) StopRetained(
	ctx context.Context,
	attempt seam.SavedProviderAttempt,
	credential seam.CredentialHandle,
	allowInterrupt bool,
	beforeInterrupt func(context.Context) error,
) (out seam.ProviderStopResult) {
	out.Observation = p.initialObservation()
	if !p.validCall(attempt, credential) {
		out.Reason = "managed_recovery_coordinates_mismatch"
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, recoveryStopTimeout)
	defer cancel()
	transport, err := p.open(ctx, managedhome.PurposeStop)
	if err != nil {
		out.Reason = managedRecoveryOpenReason(err, "managed_stop_open_failed")
		if out.Reason != "managed_stop_open_failed" {
			out.Observation.Reason = out.Reason
		}
		return out
	}
	defer func() {
		cleanupObservation(&out.Observation, transport.Close())
		if out.Observation.Reason == "cleanup_unconfirmed" {
			out.Reason = "cleanup_unconfirmed"
		}
	}()
	inspector := &RecoveryInspector{log: p.log}
	return stopConnected(ctx, inspector, transport, attempt, out, allowInterrupt, beforeInterrupt)
}
