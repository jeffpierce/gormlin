package ownership

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Validated means the trusted endpoint was admitted and the control resolved
// its actual target. Stop keeps that target even if native restoration fails.
type ControlError struct {
	Cause     error
	Validated bool
}

func (e *ControlError) Error() string { return e.Cause.Error() }
func (e *ControlError) Unwrap() error { return e.Cause }
func controlError(err error, valid bool) error {
	if err == nil {
		return nil
	}
	return &ControlError{Cause: err, Validated: valid}
}

// Control admits an operator command from any registered ownership principal's
// exact stamped endpoint incarnation. Takeover and Stop resolve current state
// under the owner lock; the operator's click is never refused because the
// displayed owner moved. Handback resumes the displaced operation recorded in
// the live state, so it cannot revive a different run. Allow agent and
// handback wait out an in-flight transition, and a click that finds nothing
// to do is a logged no-op, never a refusal (gormlin:154).
func (a *Authority) Control(action string, caller seam.SurfaceEndpoint, onResolved ...func(seam.OpaqueID)) error {
	if !a.beginOperation() {
		return controlError(fmt.Errorf("browser ownership: authority is shutting down"), false)
	}
	defer a.operations.Done()
	a.log.Info("browser ownership control admitted", "module", "browser", "action", action,
		"endpoint_id", caller.EndpointID,
		"target_id", a.target, "generation", a.generation)
	if action == "take_wheel" || action == "stop_agent" {
		// Priority intervention never waits for a serial native/receipt operation. It
		// invalidates queued guards first; restoration is separately serialized.
		a.mu.Lock()
		before := clone(a.state)
		resolvedOperation := seam.OpaqueID("")
		if before.Owner != nil {
			resolvedOperation = before.Owner.OperationID
		} else if before.Resumable && before.PreviousOwner != nil && !done(a.previousDone) {
			// Takeover may already have restored human input while the displaced
			// operation continues reasoning. Stop must still reach that live run.
			resolvedOperation = before.PreviousOwner.OperationID
		}
		s := a.releaseLocked(before, action, true)
		if action == "stop_agent" {
			// The callback below cancels the exact resolved operation. Do not
			// advertise handback for work Stop has just ended.
			s.Resumable = false
			a.state = clone(s)
		}
		a.mu.Unlock()
		a.log.Info("browser ownership intervention resolved", "module", "browser", "action", action,
			"target_id", a.target, "generation", a.generation,
			"resolved_owner_revision", before.Revision, "resolved_operation_id", resolvedOperation,
			"revision", s.Revision)
		// Stop can cancel the captured current message immediately after revocation,
		// independently of slow or failed native restoration. No host lock held.
		if len(onResolved) > 0 && onResolved[0] != nil {
			onResolved[0](resolvedOperation)
		}
		a.notify()
		return controlError(a.finishRelease(s, action, false), true)
	}
	// Allow agent and Watch it work wait for an in-flight transition (its native
	// step is bounded at 5 s) instead of refusing the click, but never longer
	// than controlTransitionWait: a hung transition must not hang the person's click.
	if !a.enter() {
		started := time.Now()
		select {
		case a.serial <- struct{}{}:
			a.log.Info("browser ownership control waited for a transition", "module", "browser", "action", action,
				"endpoint_id", caller.EndpointID, "waited_ms", time.Since(started).Milliseconds())
		case <-time.After(controlTransitionWait):
			a.log.Warn("browser ownership control gave up waiting for a transition", "module", "browser", "action", action,
				"endpoint_id", caller.EndpointID, "waited_ms", time.Since(started).Milliseconds(),
				"effect", "the click did nothing; the panel shows the current state")
			return controlError(fmt.Errorf("browser ownership: the browser is still changing hands; try again in a moment"), false)
		}
	}
	defer a.leave()
	a.mu.Lock()
	before := clone(a.state)
	s := clone(before)
	switch action {
	case "allow_agent":
		if s.State != "human" {
			// An agent drives or input is changing hands: the click came from a
			// screen that is already out of date, so it changes nothing.
			a.mu.Unlock()
			a.controlNoop(action, caller, s, "input_not_with_the_person")
			return nil
		}
		// The grant covers work that asks for the browser with a human message
		// newer than this grant; ordered by this sequence, never by a clock.
		a.grant++
		grant := a.grant
		s.Revision++
		s.AutoAcquire = true
		s.Resumable = false
		a.setLocked(s)
		intent := *a.newLatchLocked(s.Revision, true, "new_requests_allowed", false)
		a.mu.Unlock()
		a.log.Info("browser ownership grant", "module", "browser", "receipt", true, "grant", grant,
			"revision", s.Revision, "endpoint_id", caller.EndpointID)
		a.notify()
		if err := a.persistStagedLatch(before, &s, "new_requests_allowed", intent); err != nil {
			// A failed true write already revokes the in-memory latch and queues
			// only the current safe intent. Do not replay this grant via fail().
			return controlError(err, true)
		}
		if !a.publishIf(s, s.Revision) {
			return controlError(revoked(), true)
		}
		return nil
	case "resume_agent":
		// Handback needs the exact displaced operation AND its surface still
		// admitted: a withdrawn ingress cannot be handed the wheel back.
		if s.State != "human" || !s.Resumable || s.PreviousOwner == nil || done(a.previousDone) {
			a.mu.Unlock()
			a.controlNoop(action, caller, s, "operation_no_longer_resumable")
			return nil
		}
		s.Revision++
		s.State = "transition"
		s.Owner = s.PreviousOwner
		s.Resumable = false
		a.ownerDone = a.previousDone
		a.setLocked(s)
		a.mu.Unlock()
		a.notify()
		if err := a.persist(before, &s, "resuming"); err != nil {
			return controlError(a.fail(s, err), true)
		}
		if err := a.nativeEpoch(context.Background(), s.Revision, string(s.Owner.StandingAgentID)); err != nil {
			return controlError(a.fail(s, err), true)
		}
		return controlError(a.finishAgent(s, "resumed"), true)
	default:
		a.mu.Unlock()
		return controlError(fmt.Errorf("browser ownership: unknown_control"), true)
	}
}

