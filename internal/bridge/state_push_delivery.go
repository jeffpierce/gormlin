package bridge

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	stateRetryInitial = 250 * time.Millisecond
	stateRetryMaximum = 5 * time.Second
)

// statePushWarnAfter is the failed post of one change after which its backoff
// (stateRetryInitial, doubling after each failure) has reached
// stateRetryMaximum: the one WARN for a page that keeps refusing it.
var statePushWarnAfter = func() uint64 {
	n, delay := uint64(1), stateRetryInitial
	for delay < stateRetryMaximum {
		n, delay = n+1, delay*2
	}
	return n
}()

// No idle timer survives an empty queue. New changes cannot bypass a failed
// batch's backoff, and only this worker owns timers and synchronous posts.
func (p *statePublisher) run() {
	defer p.workers.Done()
	if p.deliveryReady != nil {
		select {
		case <-p.stop:
			return
		case <-p.deliveryReady:
		}
	}
	delay, retry := StatePushWindow, stateRetryInitial
	for {
		timer := time.NewTimer(delay)
		select {
		case <-p.stop:
			timer.Stop()
			return
		case <-timer.C:
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		batch := p.pending
		p.pending = make(map[stateKey]pendingState)
		p.mu.Unlock()
		failed := false
		for key, value := range batch {
			if p.deliver(key, value) {
				failed = true
			}
		}
		p.mu.Lock()
		if p.closed || len(p.pending) == 0 {
			p.running = false
			p.mu.Unlock()
			return
		}
		p.mu.Unlock()
		if failed {
			delay = retry
			retry = min(retry*2, stateRetryMaximum)
		} else {
			delay, retry = StatePushWindow, stateRetryInitial
		}
	}
}

// deliver reserves the attempt under the same gate as Stop. The run body's
// WaitGroup retention outlives the unlocked PostToPage and its final receipt.
func (p *statePublisher) deliver(key stateKey, value pendingState) bool {
	if p.viewerFrames != nil && key.topic == seam.StateTopicConversationFrames {
		p.mu.Lock()
		closed := p.closed
		p.mu.Unlock()
		if closed {
			return false
		}
		handled, more := p.viewerFrames.deliver(key.scope)
		if more {
			p.TryChanged(key.topic, key.scope, value.revision)
		}
		if handled {
			return false
		}
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return false
	}
	sequence, evicted, didEvict := p.nextLocked(key)
	push := seam.StateChanged{Topic: key.topic, Scope: key.scope,
		Revision: value.revision, Sequence: sequence}
	p.mu.Unlock()
	// The diagnostics ring publishes through this same publisher. Logging a
	// cap eviction while holding p.mu would reenter Changed and deadlock.
	if didEvict {
		p.log.Warn("state.push.sequence_cap_reached", "module", string(seam.ModulePoll), "cap", StateSequenceCap,
			"dropped_topic", string(evicted.topic), "dropped_scope", evicted.scope)
	}
	corr := string(seam.NewOpaqueID())
	kind, payload := OutboundWire(KindEvent, seam.SchemaStateChanged, corr, push)
	// The change is retained and posted again until the page takes it: each
	// post is one try (diag.WithRetry), so the transport's own line for a
	// failed one is INFO with its cause, not a WARN (cef dispatch_settled_log.go).
	tryCtx, try := diag.WithRetry(context.Background())
	err := postToPageContext(tryCtx, p.ch, seam.ModulePoll, kind, payload)
	try.Done()
	fields := []any{"module", string(seam.ModulePoll), "op_id", corr,
		"topic", string(push.Topic), "scope", push.Scope,
		"sequence", push.Sequence, "revision", push.Revision}
	if err == nil {
		if value.failures > 0 {
			// The failures were retried until the page took the change: their
			// causes reach the retained log here, at every level.
			diag.LogDurable(p.log, "state.push.recovered", append(fields, "receipt", true,
				"failed_attempts", value.failures, "decision", "post_accepted",
				"first_cause", value.firstCause, "last_cause", value.lastCause)...)
		} else {
			p.log.Debug("state.push.posted", fields...)
		}
		return false
	}
	if errors.Is(err, io.ErrClosedPipe) {
		p.Stop()
		p.log.Info("state.push.page_closed", append(fields, "decision", "publisher_stopped")...)
		return false
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return false
	}
	// Changed may have replaced this scope while the transport was in flight.
	// Keep that newer revision, but carry the failure history through recovery.
	latest, replaced := p.pending[key]
	if !replaced {
		latest = value
	}
	cause := err.Error()
	latest.failures = max(latest.failures, value.failures+1)
	latest.firstCause = value.firstCause
	if latest.firstCause == "" {
		latest.firstCause = cause
	}
	latest.lastCause = cause
	p.pending[key] = latest
	p.mu.Unlock()
	fields = append(fields, "cause", cause, "failed_attempts", latest.failures,
		"decision", "retained_for_retry")
	// The change is retained and posted again on backoff until the page takes
	// it (state.push.recovered) or closes, so a failed post is no ERROR: each
	// is one INFO line with its cause and will_retry=true, written at every
	// level, and a page that keeps refusing it adds one WARN besides that line
	// once the backoff is at its maximum, written at every level too
	// (diag.LogRetryWarn). At window start the usual cause is the shell
	// renderer not active yet (cef: shell renderer not ready); the CEF dispatch
	// line for any failed try is INFO.
	if value.failures == 0 {
		diag.LogRetried(p.log, "state.push.failed", fields...)
	} else {
		diag.LogRetried(p.log, "state.push.retry_failed", append(fields, "previous_cause", value.lastCause)...)
	}
	if latest.failures == statePushWarnAfter {
		diag.LogRetryWarn(p.log, "state.push.still_failing", append(fields, diag.KeyWillRetry, true, "first_cause", latest.firstCause,
			"retry_ms", stateRetryMaximum.Milliseconds(),
			"effect", "the page has not taken this change; it is posted again every "+stateRetryMaximum.String()+" until it does or closes")...)
	}
	return true
}
