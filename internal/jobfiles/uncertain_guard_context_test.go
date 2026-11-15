package jobfiles

import (
	"context"
	"errors"
	"testing"
)

type guardReentryContext struct {
	context.Context
	calls    int
	claim    *UncertainWrite
	unlocked bool
}

func (c *guardReentryContext) Done() <-chan struct{} { ch := make(chan struct{}); close(ch); return ch }
func (c *guardReentryContext) Err() error {
	c.calls++
	if c.calls == 1 {
		return nil
	}
	if !c.claim.mu.TryLock() {
		return context.Canceled
	}
	defer c.claim.mu.Unlock()
	if !c.claim.root.mu.TryLock() {
		return context.Canceled
	}
	c.claim.root.mu.Unlock()
	c.unlocked = true
	return context.Canceled
}

func TestUncertainGuardCancellationCauseOutsideLocks(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	before, after := controlFixture(t, s, "control")
	token, err := s.TryReserveControlWrite(ctx, before, after)
	if err != nil {
		t.Fatal(err)
	}
	write := s.files.WriteJSON
	s.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
			return err
		}
		return errors.New("after-write")
	}
	var notify func()
	if err = token.WriteDeferred(&notify); err == nil {
		t.Fatal("missing error")
	}
	if notify != nil {
		notify()
	}
	token.Close()
	claim, _, _, err := s.ClaimUncertainWrite("control")
	if err != nil {
		t.Fatal(err)
	}
	defer claim.Close()
	if err = claim.Sync(ctx, s); err != nil {
		t.Fatal(err)
	}
	probe := &guardReentryContext{Context: ctx, claim: claim}
	if guard, err := claim.TryCommit(probe); !errors.Is(err, context.Canceled) || guard != nil || !probe.unlocked {
		t.Fatalf("context callback under lock: %v %v", err, probe.unlocked)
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
}
