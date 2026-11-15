package jobfiles

import (
	"context"
	"errors"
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
func TestFinalizationReleaseDoneRetainsUncertainOriginalPin(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	slot, err := s.TryReserveFinalizationHandoff()
	if err != nil {
		t.Fatal(err)
	}
	pin, transferred, err := slot.TryAcquirePin(ctx, "job")
	if err != nil || transferred {
		t.Fatalf("pin: %v %v", transferred, err)
	}
	stamp := s.RetainedStamp()
	job := PrepareAbsentJob(Job{ID: "job", Kind: "dag", State: StateDone})
	write := s.files.WriteJSON
	s.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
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
		t.Fatalf("attempt: %v %v %v", created, attempted, err)
	}
	if err = slot.Transfer(); err != nil {
		t.Fatal(err)
	}
	if err = slot.FinishHandoff(); err != nil {
		t.Fatal(err)
	}
	requireReleasePending(t, slot.Done())
	if err = s.Close(); !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("pending marker lost: %v", err)
	}
	// Hold the slot briefly to make the worker's release attempt contend while
	// the exact marker is reconciled; no production caller holds it over I/O.
	slot.mu.Lock()
	func() {
		defer slot.mu.Unlock()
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
	}()
	waitReleaseDone(t, slot.Done())
	if err = s.Close(); err != nil {
		t.Fatalf("completed reservation still busy: %v", err)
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
