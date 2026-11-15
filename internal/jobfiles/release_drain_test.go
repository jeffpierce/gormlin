package jobfiles

import (
	"context"
	"errors"
	"testing"
	"time"
)

func waitReleaseWithoutDrainCall(t *testing.T, s *Store) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		s.lifeMu.Lock()
		uses := s.uses
		s.lifeMu.Unlock()
		if uses == 0 {
			return
		}
		select {
		case <-deadline:
			t.Fatal("root release worker did not drain")
		case <-tick.C:
		}
	}
}

func TestAtomicHandoffDrainsAfterFinishedWithoutCallerRetry(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	slot, err := s.TryReserveFinalizationHandoff()
	if err != nil {
		t.Fatal(err)
	}
	owner, transferred, err := slot.TryAcquireOwner(ctx, "job")
	if err != nil || transferred || owner == nil {
		t.Fatalf("owner acquisition: %v %v", transferred, err)
	}
	pin, transferred, err := slot.TryAcquirePin(ctx, "job")
	if err != nil || transferred || pin == nil {
		t.Fatalf("pin acquisition: %v %v", transferred, err)
	}
	slot.mu.Lock()
	if err = slot.Transfer(); err != nil {
		slot.mu.Unlock()
		t.Fatal(err)
	}
	if err = slot.FinishHandoff(); err != nil {
		slot.mu.Unlock()
		t.Fatal(err)
	}
	if err = s.Close(); !errors.Is(err, ErrStoreBusy) {
		slot.mu.Unlock()
		t.Fatalf("contended worker lost ownership: %v", err)
	}
	slot.mu.Unlock()
	waitReleaseWithoutDrainCall(t, s)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err = owner.TryRelease(); err != nil {
		t.Fatal(err)
	}
	if err = pin.TryClose(); err != nil {
		t.Fatal(err)
	}
}

func TestAtomicHandoffTransferBeforeAcquisitionHasNoEffect(t *testing.T) {
	s := newFinalizationStore(t)
	slot, err := s.TryReserveFinalizationHandoff()
	if err != nil {
		t.Fatal(err)
	}
	if err = slot.Transfer(); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("unacknowledged slot was drained: %v", err)
	}
	owner, transferred, err := slot.TryAcquireOwner(context.Background(), "job")
	if err != nil || !transferred || owner != nil {
		t.Fatalf("shutdown acquired an owner: %v %v", transferred, err)
	}
	waitReleaseWithoutDrainCall(t, s)
}

func TestAutonomousDrainRetainsOriginalUncertainPin(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	slot, err := s.TryReserveFinalizationHandoff()
	if err != nil {
		t.Fatal(err)
	}
	pin, transferred, err := slot.TryAcquirePin(ctx, "job")
	if err != nil || transferred || pin == nil {
		t.Fatalf("pin: %v %v", transferred, err)
	}
	stamp := s.RetainedStamp()
	job := PrepareAbsentJob(Job{ID: "job", Kind: "dag", State: StateDone})
	write := s.files.WriteJSON
	s.writeJSON = func(name string, value any) error {
		if err := write(name, value); err != nil {
			return err
		}
		return errors.New("synthetic after-write failure")
	}
	var notify func()
	created, attempted, err := s.CreateIfAbsentAtStampPinned(ctx, stamp, job, pin, &notify)
	if notify != nil {
		notify()
	}
	if err == nil || created || !attempted {
		t.Fatalf("uncertain attempt: %v %v %v", created, attempted, err)
	}
	if err = slot.Transfer(); err != nil {
		t.Fatal(err)
	}
	if err = slot.FinishHandoff(); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("unresolved pin was discarded: %v", err)
	}
	claim, _, _, err := s.TryClaimUncertainWriteForPin(ctx, "job", pin)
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
	waitReleaseWithoutDrainCall(t, s)
}
