package managedbroker

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
	"strings"
	"time"
	"unicode/utf8"
)

func (p *Participant) Apply(ctx context.Context, command seam.ProviderLiveCommand, before func(context.Context) error) (result seam.ProviderLiveResult, err error) {
	defer func() {
		c := p.broker.owner
		c.mu.Lock()
		result.State = p.snapshotLocked()
		result.TerminalObserved, result.TerminalStatus = p.terminalSeen, p.terminalStatus
		c.mu.Unlock()
	}()
	if ctx == nil || before == nil || !identifier(string(command.CommandID)) {
		result.Reason = "control_request_invalid"
		return result, failure("control_request_invalid")
	}
	steer := command.Action == seam.ProviderLiveSteer
	if (!steer && command.Action != seam.ProviderLiveStop) || (steer && (len(command.Text) > 64*1024 || !utf8.ValidString(command.Text) || strings.TrimSpace(command.Text) == "")) || (!steer && command.Text != "") {
		result.Reason = "control_action_invalid"
		return result, failure("control_action_invalid")
	}
	b, c := p.broker, p.broker.owner
	c.mu.Lock()
	state := p.snapshotLocked()
	if ctx.Err() != nil || !sameLiveTarget(command.Expected, state) || (steer && !state.CanSteer) || (!steer && !state.CanInterrupt) {
		c.mu.Unlock()
		return seam.ProviderLiveResult{State: state, Reason: "control_target_stale_or_unavailable"}, failure("control_target_stale_or_unavailable")
	}
	if steer {
		p.live.steerBusy = true
	} else {
		p.live.stopBusy = true
	}
	p.live.pins++
	reserved := p.snapshotLocked()
	c.signalLocked()
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if steer {
			p.live.steerBusy = false
		} else {
			p.live.stopBusy = false
		}
		p.live.pins--
		result.State = p.snapshotLocked()
		result.TerminalObserved, result.TerminalStatus = p.terminalSeen, p.terminalStatus
		b.record(p, "control_settled", result.Reason, "control_command_id", command.CommandID, "control_action", command.Action, "issued", result.Issued, "acknowledged", result.Acknowledged, "terminal_observed", result.TerminalObserved)
		c.signalLocked()
		c.mu.Unlock()
	}()
	reserveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = before(reserveCtx)
	if err == nil {
		err = reserveCtx.Err()
	}
	cancel()
	if err != nil {
		result.Reason = "control_reservation_failed"
		return result, err
	}
	c.mu.Lock()
	current := p.snapshotLocked()
	if ctx.Err() != nil || !sameLiveTarget(reserved, current) || p.closing || p.released || p.failure != nil || p.live.stopRequested || b.closing {
		c.mu.Unlock()
		result.Reason = "control_changed_before_issue"
		return result, failure(result.Reason)
	}
	if !steer {
		p.live.stopRequested = true
		p.snapshotLocked()
		c.signalLocked()
		if !p.turnIssued || p.turn == "" {
			c.mu.Unlock()
			// This is explicit reserved Stop, not cancellation of a control caller.
			p.closeOnce.Do(func() { go p.closeParticipant() })
			result.Reason = "local_stop_requested"
			return result, nil
		}
		op := p.interruptLocked()
		result.Issued = op.issued
		c.mu.Unlock()
		<-op.done
		c.mu.Lock()
		result.Acknowledged, err = op.acknowledged, op.err
		c.mu.Unlock()
		result.Reason = "interrupt_acknowledged"
		if !result.Acknowledged && err == nil {
			result.Reason = "terminal_observed_without_interrupt_ack"
		}
		if err != nil {
			result.Reason = "interrupt_unconfirmed"
		}
		return result, err
	}
	thread, turn := p.thread, p.turn
	result.Issued = true
	b.record(p, "control_issued", "none", "control_command_id", command.CommandID, "control_action", command.Action)
	c.mu.Unlock()
	// The GUI/tool caller no longer owns this issued effect's lifetime.
	rpcCtx, rpcCancel := context.WithTimeout(context.Background(), reconcileTimeout)
	defer rpcCancel()
	var reply appserver.TurnSteerResult
	err = b.process.Do(rpcCtx, appserver.MethodTurnSteer, appserver.TurnSteerParams{ThreadID: thread, ExpectedTurnID: turn, Input: appserver.TextInput(command.Text)}, &reply)
	c.mu.Lock()
	defer c.mu.Unlock()
	result.Reason = "steer_acknowledged"
	if err == nil && reply.TurnID != turn {
		err = failure("steer_reply_identity_mismatch")
	}
	if err == nil {
		result.Acknowledged, result.ReturnedTurnID = true, reply.TurnID
	} else {
		result.Reason = "steer_rejected"
		if !definitiveRefusal(err) {
			result.Reason = "steer_effect_unobserved"
			p.ambiguous = true
			b.fences[p.thread] = true
			p.failLocked(failure("steer_effect_unobserved"))
		}
	}
	return result, err
}

func sameLiveTarget(a, b seam.ProviderLiveState) bool {
	return a.ParticipantID == b.ParticipantID && a.Revision == b.Revision && a.Phase == b.Phase &&
		a.Session.ProviderSessionID == b.Session.ProviderSessionID && a.Session.ProviderTurnID == b.Session.ProviderTurnID
}

func (p *Participant) waitControlPins(deadline time.Time) error {
	c := p.broker.owner
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for {
		c.mu.Lock()
		pending, changed := p.live.pins, c.changed
		c.mu.Unlock()
		if pending == 0 {
			return nil
		}
		select {
		case <-changed:
		case <-timer.C:
			return failure("control_reconciliation_timeout")
		}
	}
}
