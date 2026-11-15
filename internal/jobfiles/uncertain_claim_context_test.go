package jobfiles

import (
	"context"
	"errors"
	"testing"
)

type claimReentryContext struct {
	context.Context
	calls    int
	store    *Store
	pin      *FinalizationPin
	unlocked bool
}

func (c *claimReentryContext) Done() <-chan struct{} { ch := make(chan struct{}); close(ch); return ch }
func (c *claimReentryContext) Err() error {
	c.calls++
	if c.calls == 1 {
		return nil
	}
	if !c.store.lifeMu.TryLock() {
		return context.Canceled
	}
	defer c.store.lifeMu.Unlock()
	if !c.pin.mu.TryLock() {
		return context.Canceled
	}
	defer c.pin.mu.Unlock()
	if !c.store.mu.TryLock() {
		return context.Canceled
	}
	c.store.mu.Unlock()
	c.unlocked = true
	return context.Canceled
}

func TestPinnedClaimCancellationCauseRunsOutsideOwnerLocks(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "one", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	before, _, err := s.ReadRetained("one")
	if err != nil {
		t.Fatal(err)
	}
	pin, err := s.BeginFinalization("one")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	next := before
	next.Title = "attempt"
	next = PrepareActiveReplacement(next)
	write := s.files.WriteJSON
	s.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
			return err
		}
		return errors.New("post-write failure")
	}
	var notify func()
	_, _, err = s.ReplaceActiveIfUnchangedPinned(ctx, before, next, pin, &notify)
	if notify != nil {
		notify()
	}
	if err == nil {
		t.Fatal("expected uncertain write")
	}
	probe := &claimReentryContext{Context: ctx, store: s, pin: pin}
	if claim, _, _, err := s.TryClaimUncertainWriteForPin(probe, "one", pin); !errors.Is(err, context.Canceled) || claim != nil || !probe.unlocked {
		t.Fatalf("context under locks: %v %v", err, probe.unlocked)
	}
	claim, _, _, err := s.TryClaimUncertainWriteForPin(ctx, "one", pin)
	if err != nil {
		t.Fatal(err)
	}
	if err = claim.Sync(ctx, s); err != nil {
		t.Fatal(err)
	}
	guard, err := claim.TryCommit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := guard.Resolve()
	guard.Release()
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	claim.Close()
}
