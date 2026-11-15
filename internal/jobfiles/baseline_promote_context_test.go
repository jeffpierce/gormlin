package jobfiles

import (
	"context"
	"errors"
	"testing"
)

type promoteReentryContext struct {
	context.Context
	calls    int
	batch    *BaselineWatch
	lease    *OwnerOperationLease
	unlocked bool
}

func (c *promoteReentryContext) Done() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}
func (c *promoteReentryContext) Err() error {
	c.calls++
	if c.calls == 1 {
		return nil
	}
	if !c.batch.mu.TryLock() {
		return context.Canceled
	}
	defer c.batch.mu.Unlock()
	if !c.lease.mu.TryLock() {
		return context.Canceled
	}
	defer c.lease.mu.Unlock()
	if !c.batch.root.mu.TryLock() {
		return context.Canceled
	}
	c.batch.root.mu.Unlock()
	c.unlocked = true
	return context.Canceled
}

func TestBaselinePromoteCancellationCauseRunsOutsideOwnerLocks(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "one", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	lease, err := s.TryBeginOwnerOperation(ctx, "one")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := lease.TryRelease(); err != nil {
			t.Error(err)
		}
	}()
	batch, err := s.BeginBaselineWatch(s.RetainedStamp(), []string{"one"})
	if err != nil {
		t.Fatal(err)
	}
	defer batch.Close()
	g, err := batch.TryPublish(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = g.Commit(); err != nil {
		g.Release()
		t.Fatal(err)
	}
	g.Release()
	probe := &promoteReentryContext{Context: ctx, batch: batch, lease: lease}
	if a, err := batch.TryPromote(probe, "one", lease); !errors.Is(err, context.Canceled) || a != nil || !probe.unlocked {
		t.Fatalf("context under locks: %v %v", err, probe.unlocked)
	}
	a, err := batch.TryPromote(ctx, "one", lease)
	if err != nil {
		t.Fatal(err)
	}
	a.Pin().Close()
}
