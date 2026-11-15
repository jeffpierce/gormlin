package jobfiles

import (
	"context"
	"errors"
	"testing"
)

func TestCloseRetainsOriginalPinUntilUncertainWriteResolved(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	pin, err := s.BeginFinalization("held")
	if err != nil {
		t.Fatal(err)
	}
	stamp := s.RetainedStamp()
	job := PrepareAbsentJob(Job{ID: "held", Kind: "dag", State: StateDone})
	write := s.files.WriteJSON
	s.writeJSON = func(path string, value any) error {
		if err := write(path, value); err != nil {
			return err
		}
		return errors.New("synthetic post-write uncertainty")
	}
	var notify func()
	created, attempted, err := s.CreateIfAbsentAtStampPinned(ctx, stamp, job, pin, &notify)
	if notify != nil {
		notify()
	}
	if err == nil || created || !attempted {
		t.Fatalf("attempt: created=%v attempted=%v err=%v", created, attempted, err)
	}
	pin.Close()
	if err = pin.TryClose(); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("pin was not held: %v", err)
	}
	claim, _, _, err := s.TryClaimUncertainWriteForPin(ctx, job.ID, pin)
	if err != nil {
		t.Fatalf("original pin claim: %v", err)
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
	if release, err := pin.TryCommit(ctx); !errors.Is(err, ErrFinalizationClosed) || release != nil {
		t.Fatalf("deferred close did not finish: %v", err)
	}
	pin.Close()
}