// controlNoop is the receipt for an operator Allow agent / Watch it work that
// found nothing to do; the refreshed state the caller publishes shows why.
// controlTransitionWait bounds how long an operator click waits for an in-flight transition.
const controlTransitionWait = 6 * time.Second

func (a *Authority) controlNoop(action string, caller seam.SurfaceEndpoint, s seam.BrowserOwnership, cause string) {
	previous := seam.OpaqueID("")
	if s.PreviousOwner != nil {
		previous = s.PreviousOwner.OperationID
	}
	a.log.Info("browser ownership control no-op", "module", "browser", "receipt", true, "action", action,
		"endpoint_id", caller.EndpointID, "cause", cause, "state", string(s.State), "revision", s.Revision,
		"auto_acquire", s.AutoAcquire, "resumable", s.Resumable, "previous_operation_id", previous)
}

// Caller holds mu. The transition is already visible when this returns.
func (a *Authority) releaseLocked(before seam.BrowserOwnership, cause string, latch bool) seam.BrowserOwnership {
	s := clone(before)
	s.Revision++
	changedAt := time.Now().UTC()
	s.ChangedAt = &changedAt
	s.State = "transition"
	s.Cause = cause
	s.ExpiresAt = nil
	if s.Owner != nil {
		s.PreviousOwner = s.Owner
		a.previousDone = a.ownerDone
	}
	s.Owner = nil
	canHandBack := latch || cause == "lease_expired"
	s.Resumable = canHandBack && s.PreviousOwner != nil && !done(a.previousDone)
	if latch {
		s.AutoAcquire = false
		// Stage the newest safe intent in the same critical section as epoch
		// revocation. A writer already past its commit fence must settle before
		// this off intent; an older writer not yet admitted is now stale.
		a.newLatchLocked(s.Revision, false, cause+"_requested", false)
	}
	s.EffectUnobserved = before.EffectUnobserved || before.Owner != nil
	a.setLocked(s)
	return s
}
func (a *Authority) release(before seam.BrowserOwnership, cause string, latch bool) error {
	a.mu.Lock()
	if a.state.Revision != before.Revision {
		a.mu.Unlock()
		return revoked()
	}
	s := a.releaseLocked(before, cause, latch)
	a.mu.Unlock()
	a.notify()
	return a.finishRelease(s, cause, true)
}
func (a *Authority) finishRelease(s seam.BrowserOwnership, cause string, ownsSerial bool) error {
	if !ownsSerial {
		return a.finishPriorityRelease(s)
	}
	// Restore the native gate before a watcher release waits on settings. If a
	// failed true write revokes this epoch, it cannot strand the transition.
	if err := a.nativeEpoch(context.Background(), s.Revision, ""); err != nil {
		return a.fail(s, err)
	}
	a.mu.Lock()
	if a.state.Revision != s.Revision || a.state.State != "transition" {
		a.mu.Unlock()
		return revoked()
	}
	beforeLatch := clone(a.state)
	settled := clone(a.state)
	settled.State = "human"
	changedAt := time.Now().UTC()
	settled.ChangedAt = &changedAt
	settled.Cause = cause
	a.setLocked(settled)
	intent := *a.newLatchLocked(settled.Revision, settled.AutoAcquire, cause+"_requested", false)
	a.mu.Unlock()
	a.notify()
	// Publish the confirmed human owner and its current latch intent together.
	// A failed true write can then revoke acquisition without stranding the
	// watcher transition or delaying physical input restoration.
	return a.persistStagedLatch(beforeLatch, &settled, cause+"_requested", intent)
}

