package jobfiles

import (
	"context"
	"errors"
	"testing"
)

func TestRetainedSnapshotPinRejectsChangedOrBusyInventory(t *testing.T) {
	s := newFinalizationStore(t)
	stamp := s.RetainedStamp()
	p, err := s.BeginRetainedSnapshot(stamp)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	if release, err := p.TryCommit(context.Background()); !errors.Is(err, ErrFinalizationBusy) || release != nil {
		s.mu.Unlock()
		t.Fatalf("busy inventory: %v", err)
	}
	s.mu.Unlock()
	if err = s.Write(Job{ID: "new", Kind: "dag", State: StateRunning}); err != nil {
		t.Fatal(err)
	}
	if release, err := p.TryCommit(context.Background()); !errors.Is(err, ErrRetainedChanged) || release != nil {
		t.Fatalf("new run did not invalidate inventory: %v", err)
	}
	p.Close()
	fresh, err := s.BeginRetainedSnapshot(s.RetainedStamp())
	if err != nil {
		t.Fatal(err)
	}
	guard, err := fresh.TryCommit(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.mu.TryLock() {
		s.mu.Unlock()
		guard()
		t.Fatal("publication did not fence mutation")
	}
	guard()
	fresh.Close()
	if release, err := fresh.TryCommit(context.Background()); !errors.Is(err, ErrFinalizationClosed) || release != nil {
		t.Fatalf("closed snapshot: %v", err)
	}
}
