package managedbroker

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
)

type interruptOperation struct {
	done                 chan struct{}
	replyDone            chan struct{}
	issued, acknowledged bool
	err                  error
	rpcErr               error
	reply                json.RawMessage
}

// Every interrupt path joins this retained owner. Even rejection or timeout
// keeps the operation: a later cleanup must inspect, never resend blindly.
func (p *Participant) interruptLocked() *interruptOperation {
	if p.interrupt != nil {
		return p.interrupt
	}
	op := &interruptOperation{done: make(chan struct{}), replyDone: make(chan struct{}), issued: true}
	p.interrupt, p.interruptIssued, p.live.stopRequested = op, true, true
	p.snapshotLocked()
	p.broker.record(p, "interrupt_issued", "stop_requested")
	p.broker.owner.signalLocked()
	thread, turn := p.thread, p.turn
	go p.runInterrupt(op, thread, turn)
	return op
}

func (p *Participant) runInterrupt(op *interruptOperation, thread, turn string) {
	ctx, cancel := context.WithTimeout(context.Background(), interruptTimeout)
	defer cancel()
	b, c := p.broker, p.broker.owner
	var reply json.RawMessage
	rpcErr := b.process.Do(ctx, appserver.MethodTurnInterrupt, appserver.TurnInterruptParams{ThreadID: thread, TurnID: turn}, &reply)
	c.mu.Lock()
	op.acknowledged = rpcErr == nil
	op.rpcErr, op.reply = rpcErr, reply
	close(op.replyDone)
	b.record(p, "interrupt_reply", cause(rpcErr))
	c.mu.Unlock()
	select {
	case <-p.terminal:
	case <-b.done:
	case <-ctx.Done():
	}
	c.mu.Lock()
	if !p.terminalSeen {
		op.err = failure("terminal_reconciliation_timeout")
		if rpcErr != nil {
			op.err = failure("interrupt_reconciliation_failed")
		}
		b.fences[p.thread] = true
		p.live.revoked = true
	}
	p.snapshotLocked()
	b.record(p, "interrupt_settled", cause(op.err))
	close(op.done)
	c.signalLocked()
	c.mu.Unlock()
}

func (p *Participant) doInterrupt(ctx context.Context, params, out any) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	raw, err := json.Marshal(params)
	var ids appserver.TurnInterruptParams
	if err != nil || len(raw) > appserver.MaxRequestParamsBytes || json.Unmarshal(raw, &ids) != nil {
		return failure("request_shape_invalid")
	}
	c := p.broker.owner
	c.mu.Lock()
	if err = p.admitRequestLocked(appserver.MethodTurnInterrupt, ids.ThreadID, ids.TurnID, ""); err != nil {
		c.mu.Unlock()
		return err
	}
	owner, err := p.interruptOwnerLocked()
	if err != nil {
		c.mu.Unlock()
		return err
	}
	if owner.terminalSeen {
		c.mu.Unlock()
		return decodeInterruptReply(json.RawMessage(`{}`), out)
	}
	op := owner.interruptLocked()
	p.interruptIssued = true
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-op.replyDone:
	}
	c.mu.Lock()
	err, raw = op.rpcErr, op.reply
	c.mu.Unlock()
	if err != nil {
		return err
	}
	return decodeInterruptReply(raw, out)
}

// A live-stop observer must never acquire a successor by thread lookup. A
// standalone historical stop still owns its own interrupt and saved identity.
func (p *Participant) interruptOwnerLocked() (*Participant, error) {
	if !p.controls {
		return p, nil
	}
	owner := p.broker.threads[p.thread]
	if owner == nil || owner.spec.Kind != "dispatch" || owner.spec.OperationID != p.spec.OperationID || owner.thread != p.thread || owner.turn != p.turn {
		return nil, failure("live_stop_identity_mismatch")
	}
	return owner, nil
}

func decodeInterruptReply(raw json.RawMessage, out any) error {
	if out != nil && json.Unmarshal(raw, out) != nil {
		return failure("result_decode_failed")
	}
	return nil
}