// finishPriorityRelease restores native physical input without joining serial
// work or waiting for settings I/O. The latch writer is woken only after the
// native gate has returned, while the latest off intent is already staged.
func (a *Authority) finishPriorityRelease(s seam.BrowserOwnership) error {
	expectedRevision := s.Revision
	if err := a.nativeEpoch(context.Background(), s.Revision, ""); err != nil {
		if a.Snapshot().Revision != expectedRevision {
			return revoked()
		}
		return a.failPriority(s, err)
	}
	s = a.Snapshot()
	if s.Revision != expectedRevision || s.State != "transition" {
		return revoked()
	}
	s.State = "human"
	changedAt := time.Now().UTC()
	s.ChangedAt = &changedAt
	if !a.publishIf(s, s.Revision) {
		return revoked()
	}
	a.wakeLatchWriter()
	return nil
}

// failPriority publishes native failure and queues the safe off preference
// without putting the cancel lane behind settings persistence.
func (a *Authority) failPriority(s seam.BrowserOwnership, cause error) error {
	a.mu.Lock()
	if a.state.Revision != s.Revision {
		a.mu.Unlock()
		return revoked()
	}
	failed := clone(a.state)
	failed.Revision++
	failed.State = "unavailable"
	failed.AutoAcquire = false
	failed.Resumable = false
	failed.Cause = "native_or_receipt_failure"
	failed.EffectUnobserved = true
	changedAt := time.Now().UTC()
	failed.ChangedAt = &changedAt
	a.setLocked(failed)
	a.newLatchLocked(failed.Revision, false, "native_or_receipt_failure", false)
	a.mu.Unlock()
	a.notify()
	a.wakeLatchWriter()
	a.log.Error("browser ownership unavailable", "module", "browser", "error", cause.Error(), "off_preference_saved", false)
	return fmt.Errorf("browser ownership unavailable: %w", cause)
}
