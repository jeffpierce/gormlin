package bridge

import (
	"errors"
	"io"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	stateRetryInitial = 250 * time.Millisecond
	stateRetryMaximum = 5 * time.Second
)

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
	err := p.ch.PostToPage(seam.ModulePoll, kind, payload)
	fields := []any{"module", string(seam.ModulePoll), "op_id", corr,
		"topic", string(push.Topic), "scope", push.Scope,
		"sequence", push.Sequence, "revision", push.Revision}
	if err == nil {
		if value.failures > 0 {
			p.log.Info("state.push.recovered", append(fields, "receipt", true,
				"failed_attempts", value.failures, "decision", "post_accepted")...)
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
	latest.failures = max(latest.failures, value.failures+1)
	p.pending[key] = latest
	p.mu.Unlock()
	fields = append(fields, "cause", err.Error(), "failed_attempts", latest.failures,
		"decision", "retained_for_retry")
	if value.failures == 0 {
		p.log.Error("state.push.failed", fields...)
	} else {
		p.log.Debug("state.push.retry_failed", fields...)
	}
	return true
}
