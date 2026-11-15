package dag

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// retainForOffer keeps the original Jobs wrapper available through the actual
// offer and its result mutation. Busy acquisition remains cancellable.
func (u *deletionGuardUse) retainForOffer(ctx context.Context, jobs *jobfiles.Store) error {
	for {
		lease, err := jobs.TryRetainStoreUse(ctx)
		if !errors.Is(err, jobfiles.ErrFinalizationBusy) {
			if err != nil {
				return err
			}
			u.book.mu.Lock()
			u.lease = lease
			u.book.mu.Unlock()
			return nil
		}
		timer := time.NewTimer(time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// BeginWorktreeOfferDrain prevents new Store-owned offers and waits for the
// entered ones to finish with their exact Jobs uses released. It does not
// fence peer Stores or recover an uncertain offer.
func (s *Store) BeginWorktreeOfferDrain() <-chan struct{} {
	return s.worktreeOfferUses.beginDrain()
}
