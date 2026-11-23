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
