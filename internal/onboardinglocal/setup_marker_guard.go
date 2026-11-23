package onboardinglocal

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// setupWriteGuard retains the original observation pin until the owner has
// published its exact result.
type setupWriteGuard struct {
	attempt *setupPinnedAttempt
}

// prepareSetupWriteGuard reads the file back. The attempt counts as written
// only when the file holds exactly the bytes the attempt meant to write; a
// write that failed leaves the old bytes, and its error is returned so the
// owner records a failure, never a success. Jobs keeps no marker for a failed
// write, so there is nothing else to claim.
func prepareSetupWriteGuard(ctx context.Context, store *jobfiles.Store, attempt *setupPinnedAttempt) (*setupWriteGuard, error) {
	if attempt == nil || attempt.pin == nil || attempt.store == nil || store == nil || !attempt.store.SameAuthority(store) {
		return nil, jobfiles.ErrFinalizationChanged
	}
	if err := attempt.confirm(ctx, store); err != nil {
		return nil, err
	}
	return &setupWriteGuard{attempt: attempt}, nil
}

// publish runs only pure owner-memory changes under the caller's owner lock.
// The returned cleanup is always nil; callers still run it when it is not.
func (g *setupWriteGuard) publish(ctx context.Context, project func() func()) (func(), error) {
	release, err := commitPinWaiting(ctx, g.attempt.pin)
	if err != nil {
		return nil, err
	}
	defer release()
	_ = project()
	return nil, nil
}

// commitPinWaiting takes the pin's commit guard. jobfiles' TryCommit reports
// ErrFinalizationBusy while any job write holds the store lock, which lasts
// milliseconds; that is waited out (up to setupJobsBusyWait), never reported to
// the person as "owner could not be confirmed". Any other answer returns at once.
func commitPinWaiting(ctx context.Context, pin *jobfiles.FinalizationPin) (func(), error) {
	deadline := time.Now().Add(setupJobsBusyWait)
	for {
		release, err := pin.TryCommit(ctx)
		if !errors.Is(err, jobfiles.ErrFinalizationBusy) || time.Now().After(deadline) {
			return release, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func (g *setupWriteGuard) close() {}
