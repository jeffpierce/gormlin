package dag

import (
	"sync"
	"sync/atomic"
)

// Each book covers one explicitly joined Store boundary. Separate books are
// used for admissions and worktree offers; neither covers other Store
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

// finish is panic-safe for its caller: failed cleanup keeps the exact lease in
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
