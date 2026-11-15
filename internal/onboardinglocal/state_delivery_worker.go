package onboardinglocal

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	stateDeliveryRetry    = 250 * time.Millisecond
	stateDeliveryRetryMax = 5 * time.Second
)

type stateDeliveryResult uint8

const (
	stateDeliveryAccepted stateDeliveryResult = iota
	stateDeliveryRejected
	stateDeliveryPanicked
)

type tryStateChangeSink interface {
	TryChanged(seam.StateTopic, string, int64) bool
}

// run is the single owner of sink calls. A blocked sink leaves this exact
// worker and entry reachable; it never creates a replacement or drops a scope.
func (n *stateNotifier) run() {
	defer close(n.done)
	retry := stateDeliveryRetry
	for {
		e, binding, done := n.nextDelivery()
		if count := n.saturated.Swap(0); count != 0 {
			n.reportSaturation(count)
		}
		if count := n.closeTimeouts.Swap(0); count != 0 {
			n.reportCloseTimeout(count)
		}
		if done {
			return
		}
		if e == nil {
			<-n.wake
			continue
		}
		result := deliverState(binding, e.scope)
		n.mu.Lock()
		// A replacement sink has not observed this scope, even if the old
		// callback returned. Marks racing the callback remain dirty as well.
		if result != stateDeliveryAccepted || n.binding != binding {
			e.dirty.Store(true)
		}
		e.inFlight = false
		n.mu.Unlock()
		if result != stateDeliveryAccepted {
			if result == stateDeliveryPanicked {
				n.reportSinkPanic(binding)
			} else {
				n.reportSinkRejection(binding)
			}
			n.waitDeliveryRetry(binding, retry)
			retry = min(retry*2, stateDeliveryRetryMax)
		} else {
			retry = stateDeliveryRetry
		}
	}
}

// nextDelivery also retires fully delivered entries. The cursor keeps a
// repeatedly updated scope from starving other exact scopes.
func (n *stateNotifier) nextDelivery() (*stateDeliveryEntry, *stateDeliveryBinding, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for i, e := range n.slots {
		if e != nil && e.refs.Load() == 0 && !e.dirty.Load() && !e.inFlight {
			if i != 0 {
				delete(n.entries, e.scope)
			}
			n.slots[i] = nil
		}
	}
	if n.closing.Load() && len(n.entries) == 0 && n.slots[0] == nil {
		return nil, nil, true
	}
	if n.binding == nil {
		return nil, nil, false
	}
	for offset := 0; offset < len(n.slots); offset++ {
		i := (n.cursor + offset) % len(n.slots)
		e := n.slots[i]
		if e == nil || e.inFlight || !e.dirty.Swap(false) {
			continue
		}
		e.inFlight = true
		n.cursor = (i + 1) % len(n.slots)
		return e, n.binding, false
	}
	return nil, nil, false
}

func deliverState(binding *stateDeliveryBinding, scope string) (result stateDeliveryResult) {
	defer func() {
		if recover() != nil {
			result = stateDeliveryPanicked
		}
	}()
	if sink, ok := binding.sink.(tryStateChangeSink); ok {
		if !sink.TryChanged(seam.StateTopicLocalModels, scope, 0) {
			return stateDeliveryRejected
		}
		return stateDeliveryAccepted
	}
	binding.sink.Changed(seam.StateTopicLocalModels, scope, 0)
	return stateDeliveryAccepted
}

// Marks do not bypass backoff for a refusing sink. A replacement sink can
// take over immediately without waiting for the old generation's timer.
func (n *stateNotifier) waitDeliveryRetry(binding *stateDeliveryBinding, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			return
		case <-n.wake:
			n.mu.Lock()
			changed := n.binding != binding
			n.mu.Unlock()
			if changed {
				return
			}
		}
	}
}

func (n *stateNotifier) reportSaturation(count uint64) {
	defer func() { _ = recover() }()
	if n.log != nil {
		n.log.Warn("onboarding local state delivery capacity is full", "module", "onboarding.local",
			"capacity", n.capacity, "refusals", count, "cause_type", "state_delivery_full")
	}
}

func (n *stateNotifier) reportSinkPanic(binding *stateDeliveryBinding) {
	if binding == nil || !binding.panicReported.CompareAndSwap(false, true) {
		return
	}
	defer func() { _ = recover() }()
	if n.log != nil {
		n.log.Error("onboarding local state delivery failed; exact scope retained", "module", "onboarding.local",
			"cause_type", "state_sink_panic")
	}
}

func (n *stateNotifier) reportSinkRejection(binding *stateDeliveryBinding) {
	if binding == nil || !binding.rejectedReported.CompareAndSwap(false, true) {
		return
	}
	defer func() { _ = recover() }()
	if n.log != nil {
		n.log.Warn("onboarding local state delivery was not accepted; exact scope retained", "module", "onboarding.local",
			"cause_type", "state_sink_unavailable")
	}
}

func (n *stateNotifier) reportCloseTimeout(count uint64) {
	defer func() { _ = recover() }()
	if n.log != nil {
		n.log.Warn("onboarding local state delivery remains unconfirmed at shutdown", "module", "onboarding.local",
			"cause_type", "state_delivery_unconfirmed", "timed_out_waits", count)
	}
}
