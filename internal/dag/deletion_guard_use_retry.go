package dag

import (
	"sync"
	"time"
)

// One process worker retries returned leases. Each Store contributes at most
// its embedded book node; there is no extra per-guard worker or admission cap.
var deletionGuardRetry = struct {
	sync.Mutex
	once sync.Once
	head *deletionGuardUseBook
	tail *deletionGuardUseBook
	wake chan struct{}
}{wake: make(chan struct{}, 1)}

func queueDeletionGuardRetry(book *deletionGuardUseBook) {
	deletionGuardRetry.Lock()
	if !book.retryQueued {
		book.retryQueued = true
		if deletionGuardRetry.tail == nil {
			deletionGuardRetry.head = book
		} else {
			deletionGuardRetry.tail.retryNext = book
		}
		deletionGuardRetry.tail = book
	}
	deletionGuardRetry.once.Do(func() { go runDeletionGuardRetry() })
	deletionGuardRetry.Unlock()
	select {
	case deletionGuardRetry.wake <- struct{}{}:
	default:
	}
}

func popDeletionGuardRetry() *deletionGuardUseBook {
	deletionGuardRetry.Lock()
	defer deletionGuardRetry.Unlock()
	book := deletionGuardRetry.head
	if book != nil {
		deletionGuardRetry.head = book.retryNext
		if deletionGuardRetry.head == nil {
			deletionGuardRetry.tail = nil
		}
		book.retryNext = nil
		book.retryQueued = false
	}
	return book
}

// Snapshot only the existing admitted uses; no Jobs operation runs under the
// book or coordinator mutex. An active guard queues itself after it returns.
func (book *deletionGuardUseBook) retryReturned() bool {
	book.mu.Lock()
	uses := make([]*deletionGuardUse, 0, len(book.uses))
	for use := range book.uses {
		if use.returned.Load() {
			uses = append(uses, use)
		}
	}
	book.mu.Unlock()
	complete := true
	for _, use := range uses {
		if !use.tryRelease() {
			complete = false
		}
	}
	return complete
}

func runDeletionGuardRetry() {
	for range deletionGuardRetry.wake {
		for {
			book := popDeletionGuardRetry()
			if book == nil {
				break
			}
			if !book.retryReturned() {
				queueDeletionGuardRetry(book)
				time.Sleep(10 * time.Millisecond)
			}
		}
	}
}
