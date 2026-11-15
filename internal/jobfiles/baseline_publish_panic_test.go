package jobfiles

import (
	"context"
	"testing"
)

type panicOnSecondErrContext struct {
	context.Context
	calls int
}

func (c *panicOnSecondErrContext) Done() <-chan struct{} {
	done := make(chan struct{})
	close(done)
	return done
}

func (c *panicOnSecondErrContext) Err() error {
	c.calls++
	if c.calls == 2 {
		panic("injected context panic")
	}
	return nil
}

func TestBaselinePublishContextPanicReleasesEveryLock(t *testing.T) {
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "one", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	owner, err := s.TryBeginOwnerOperation(context.Background(), "one")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := owner.TryRelease(); err != nil {
			t.Errorf("release owner: %v", err)
		}
	}()
	b, err := s.BeginBaselineWatch(s.RetainedStamp(), []string{"one"})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := &panicOnSecondErrContext{Context: context.Background()}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("context panic was lost")
			}
		}()
		_, _ = b.TryPublish(ctx)
	}()
	guard, err := b.TryPublish(context.Background())
	if err != nil {
		t.Fatalf("locks leaked after panic: %v", err)
	}
	if err = guard.Commit(); err != nil {
		guard.Release()
		t.Fatal(err)
	}
	guard.Release()
	if _, err = s.Read("one"); err != nil {
		t.Fatalf("root remained locked: %v", err)
	}
}
