package ownership

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// leaseDuration is how long an agent's input lease lasts without a renewal.
var leaseDuration = 60 * time.Second

// watchWait is what the watch blocks on until the next change: the lifetime
// of the operation whose end changes ownership, and the moment the agent's
// lease expires. Both are empty when neither applies.
type watchWait struct {
	ended   <-chan struct{}
	expires time.Time
}

// watch ends agent ownership when the owning operation ends or its lease
// expires, and withdraws a human handback offer when the displaced operation
// ends. It blocks on that operation's lifetime, the authority's own change
// notification, the end of a transition it found holding the serial slot, and
// one timer armed for the agent lease's expiry. With no agent owner it holds
// no timer.
func (a *Authority) watch(ctx context.Context) {
	a.log.Info("browser ownership watch started", "module", "browser", "receipt", true,
		"target_id", a.target, "generation", a.generation,
		"wakes_on", "the owning operation ending, an ownership change, the agent lease's expiry, a busy transition finishing")
	var expiry statewatch.Alarm
	defer expiry.Stop()
	for {
		wait := a.watchPass()
		if wait.expires.IsZero() {
			expiry.Stop()
		} else if at, armed := expiry.Armed(); !armed || !at.Equal(wait.expires) {
			expiry.At(wait.expires)
		}
		select {
		case <-ctx.Done():
			return
		case <-a.watchWake.C():
		case <-wait.ended:
		case <-expiry.C():
			expiry.Fired()
		}
	}
}

// watchPass settles an ended or expired ownership and returns what to wait on
// next. After it acts it waits on nothing of its own: the change it made
// raised watchWake, so the next pass reads the new state.
func (a *Authority) watchPass() watchWait {
	a.mu.RLock()
	s := clone(a.state)
	owner, previous := a.ownerDone, a.previousDone
	a.mu.RUnlock()
	wait, due := watchDue(s, owner, previous, time.Now())
	a.log.Debug("browser ownership watch pass", "module", "browser", "target_id", a.target, "revision", s.Revision,
		"state", s.State, "settle_due", due, "lease_expires_at", wait.expires, "waits_on_operation", wait.ended != nil)
	if !due {
		return wait
	}
	// The serial slot orders this release with native gate changes. When a
	// transition holds it, that transition's leave wakes the watch again.
	a.watchDeferred.Store(true)
	if !a.enter() {
		a.log.Debug("browser ownership watch deferred", "module", "browser", "target_id", a.target,
			"revision", s.Revision, "decision", "wait_for_transition_to_finish")
		return watchWait{}
	}
	a.watchDeferred.Store(false)
	defer a.leave()
	a.settleEnded()
	return watchWait{}
}

// watchDue reports whether s must be settled now, and otherwise what to wait
// on: an agent owner's lifetime and lease expiry, or a handback offer's
// displaced operation. A nil lifetime counts as ended.
func watchDue(s seam.BrowserOwnership, owner, previous <-chan struct{}, now time.Time) (watchWait, bool) {
	switch {
	case s.State == "agent":
		if done(owner) || s.ExpiresAt == nil || !now.Before(*s.ExpiresAt) {
			return watchWait{}, true
		}
		return watchWait{ended: owner, expires: *s.ExpiresAt}, false
	case s.State == "human" && s.Resumable:
		if done(previous) {
			return watchWait{}, true
		}
		return watchWait{ended: previous}, false
	}
	return watchWait{}, false
}

// settleEnded runs with the serial slot held and re-reads the state under it.
func (a *Authority) settleEnded() {
	a.mu.RLock()
	s := clone(a.state)
	ownerEnded := done(a.ownerDone)
	previousEnded := done(a.previousDone)
	a.mu.RUnlock()
	if s.State == "agent" && (ownerEnded || s.ExpiresAt == nil || !time.Now().Before(*s.ExpiresAt)) {
		cause := "operation_ended"
		latch := false
		if !ownerEnded {
			cause = "lease_expired"
			// Idle lease expiry restores physical input but leaves the
			// standing acquisition grant intact. Only operator takeover,
			// Stop, or a real host/native failure revokes that grant.
		}
		_ = a.release(s, cause, latch)
	} else if s.State == "human" && s.Resumable && previousEnded {
		// A priority Stop closes the message lifetime before restoring the
		// native gate. Only settled human ownership may expire handback;
		// advancing a transition epoch here would cancel that restoration.
		before := clone(s)
		s.Revision++
		s.Resumable = false
		if a.publishIf(s, before.Revision) {
			if err := a.persist(before, &s, "resume_operation_ended"); err != nil {
				_ = a.fail(s, err)
			} else {
				a.publishIf(s, s.Revision)
			}
		}
	}
}
