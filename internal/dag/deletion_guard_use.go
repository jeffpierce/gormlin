package dag

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// Each book covers one explicitly joined Store boundary. Separate books are
// used for deletion guards and worktree offers; neither covers other Store
// operations. Cleanup uses one shared retry worker without a per-use cap.
type deletionGuardUseBook struct {
	mu          sync.Mutex
	closing     bool
	uses        map[*deletionGuardUse]struct{}
	done        chan struct{}
	retryNext   *deletionGuardUseBook // deletionGuardRetry.mu
	retryQueued bool                  // deletionGuardRetry.mu
}

type deletionGuardUse struct {
	book     *deletionGuardUseBook
	lease    deletionGuardLease
	returned atomic.Bool
}

type deletionGuardLease interface{ TryRelease() error }

func (s *Store) beginDeletionGuardUse() (*deletionGuardUse, error) {
	return s.deletionGuardUses.begin("deletion_guard_closing", "The DAG deletion guard is closing; retry later.")
}

func (book *deletionGuardUseBook) begin(typ, message string) (*deletionGuardUse, error) {
	book.mu.Lock()
	if book.closing {
		book.mu.Unlock()
		return nil, held(typ, message)
	}
	if book.uses == nil {
		book.uses = make(map[*deletionGuardUse]struct{})
	}
	use := &deletionGuardUse{book: book}
	book.uses[use] = struct{}{}
	book.mu.Unlock()
	return use, nil
}

// retain is called immediately before the first Jobs read, after the guard's
// existing pure validation and cancellation checks. The already-booked scope
// remains owned on error or panic until the guard's defer finishes it. Like
// the original retained read, lifetime-lock contention is not a new context
// cancellation point.
func (u *deletionGuardUse) retain(jobs *jobfiles.Store) error {
	if u.lease != nil {
		return nil
	}
	for {
		lease, retainErr := jobs.TryRetainStoreUse(context.Background())
		if !errors.Is(retainErr, jobfiles.ErrFinalizationBusy) {
			if retainErr != nil {
				return retainErr
			}
			u.book.mu.Lock()
			u.lease = lease
			u.book.mu.Unlock()
			return nil
		}
		time.Sleep(time.Millisecond)
	}
}

// finish is panic-safe for the guard: failed cleanup keeps the exact lease in
// the Store book and hands retry to its single coordinator.
func (u *deletionGuardUse) finish() {
	if u == nil {
		return
	}
	u.returned.Store(true)
	if !u.tryRelease() {
		queueDeletionGuardRetry(u.book)
	}
}

func (u *deletionGuardUse) tryRelease() (released bool) {
	defer func() { _ = recover() }()
	if u.lease != nil {
		if err := u.lease.TryRelease(); err != nil {
			return false
		}
	}
	book := u.book
	book.mu.Lock()
	if _, ok := book.uses[u]; ok {
		delete(book.uses, u)
		if book.closing && len(book.uses) == 0 {
			close(book.done)
		}
	}
	book.mu.Unlock()
	return true
}

// BeginDeletionGuardDrain closes admission only for this guard. Done means
// entered guards have ceased dependency use and exact Jobs uses were released.
// It does not close or drain the DAG Store's other operations.
func (s *Store) BeginDeletionGuardDrain() <-chan struct{} {
	return s.deletionGuardUses.beginDrain()
}

func (book *deletionGuardUseBook) beginDrain() <-chan struct{} {
	book.mu.Lock()
	if book.done == nil {
		book.done = make(chan struct{})
	}
	if !book.closing {
		book.closing = true
		if len(book.uses) == 0 {
			close(book.done)
		}
	}
	done := book.done
	book.mu.Unlock()
	return done
}
