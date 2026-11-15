package onboardinglocal

import (
	"context"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// setupWriteGuard retains the original observation pin until the owner has
// published its exact result. A marker claim is bound to that original pin.
type setupWriteGuard struct {
	attempt *setupPinnedAttempt
	claim   *jobfiles.UncertainWrite
}

func prepareSetupWriteGuard(ctx context.Context, store *jobfiles.Store, attempt *setupPinnedAttempt) (*setupWriteGuard, error) {
	if attempt == nil || attempt.pin == nil || attempt.store == nil || store == nil || !attempt.store.SameAuthority(store) {
		return nil, jobfiles.ErrFinalizationChanged
	}
	claim, frozen, archived, err := store.TryClaimUncertainWriteForPin(ctx, attempt.prepared.ID, attempt.pin)
	if errors.Is(err, jobfiles.ErrNoUncertainWrite) {
		if err := attempt.confirm(ctx, store); err != nil {
			return nil, err
		}
		return &setupWriteGuard{attempt: attempt}, nil
	}
	if err != nil {
		return nil, err
	}
	if archived || !reflect.DeepEqual(frozen, attempt.prepared) {
		claim.Close()
		return nil, jobfiles.ErrFinalizationChanged
	}
	if err := claim.Sync(ctx, store); err != nil {
		claim.Close()
		return nil, err
	}
	return &setupWriteGuard{attempt: attempt, claim: claim}, nil
}

// publish runs only pure owner-memory changes under the caller's owner lock.
// The returned cleanup must run after that lock is released.
func (g *setupWriteGuard) publish(ctx context.Context, project func() func()) (func(), error) {
	if g.claim != nil {
		guard, err := g.claim.TryCommit(ctx)
		if err != nil {
			return nil, err
		}
		defer guard.Release()
		rollback := project()
		cleanup, err := guard.Resolve()
		if err != nil && rollback != nil {
			rollback()
		}
		return cleanup, err
	}
	release, err := g.attempt.pin.TryCommit(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	_ = project()
	return nil, nil
}

func (g *setupWriteGuard) close() {
	if g.claim != nil {
		g.claim.Close()
	}
}
