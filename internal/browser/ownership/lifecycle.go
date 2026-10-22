package ownership

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) persist(before seam.BrowserOwnership, after *seam.BrowserOwnership, cause string) error {
	epoch, err := a.epochContext(after.Revision)
	if err != nil {
		return err
	}
	changedAt := time.Now().UTC()
	after.ChangedAt = &changedAt
	r := seam.BrowserOwnershipReceipt{ReceiptID: seam.NewOpaqueID(), OperationID: seam.NewOpaqueID(), TargetID: a.target, Generation: a.generation, Operator: a.operator, Before: clone(before), After: clone(*after), Cause: cause, CreatedAt: changedAt}
	if before.Owner != nil {
		r.ParentOperationID = before.Owner.OperationID
	} else if after.Owner != nil {
		r.ParentOperationID = after.Owner.OperationID
	} else if before.PreviousOwner != nil {
		r.ParentOperationID = before.PreviousOwner.OperationID
	}
	r.After.ReceiptID = r.ReceiptID
	r.After.Cause = cause
	ctx, cancel := context.WithTimeout(epoch, 3*time.Second)
	defer cancel()
	a.mu.RLock()
	eligible := a.eligibleAfter
	a.mu.RUnlock()
	// Acquiring/renewing a lease never rewrites the persistent manual latch.
	settings := before.AutoAcquire != after.AutoAcquire || cause == "new_requests_allowed" || cause == "native_or_receipt_failure" || strings.HasSuffix(cause, "_requested")
	err = a.store.Record(ctx, r, after.AutoAcquire, eligible, settings)
	a.log.Info("browser ownership receipt", "module", "browser", "receipt", true, "receipt_id", r.ReceiptID, "operation_id", r.OperationID, "parent_operation_id", r.ParentOperationID, "target_id", a.target, "generation", a.generation, "revision", after.Revision, "state", after.State, "cause", cause, "persisted", err == nil)
	if err != nil {
		return err
	}
	if _, err = a.epochContext(after.Revision); err != nil {
		return err
	}
	after.ReceiptID = r.ReceiptID
	after.Cause = cause
	return nil
}

func (a *Authority) fail(s seam.BrowserOwnership, cause error) error {
	before := a.Snapshot()
	if before.Revision != s.Revision {
		return revoked()
	}
	s = clone(before)
	s.Revision++
	s.State = "unavailable"
	s.AutoAcquire = false
	s.Resumable = false
	s.Cause = "native_or_receipt_failure"
	s.EffectUncertain = true
	if !a.publishIf(s, before.Revision) {
		return revoked()
	}
	// Native failure still has a durable receipt when the store is healthy.
	// A store failure is logged explicitly; it cannot justify inventing one.
	receiptErr := a.persist(before, &s, "native_or_receipt_failure")
	if receiptErr == nil {
		a.publishIf(s, s.Revision)
	}
	a.log.Error("browser ownership unavailable", "module", "browser", "error", cause.Error(), "failure_receipt_persisted", receiptErr == nil)
	return fmt.Errorf("browser ownership unavailable: %w", cause)
}

func (a *Authority) watch(ctx context.Context) {
	timer := time.NewTicker(250 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if !a.enter() {
				continue
			}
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
			} else if s.State == "agent" && a.withdrawn(s.Owner) {
				// The owner's trusted ingress is gone (a dropped Discord gateway,
				// a closed surface endpoint). Restore physical input and keep a
				// durable receipt instead of leaving a phantom agent owner.
				a.log.Warn("browser ownership owner surface withdrawn", "module", "browser", "receipt", true,
					"target_id", a.target, "generation", a.generation, "revision", s.Revision,
					"operation_id", s.Owner.OperationID, "endpoint_id", s.Owner.EndpointID,
					"endpoint_generation", s.Owner.EndpointGeneration, "cause", "owner_surface_withdrawn")
				_ = a.release(s, "owner_surface_withdrawn", false)
			} else if s.State == "human" && s.Resumable && (previousEnded || a.withdrawn(s.PreviousOwner)) {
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
			a.leave()
		}
	}
}

func (a *Authority) nativeEpoch(ctx context.Context, revision uint64, label string) error {
	epoch, err := a.epochContext(revision)
	if err != nil {
		return err
	}
	nativeCtx, cancel := context.WithTimeout(epoch, 5*time.Second)
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	defer cancel()
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = a.native(nativeCtx, label); err != nil {
		return err
	}
	_, err = a.epochContext(revision)
	return err
}
