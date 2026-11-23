package jobfiles

import (
	"context"
	"sync"
	"testing"
	"time"
)

func requireReleasePending(t *testing.T, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
		t.Fatal("release completed before resources were retired")
	default:
	}
}
func waitReleaseDone(t *testing.T, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(3 * time.Second):
		t.Fatal("release completion missing")
	}
}
func TestFinalizationReleaseDoneEarlyLateAndMultipleObservers(t *testing.T) {
	s := newFinalizationStore(t)
	slot, err := s.TryReserveFinalizationHandoff()
	if err != nil {
		t.Fatal(err)
	}
	c := slot.Done()
	if c == nil || c != slot.Done() {
		t.Fatal("completion channel not stable")
	}
	var nilSlot *FinalizationRelease
	if nilSlot.Done() != nil {
		t.Fatal("nil slot channel must be nil")
	}
	owner, transferred, err := slot.TryAcquireOwner(context.Background(), "job")
	if err != nil || transferred || owner == nil {
		t.Fatalf("owner: %v %v", transferred, err)
	}
	pin, transferred, err := slot.TryAcquirePin(context.Background(), "job")
	if err != nil || transferred || pin == nil {
		t.Fatalf("pin: %v %v", transferred, err)
	}
	const observers = 8
	var wg sync.WaitGroup
	wg.Add(observers)
	for i := 0; i < observers; i++ {
		go func() { defer wg.Done(); <-c }()
	}
	if err = slot.Transfer(); err != nil {
		t.Fatal(err)
	}
	requireReleasePending(t, c)
	slot.mu.Lock()
	if err = slot.FinishHandoff(); err != nil {
		slot.mu.Unlock()
		t.Fatal(err)
	}
	requireReleasePending(t, c)
	slot.mu.Unlock()
	waitReleaseDone(t, c)
	wg.Wait()
	if slot.Done() != c {
		t.Fatal("late subscriber received different channel")
	}
	waitReleaseDone(t, slot.Done())
	if !slot.mu.TryLock() {
		t.Fatal("reservation mutex held at completion")
	}
	slot.mu.Unlock()
	if !s.lifeMu.TryLock() {
		t.Fatal("lifecycle mutex held at completion")
	}
	s.lifeMu.Unlock()
	if !s.mu.TryLock() {
		t.Fatal("Jobs mutex held at completion")
	}
	s.mu.Unlock()
	if err = pin.TryClose(); err != nil {
		t.Fatalf("pin still held: %v", err)
	}
	if err = owner.TryRelease(); err != nil {
		t.Fatalf("owner still held: %v", err)
	}
}
func TestFinalizationReleaseDoneAfterDirectCompletion(t *testing.T) {
	s := newFinalizationStore(t)
	slot, err := s.TryReserveFinalizationRelease()
	if err != nil {
		t.Fatal(err)
	}
	if err = slot.TryRelease(); err != nil {
		t.Fatal(err)
	}
	waitReleaseDone(t, slot.Done())
}
