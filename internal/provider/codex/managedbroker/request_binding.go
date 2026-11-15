package managedbroker

import (
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
)

func (p *Participant) completeStartLocked(method string, raw json.RawMessage, requestErr error, retained ...bool) error {
	b := p.broker
	if requestErr != nil {
		if definitiveRefusal(requestErr) {
			if method == appserver.MethodThreadStart && p.thread == "" && len(b.early) == 0 {
				b.pendingThread = nil
				return requestErr
			}
			if method == appserver.MethodTurnStart && p.turn == "" {
				delete(b.pendingTurns, p.thread)
				p.turnIssued = false
				return requestErr
			}
		}
		// A bounded RPC rejection is not authentication failure. But a possibly
		// issued start still owns its provisional slot until identity is reconciled.
		if method == appserver.MethodThreadStart && p.thread == "" {
			b.failLocked(failure("thread_start_identity_unconfirmed"))
		} else if method == appserver.MethodThreadStart {
			b.pendingThread = nil
			b.flushEarlyLocked()
			p.failLocked(failure("thread_start_reply_lost"))
		} else {
			p.ambiguous = p.turn == ""
			if !p.ambiguous {
				delete(b.pendingTurns, p.thread)
			}
			p.failLocked(failure("turn_start_identity_unconfirmed"))
			if p.thread != "" {
				b.fences[p.thread] = true
			}
		}
		return requestErr
	}
	if method == appserver.MethodThreadStart {
		var result appserver.ThreadResult
		if json.Unmarshal(raw, &result) != nil || p.bindThreadLocked(result.Thread.ID) != nil {
			b.failLocked(failure("thread_start_identity_mismatch"))
			return b.err
		}
		b.pendingThread = nil
		b.flushEarlyLocked()
	} else {
		var result appserver.TurnResult
		if json.Unmarshal(raw, &result) != nil || p.bindTurnLocked(result.Turn.ID, retained...) != nil {
			p.ambiguous = true
			p.failLocked(failure("turn_start_identity_mismatch"))
			b.fences[p.thread] = true
			return p.failure
		}
		delete(b.pendingTurns, p.thread)
	}
	return p.failure
}

func (p *Participant) bindThreadLocked(id string) error {
	b := p.broker
	if !identifier(id) || (p.thread != "" && p.thread != id) || (b.threads[id] != nil && b.threads[id] != p) || b.fences[id] {
		return failure("thread_identity_mismatch")
	}
	p.thread = id
	p.snapshotLocked()
	b.threads[id] = p
	b.record(p, "thread_bound", "none")
	return nil
}
func (p *Participant) bindTurnLocked(id string, retained ...bool) error {
	historical := p.broker.pendingTurnLocked(turnKey{p.thread, id})
	if len(retained) > 0 {
		historical = historical || retained[0]
	}
	if !identifier(id) || (p.turn != "" && p.turn != id) || historical {
		return failure("turn_identity_mismatch")
	}
	if p.turn == "" && p.broker.pendingTurns[p.thread] == p {
		p.ambiguous = false
	}
	p.turn = id
	p.snapshotLocked()
	if p.closing || p.released || p.failure != nil {
		p.preserveUsageLocked()
	}
	p.broker.record(p, "turn_bound", "none")
	return nil
}
