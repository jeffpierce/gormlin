package message

import (
	"context"
	"errors"
	"time"
)

// CloseAttempt fences the existing admission owner without destroying its
// registrations. Queued/running work keeps the normal shutdown-cancellation
// and durable suspension semantics. A later Stay admits only fresh work.
type CloseAttempt struct {
	authority *Authority
	requested chan struct{}
	drained   chan struct{}
}

func (a *Authority) BeginReversibleClose() *CloseAttempt {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closeAttempt != nil {
		return a.closeAttempt
	}
	t := &CloseAttempt{authority: a, requested: make(chan struct{}), drained: make(chan struct{})}
	a.closeAttempt = t
	a.closing = true
	go t.drain()
	return t
}
func (t *CloseAttempt) drain() {
	a := t.authority
	a.admissionWG.Wait()
	a.requestShutdownCancellation()
	close(t.requested)
	timer := time.NewTicker(20 * time.Millisecond)
	defer timer.Stop()
	for {
		a.mu.Lock()
		idle := len(a.cmdQueue) == 0 && a.pendingExecutions == 0 && len(a.inboxPumps) == 0
		a.mu.Unlock()
		if idle {
			if a.live != nil {
				a.live.controlWG.Wait()
			}
			close(t.drained)
			return
		}
		<-timer.C
	}
}
func (t *CloseAttempt) CancellationRequested(ctx context.Context) error {
	select {
	case <-t.requested:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (t *CloseAttempt) Wait(ctx context.Context) error {
	select {
	case <-t.drained:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (t *CloseAttempt) Resume(ctx context.Context) error {
	select {
	case <-t.drained:
	case <-ctx.Done():
		return ctx.Err()
	}
	a := t.authority
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.retiring || a.closeAttempt != t {
		return errors.New("message: close attempt cannot reopen this authority")
	}
	a.closeAttempt = nil
	a.closing = false
	// No old context, inbox wake, tool effect or canceled operation is replayed.
	return nil
}
