package managedbroker

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
)

func (p *Participant) Do(ctx context.Context, method string, params, out any) error {
	if p == nil || ctx == nil {
		return failure("request_context_invalid")
	}
	if method == appserver.MethodTurnInterrupt {
		return p.doInterrupt(ctx, params, out)
	}
	select {
	case p.callSlot <- struct{}{}:
		defer func() { <-p.callSlot }()
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		return failure("participant_closed")
	}
	raw, err := json.Marshal(params)
	if err != nil {
		p.logRequestShapeFailure(method, "request_marshal_failed", 0)
		return failure("request_marshal_failed")
	}
	if len(raw) > appserver.MaxRequestParamsBytes {
		p.logRequestShapeFailure(method, "request_payload_too_large", len(raw))
		return failure("request_payload_too_large")
	}
	var ids struct {
		ThreadID       string `json:"threadId"`
		TurnID         string `json:"turnId"`
		ExpectedTurnID string `json:"expectedTurnId"`
	}
	if json.Unmarshal(raw, &ids) != nil {
		p.logRequestShapeFailure(method, "request_identity_unreadable", len(raw))
		return failure("request_identity_unreadable")
	}
	b, c := p.broker, p.broker.owner
	c.mu.Lock()
	for method == appserver.MethodThreadStart && b.pendingThread != nil && b.pendingThread != p && p.failure == nil && !p.closing && !b.closing {
		changed := c.changed
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
		c.mu.Lock()
	}
	if ctx.Err() != nil {
		c.mu.Unlock()
		return ctx.Err()
	}
	err = p.admitRequestLocked(method, ids.ThreadID, ids.TurnID, ids.ExpectedTurnID)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	start := method == appserver.MethodThreadStart || method == appserver.MethodTurnStart
	mutation := mutatingMethod(method)
	requestCtx := ctx
	var cancel context.CancelFunc
	if mutation {
		requestCtx, cancel = context.WithTimeout(context.Background(), reconcileTimeout)
		defer cancel()
	}
	var result json.RawMessage
	// Preserve the validated JSON object across the any-typed process boundary;
	// a plain []byte would become a base64 JSON string in the RPC envelope.
	err = b.process.Do(requestCtx, method, json.RawMessage(raw), &result)
	c.mu.Lock()
	if start {
		err = p.completeStartLocked(method, result, err)
	} else if method == appserver.MethodThreadCompactStart && err != nil && definitiveRefusal(err) {
		p.compactionIssued = false
	} else if mutation && err != nil && !definitiveRefusal(err) {
		p.ambiguous = true
		b.fences[p.thread] = true
		p.failLocked(failure("mutation_reply_unconfirmed"))
	}
	if err == nil && method == appserver.MethodThreadResume {
		var reply appserver.ThreadResult
		if json.Unmarshal(result, &reply) != nil || reply.Thread.ID != p.thread {
			err = failure("resume_identity_mismatch")
			p.failLocked(err)
			p.ambiguous = true
			b.fences[p.thread] = true
		}
	}
	cancelled := ctx.Err() != nil || p.closing
	c.signalLocked()
	c.mu.Unlock()
	if mutation && cancelled {
		_ = p.reconcile()
		if err == nil {
			err = failure("mutation_cancelled_after_issue")
		}
	}
	if err != nil {
		return err
	}
	if out != nil && json.Unmarshal(result, out) != nil {
		return failure("result_decode_failed")
	}
	return nil
}

func (p *Participant) admitRequestLocked(method, thread, turn, expected string) error {
	b := p.broker
	if p.live.stopRequested && method != appserver.MethodTurnInterrupt && method != appserver.MethodThreadRead && method != "thread/turns/list" && method != "thread/items/list" {
		return failure("participant_stop_requested")
	}
	if p.failure != nil {
		return p.failure
	}
	if p.closing || p.released || b.closing || b.err != nil {
		return failure("participant_unavailable")
	}
	if p.spec.Kind == "model-discovery" {
		if thread != "" || turn != "" || expected != "" || method != appserver.MethodModelList {
			return failure("model_discovery_method_refused")
		}
		return nil
	}
	if method == appserver.MethodThreadStart {
		if p.spec.Kind != "dispatch" || p.thread != "" || p.threadIssued || b.pendingThread != nil {
			return failure("thread_start_refused")
		}
		p.threadIssued = true
		b.pendingThread = p
		b.record(p, "thread_start_reserved", "none")
		return nil
	}
	if !identifier(thread) || (p.thread != "" && p.thread != thread) {
		return failure("request_thread_mismatch")
	}
	if p.thread == "" {
		if p.spec.Kind != "dispatch" || b.threads[thread] != nil || b.fences[thread] {
			return failure("thread_owned_or_fenced")
		}
		p.thread = thread
		b.threads[thread] = p
	}
	read := method == appserver.MethodThreadRead || method == "thread/turns/list" || method == "thread/items/list"
	owner := b.threads[thread]
	if !read && owner != nil && owner != p {
		if !(method == appserver.MethodTurnInterrupt && p.controls && owner.spec.OperationID == p.spec.OperationID && owner.turn == p.turn) {
			return failure("thread_mutation_owned")
		}
	}
	if b.fences[thread] && !read && method != appserver.MethodTurnInterrupt {
		return failure("thread_reconciliation_required")
	}
	switch method {
	case appserver.MethodThreadRead, "thread/turns/list", "thread/items/list":
		return nil
	case appserver.MethodThreadResume:
		if p.spec.Kind != "dispatch" && p.spec.Kind != "stop" && p.spec.Kind != "context-compaction" {
			return failure("recovery_mutation_refused")
		}
		if b.threads[thread] == nil {
			b.threads[thread] = p
		}
		return nil
	case appserver.MethodThreadSettingsUpdate:
		if p.spec.Kind != "dispatch" && p.spec.Kind != "context-compaction" {
			return failure("recovery_mutation_refused")
		}
		return nil
	case appserver.MethodThreadCompactStart:
		if p.spec.Kind != "context-compaction" || p.compactionIssued {
			return failure("context_compaction_request_refused")
		}
		p.compactionIssued, p.terminalSeen, p.terminalStatus = true, false, ""
		b.record(p, "context_compaction_started", "none")
		return nil
	case appserver.MethodTurnStart:
		if p.spec.Kind != "dispatch" || p.turnIssued || b.pendingTurns[thread] != nil || len(b.tombstones) >= maxTombstones {
			return failure("turn_start_refused")
		}
		p.turn = ""
		p.turnIssued = true
		b.pendingTurns[thread] = p
		b.record(p, "turn_start_reserved", "none")
		return nil
	case appserver.MethodTurnInterrupt:
		if (p.spec.Kind != "dispatch" && p.spec.Kind != "stop") || !identifier(turn) || turn != p.turn {
			return failure("interrupt_identity_mismatch")
		}
		return nil
	case appserver.MethodTurnSteer:
		if p.spec.Kind != "dispatch" || !p.turnIssued || p.terminalSeen || expected != p.turn {
			return failure("steer_identity_mismatch")
		}
		return nil
	default:
		return failure("request_method_refused")
	}
}

func (p *Participant) completeStartLocked(method string, raw json.RawMessage, requestErr error) error {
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
		if json.Unmarshal(raw, &result) != nil || p.bindTurnLocked(result.Turn.ID) != nil {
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
func (p *Participant) bindTurnLocked(id string) error {
	if !identifier(id) || (p.turn != "" && p.turn != id) || p.broker.tombstones[turnKey{p.thread, id}] {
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
