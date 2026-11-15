package dag

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

type retryGuardFixtureLease struct {
	ready    atomic.Bool
	tried    chan struct{}
	released chan struct{}
	tryOnce  sync.Once
	doneOnce sync.Once
}

func (l *retryGuardFixtureLease) TryRelease() error {
	l.tryOnce.Do(func() { close(l.tried) })
	if !l.ready.Load() {
		return jobfiles.ErrFinalizationBusy
	}
	l.doneOnce.Do(func() { close(l.released) })
	return nil
}

func TestDeletionGuardRetryDoesNotStarveAnotherStore(t *testing.T) {
	first := &retryGuardFixtureLease{tried: make(chan struct{}), released: make(chan struct{})}
	second := &retryGuardFixtureLease{tried: make(chan struct{}), released: make(chan struct{})}
	second.ready.Store(true)
	firstBook, secondBook := &deletionGuardUseBook{}, &deletionGuardUseBook{}
	firstUse := &deletionGuardUse{book: firstBook, lease: first}
	secondUse := &deletionGuardUse{book: secondBook, lease: second}
	firstUse.returned.Store(true)
	secondUse.returned.Store(true)
	firstBook.uses = map[*deletionGuardUse]struct{}{firstUse: {}}
	secondBook.uses = map[*deletionGuardUse]struct{}{secondUse: {}}
	t.Cleanup(func() { first.ready.Store(true); queueDeletionGuardRetry(firstBook) })
	queueDeletionGuardRetry(firstBook)
	select {
	case <-first.tried:
	case <-time.After(5 * time.Second):
		t.Fatal("first Store was not retried")
	}
	queueDeletionGuardRetry(secondBook)
	select {
	case <-second.released:
	case <-time.After(5 * time.Second):
		t.Fatal("busy first Store starved the second Store")
	}
	select {
	case <-first.released:
		t.Fatal("busy lease was released without proof")
	default:
	}
	first.ready.Store(true)
	queueDeletionGuardRetry(firstBook)
	select {
	case <-first.released:
	case <-time.After(5 * time.Second):
		t.Fatal("first Store was not retried after becoming ready")
	}
}
