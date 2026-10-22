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
func matches(s seam.BrowserOwnership, action string, revision uint64, operation seam.OpaqueID) bool {
	expected := seam.OpaqueID("")
	if s.Owner != nil {
		expected = s.Owner.OperationID
	}
	if action == "resume_agent" && s.PreviousOwner != nil {
		expected = s.PreviousOwner.OperationID
	}
	return revision == s.Revision && operation == expected
}

// Control admits an operator command from any registered ownership principal's
// exact stamped endpoint incarnation. Takeover and Stop resolve current state
// under the owner lock; the caller's displayed coordinates are observations,
// never a reason to refuse operator intervention. Handback still names the
// exact displaced operation, so it cannot revive a different run.
func (a *Authority) Control(action string, revision uint64, operation seam.OpaqueID, caller seam.SurfaceEndpoint, onResolved ...func(seam.OpaqueID)) error {
	principal, admitted := a.principals.Endpoint(caller)
	if !admitted {
		a.log.Warn("browser ownership control refused", "module", "browser", "action", action,
			"endpoint_id", caller.EndpointID, "endpoint_generation", caller.Generation,
			"target_id", a.target, "generation", a.generation, "expected_owner_revision", revision,
			"reason", "endpoint_mismatch")
		return controlError(fmt.Errorf("browser ownership: endpoint_mismatch"), false)
	}
	a.log.Info("browser ownership control admitted", "module", "browser", "action", action,
		"principal_kind", principal.Kind, "endpoint_id", caller.EndpointID, "endpoint_generation", caller.Generation,
		"target_id", a.target, "generation", a.generation, "expected_owner_revision", revision,
		"expected_owner_operation_id", operation)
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
			"displayed_owner_revision", revision, "displayed_operation_id", operation,
			"resolved_owner_revision", before.Revision, "resolved_operation_id", resolvedOperation,
			"revision", s.Revision)
		// Stop can cancel the captured current message immediately after revocation,
		// independently of slow or failed native restoration. No host lock held.
		if len(onResolved) > 0 && onResolved[0] != nil {
			onResolved[0](resolvedOperation)
		}
		a.notify()
		return controlError(a.finishRelease(before, s, action, false), true)
	}
	if !a.enter() {
		return controlError(fmt.Errorf("browser ownership: transition_busy"), false)
	}
	defer a.leave()
	a.mu.Lock()
	before := clone(a.state)
	if !matches(before, action, revision, operation) {
		a.mu.Unlock()
		return controlError(fmt.Errorf("browser ownership: stale_owner"), false)
	}
	s := clone(before)
	switch action {
	case "allow_agent":
		if s.State != "human" {
			a.mu.Unlock()
			return controlError(fmt.Errorf("browser ownership: human_control_required"), true)
		}
		a.eligibleAfter = time.Now().UTC()
		s.Revision++
		s.AutoAcquire = true
		s.Resumable = false
		a.setLocked(s)
		a.mu.Unlock()
		a.notify()
		if err := a.persist(before, &s, "new_requests_allowed"); err != nil {
			return controlError(a.fail(s, err), true)
		}
		if !a.publishIf(s, s.Revision) {
			return controlError(revoked(), true)
		}
		return nil
	case "resume_agent":
		// Handback needs the exact displaced operation AND its surface still
		// admitted: a withdrawn ingress cannot be handed the wheel back.
		if s.State != "human" || !s.Resumable || s.PreviousOwner == nil || done(a.previousDone) || a.withdrawn(s.PreviousOwner) {
			a.mu.Unlock()
			return controlError(fmt.Errorf("browser ownership: operation_no_longer_resumable"), true)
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

// Caller holds mu. The transition is already visible when this returns.
func (a *Authority) releaseLocked(before seam.BrowserOwnership, cause string, latch bool) seam.BrowserOwnership {
	s := clone(before)
	s.Revision++
	s.State = "transition"
	s.Cause = cause
	s.ExpiresAt = nil
	if s.Owner != nil {
		s.PreviousOwner = s.Owner
		a.previousDone = a.ownerDone
	}
	s.Owner = nil
	canHandBack := latch || cause == "lease_expired"
	s.Resumable = canHandBack && s.PreviousOwner != nil && !done(a.previousDone) && !a.withdrawn(s.PreviousOwner)
	if latch {
		s.AutoAcquire = false
	}
	s.EffectUncertain = before.EffectUncertain || before.Owner != nil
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
	return a.finishRelease(before, s, cause, true)
}
func (a *Authority) finishRelease(before, s seam.BrowserOwnership, cause string, ownsSerial bool) error {
	// Priority latch persistence may proceed while a cancelled older receipt
	// unwinds. Epoch cancellation and the ledger writer serialize those commits.
	receiptErr := a.persist(before, &s, cause+"_requested")
	if _, err := a.epochContext(s.Revision); err != nil {
		return err
	}
	if !ownsSerial {
		epoch, err := a.epochContext(s.Revision)
		if err != nil {
			return err
		}
		wait, cancel := context.WithTimeout(epoch, 10*time.Second)
		select {
		case a.serial <- struct{}{}:
			cancel()
			defer a.leave()
		case <-wait.Done():
			cancel()
			return a.fail(s, wait.Err())
		}
	}
	if err := a.nativeEpoch(context.Background(), s.Revision, ""); err != nil {
		return a.fail(s, err)
	}
	// Still restore input after a journal failure; do not claim a successful
	// durable transition when its required receipt could not be retained.
	if receiptErr != nil {
		return a.fail(s, receiptErr)
	}
	before = a.Snapshot()
	if before.Revision != s.Revision {
		return revoked()
	}
	s.State = "human"
	if err := a.persist(before, &s, cause); err != nil {
		return a.fail(s, err)
	}
	if !a.publishIf(s, s.Revision) {
		return revoked()
	}
	return nil
}
