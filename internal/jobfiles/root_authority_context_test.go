package jobfiles

import (
	"context"
	"errors"
	"testing"
)

type retainReentryContext struct {
	context.Context
	calls    int
	store    *Store
	unlocked bool
}

func (c *retainReentryContext) Done() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}
func (c *retainReentryContext) Err() error {
	c.calls++
	if c.calls == 1 {
		return nil
	}
	if !c.store.lifeMu.TryLock() {
		return context.Canceled
	}
	defer c.store.lifeMu.Unlock()
	if !rootAuthorities.TryLock() {
		return context.Canceled
	}
	rootAuthorities.Unlock()
	c.unlocked = true
	return context.Canceled
}

func TestRootAuthorityCancellationCauseRunsOutsideLocks(t *testing.T) {
	s := newFinalizationStore(t)
	probe := &retainReentryContext{Context: context.Background(), store: s}
	lease, err := s.TryRetainRootAuthority(probe)
	if !errors.Is(err, context.Canceled) || lease != nil || !probe.unlocked {
		t.Fatalf("context under owner locks: %v %v", err, probe.unlocked)
	}
	lease, err = s.TryRetainRootAuthority(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err = lease.TryClose(); err != nil {
		t.Fatal(err)
	}
}
