package conversation

import (
	"context"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The result's publication owner and a job placement owner must be held. The
// original pin was created before the original CAS and survives uncertainty.
// No publication mutex or projection lock is held while Sync performs I/O.
func (s *Store) reconcileQuietPublication(ctx context.Context, st *childState, producer *WorkProducer, cmd seam.ChildResultPublishCommand, obs seam.ChildResultObservation) error {
	pending, err := pendingQuietForRetry(st, s.homes.Jobs, producer.identity, cmd, obs)
	if err != nil || pending == nil {
		return err
	}
	if pending.pin == nil || pending.release == nil {
		return journalError(seam.CodeRouteUnavailable, "child_quiet_write_unconfirmed", "The original quiet write authority is unavailable; reconcile before retrying.")
	}
	if pending.attempt.ID == "" {
		// The prepared envelope is registered before CAS can enter storage.
		// Reuse the frozen receipt if the earlier call stopped before that point.
		attempted, writeErr := s.writeQuietAttempt(ctx, st, obs, pending.rec, pending.pin)
		if writeErr != nil {
			if !attempted {
				if cleanup := detachQuietPublication(st, obs.ResultID); cleanup != nil {
					finishAfterStateNotifications(ctx, cleanup)
				}
			}
			return writeErr
		}
		pending, err = pendingQuietForRetry(st, s.homes.Jobs, producer.identity, cmd, obs)
		if err != nil || pending == nil || pending.attempt.ID == "" {
			return journalError(seam.CodeRouteUnavailable, "child_quiet_write_unconfirmed", "The exact quiet write attempt is unavailable.")
		}
	}
	claim, err := claimChildAttempt(ctx, s.homes.Jobs, pending.pin, pending.attempt)
	if err != nil {
		return journalError(seam.CodeRouteUnavailable, "child_quiet_write_unconfirmed", "The exact quiet result could not be confirmed; retry after reconciliation.")
	}
	if claim != nil {
		defer claim.Close()
	} else {
		confirmed, err := s.homes.Jobs.ConfirmActiveReplacement(ctx, pending.attempt)
		if err != nil || !confirmed {
			return journalError(seam.CodeRouteUnavailable, "child_quiet_write_unconfirmed", "The exact quiet result could not be confirmed; retry after reconciliation.")
		}
	}
	st.mu.Lock()
	childPublicationOwners.Lock()
	key := childPublicationOwnerKey{state: st, result: obs.ResultID}
	current := childPublicationOwners.quietPending[key]
	if current == nil || current.pin != pending.pin || current.identity != pending.identity || !reflect.DeepEqual(current.rec, pending.rec) || !reflect.DeepEqual(current.attempt, pending.attempt) {
		childPublicationOwners.Unlock()
		st.mu.Unlock()
		return journalError(seam.CodeRouteUnavailable, "child_quiet_write_changed", "The quiet result changed during reconciliation; retry.")
	}
	if projected, ok := st.quiet[obs.ResultID]; ok && !reflect.DeepEqual(projected, pending.rec) {
		childPublicationOwners.Unlock()
		st.mu.Unlock()
		return admissionConflict("child_quiet_identity_changed", "The projected quiet result differs from the retained attempt.")
	}
	var release func()
	var markerCleanup func()
	if claim != nil {
		guard, err := claim.TryCommit(ctx)
		if err == nil {
			release = guard.Release
			markerCleanup, err = guard.Resolve()
			if err != nil {
				release()
			}
		}
		if err != nil {
			childPublicationOwners.Unlock()
			st.mu.Unlock()
			return journalError(seam.CodeRouteUnavailable, "child_quiet_write_changed", "The child job changed while its quiet result was being reconciled; retry after review.")
		}
	} else {
		release, err = pending.pin.TryCommit(ctx)
		if err != nil {
			childPublicationOwners.Unlock()
			st.mu.Unlock()
			return journalError(seam.CodeRouteUnavailable, "child_quiet_write_changed", "The child job changed while its quiet result was being reconciled; retry after review.")
		}
	}
	st.quiet[obs.ResultID] = pending.rec
	childPublicationOwners.quietBytes -= len(current.attempt.Body) + len(current.command)
	delete(childPublicationOwners.quietPending, key)
	release()
	childPublicationOwners.Unlock()
	st.mu.Unlock()
	finishAfterStateNotifications(ctx, func() {
		if markerCleanup != nil {
			markerCleanup()
		}
		pending.pin.Close()
		pending.release()
	})
	return nil
}

// Release and reacquire the publication lock even when a storage operation
// panics, preserving its caller's existing deferred unlock.
func (s *Store) reconcileQuietUnlocked(ctx context.Context, st *childState, producer *WorkProducer, cmd seam.ChildResultPublishCommand, obs seam.ChildResultObservation) error {
	st.publishMu.Unlock()
	defer st.publishMu.Lock()
	return s.reconcileQuietPublication(ctx, st, producer, cmd, obs)
}
