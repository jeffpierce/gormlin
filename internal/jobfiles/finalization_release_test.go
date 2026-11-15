package jobfiles

import (
	"context"
	"errors"
	"testing"
	"time"
)

func requireEventuallyReleased(t *testing.T, slot *FinalizationRelease) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := slot.TryRelease()
		if err == nil {
			return
		}
		if !errors.Is(err, ErrFinalizationBusy) || time.Now().After(deadline) {
			t.Fatalf("release did not complete: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestFinalizationReleaseTransferKeepsStoreBusy(t *testing.T) {
	s := newFinalizationStore(t)
	slot, err := s.TryReserveFinalizationRelease()
	if err != nil {
		t.Fatal(err)
	}
	pin, err := s.BeginFinalization("one")
	if err != nil {
		t.Fatal(err)
	}
	if err = slot.Bind(pin); err != nil {
		t.Fatal(err)
	}
	owner, err := s.TryBeginOwnerOperation(context.Background(), "one")
	if err != nil {
		t.Fatal(err)
	}
	if err = slot.BindOwner(owner); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	if err = slot.TryRelease(); !errors.Is(err, ErrFinalizationBusy) {
		s.mu.Unlock()
		t.Fatalf("busy pin release: %v", err)
	}
	if err = slot.Transfer(); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	if err = s.Close(); !errors.Is(err, ErrStoreBusy) {
		s.mu.Unlock()
		t.Fatalf("close dropped pending release: %v", err)
	}
	s.mu.Unlock()
	waitReleaseWithoutDrainCall(t, s)
	if err = s.Close(); err != nil {
		t.Fatalf("close did not drain transferred release: %v", err)
	}
	if err = pin.TryClose(); err != nil {
		t.Fatalf("drained pin: %v", err)
	}
	if err = owner.TryRelease(); err != nil {
		t.Fatalf("drained owner: %v", err)
	}
}

func TestFinalizationReleaseCapacityIsRootShared(t *testing.T) {
	s := newFinalizationStore(t)
	peer, err := Open(s.files, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	var slots []*FinalizationRelease
	for i := 0; i < maxFinalizationReleaseSlots; i++ {
		slot, err := s.TryReserveFinalizationRelease()
		if err != nil {
			t.Fatal(err)
		}
		slots = append(slots, slot)
	}
	if _, err = peer.TryReserveFinalizationRelease(); !errors.Is(err, ErrFinalizationReleaseCapacity) {
		t.Fatalf("peer exceeded root capacity: %v", err)
	}
	for _, slot := range slots {
		requireEventuallyReleased(t, slot)
	}
	if slot, err := peer.TryReserveFinalizationRelease(); err != nil {
		t.Fatal(err)
	} else {
		requireEventuallyReleased(t, slot)
	}
}

func TestFinalizationHandoffTransferBeforeBindRetainsPin(t *testing.T) {
	s := newFinalizationStore(t)
	slot, err := s.TryReserveFinalizationHandoff()
	if err != nil {
		t.Fatal(err)
	}
	if err = slot.Transfer(); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("empty transferred slot was lost: %v", err)
	}
	pin, err := s.TryBeginFinalization(context.Background(), "one")
	if err != nil {
		t.Fatal(err)
	}
	transferred, err := slot.BindOrTransfer(pin)
	if err != nil || !transferred {
		pin.Close()
		t.Fatalf("transfer-before-bind: %v %v", transferred, err)
	}
	waitReleaseWithoutDrainCall(t, s)
	if err = s.Close(); err != nil {
		t.Fatalf("bound transferred pin did not drain: %v", err)
	}
	if _, err = pin.TryCommit(context.Background()); !errors.Is(err, ErrFinalizationClosed) {
		t.Fatalf("pin remained live: %v", err)
	}
}

func TestFinalizationHandoffDoesNotDrainActiveWorker(t *testing.T) {
	s := newFinalizationStore(t)
	slot, err := s.TryReserveFinalizationHandoff()
	if err != nil {
		t.Fatal(err)
	}
	owner, err := s.TryBeginOwnerOperation(context.Background(), "one")
	if err != nil {
		t.Fatal(err)
	}
	transferred, err := slot.BindOwnerOrTransfer(owner)
	if err != nil || transferred {
		t.Fatalf("owner bind: %v %v", transferred, err)
	}
	pin, err := s.TryBeginFinalization(context.Background(), "one")
	if err != nil {
		t.Fatal(err)
	}
	transferred, err = slot.BindOrTransfer(pin)
	if err != nil || transferred {
		t.Fatalf("pin bind: %v %v", transferred, err)
	}
	if err = slot.Transfer(); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("active worker was drained: %v", err)
	}
	guard, err := pin.TryCommit(context.Background())
	if err != nil {
		t.Fatalf("active pin was prematurely closed: %v", err)
	}
	guard()
	if err = slot.FinishHandoff(); err != nil {
		t.Fatal(err)
	}
	waitReleaseWithoutDrainCall(t, s)
	if err = s.Close(); err != nil {
		t.Fatalf("finished worker was not drained: %v", err)
	}
}

func TestFinalizationHandoffTransferBetweenOwnerAndPin(t *testing.T) {
	s := newFinalizationStore(t)
	slot, err := s.TryReserveFinalizationHandoff()
	if err != nil {
		t.Fatal(err)
	}
	owner, err := s.TryBeginOwnerOperation(context.Background(), "one")
	if err != nil {
		t.Fatal(err)
	}
	if transferred, err := slot.BindOwnerOrTransfer(owner); err != nil || transferred {
		t.Fatalf("owner bind: %v %v", transferred, err)
	}
	if err = slot.Transfer(); err != nil {
		t.Fatal(err)
	}
	pin, err := s.TryBeginFinalization(context.Background(), "one")
	if err != nil {
		t.Fatal(err)
	}
	if transferred, err := slot.BindOrTransfer(pin); err != nil || !transferred {
		t.Fatalf("pin transfer: %v %v", transferred, err)
	}
	waitReleaseWithoutDrainCall(t, s)
	if err = s.Close(); err != nil {
		t.Fatalf("transferred resources did not drain: %v", err)
	}
}
