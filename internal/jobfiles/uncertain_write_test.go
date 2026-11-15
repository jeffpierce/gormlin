package jobfiles

import (
	"context"
	"errors"
	"testing"
)

func TestUncertainWriteRetainsExactAttemptAcrossStores(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	peer, err := Open(s.files, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if err := s.Write(Job{ID: "one", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	write := s.files.WriteJSON
	s.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
			return err
		}
		return errors.New("synthetic post-write uncertainty")
	}
	err = s.Write(Job{ID: "one", Kind: "dag", State: StateFailed, Cause: "exact"})
	if err == nil {
		t.Fatal("injected uncertain write succeeded")
	}
	if _, err = peer.Read("one"); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("read was not held: %v", err)
	}
	if err = peer.Write(Job{ID: "one", Kind: "dag", State: StateDone}); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("peer write was not held: %v", err)
	}
	if err = peer.Archive("one"); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("placement was not held: %v", err)
	}
	if err = peer.WriteSidecar("one", ReviewExt, map[string]string{"x": "y"}); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("sidecar was not held: %v", err)
	}
	if _, err = peer.BeginFinalization("one"); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("fresh pin was not held: %v", err)
	}
	if _, err = peer.ScanRetained(ctx, func(RetainedEntry) error { return nil }); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("inventory was not held: %v", err)
	}
	claim, attempted, archived, err := peer.ClaimUncertainWrite("one")
	if err != nil || archived || attempted.Cause != "exact" {
		t.Fatalf("exact claim: %+v %v %v", attempted, archived, err)
	}
	if err = s.Close(); err != nil {
		t.Fatalf("marker did not outlive wrapper: %v", err)
	}
	if err = claim.Sync(ctx, peer); err != nil {
		t.Fatal(err)
	}
	peer.mu.Lock()
	if guard, err := claim.TryCommit(ctx); !errors.Is(err, ErrFinalizationBusy) || guard != nil {
		peer.mu.Unlock()
		t.Fatalf("busy guard: %v", err)
	}
	peer.mu.Unlock()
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
	got, err := peer.Read("one")
	if err != nil || got.Cause != "exact" {
		t.Fatalf("resolved job: %+v %v", got, err)
	}
}

func TestUncertainWritePanicPreservesAttempt(t *testing.T) {
	s := newFinalizationStore(t)
	write := s.files.WriteJSON
	s.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
			return err
		}
		panic("synthetic after-write panic")
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("write did not panic")
			}
		}()
		_ = s.Write(Job{ID: "panic", Kind: "dag", State: StateDone})
	}()
	claim, attempted, archived, err := s.ClaimUncertainWrite("panic")
	if err != nil || archived || attempted.ID != "panic" {
		t.Fatalf("panic attempt lost: %+v %v %v", attempted, archived, err)
	}
	if err = claim.Sync(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	guard, err := claim.TryCommit(context.Background())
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

func TestUncertainPinnedArchiveRetainsOriginalAttempt(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "archive", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if err := s.Archive("archive"); err != nil {
		t.Fatal(err)
	}
	before, archived, err := s.ReadRetained("archive")
	if err != nil || !archived {
		t.Fatalf("read archive: %v %v", archived, err)
	}
	pin, err := s.BeginFinalization(before.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	peerPin, err := s.BeginFinalization(before.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer peerPin.Close()
	next := before
	next.Cause = "pinned archive"
	next = PrepareActiveReplacement(next)
	write := s.files.WriteJSON
	s.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
			return err
		}
		return errors.New("synthetic post-write uncertainty")
	}
	var notify func()
	matched, attempted, err := s.ReplaceRetainedIfUnchangedPinned(ctx, before, next, true, pin, &notify)
	if notify != nil {
		notify()
	}
	if err == nil || matched || !attempted {
		t.Fatalf("attempt classification: %v %v %v", matched, attempted, err)
	}
	if guard, err := pin.TryCommit(ctx); !errors.Is(err, ErrWriteUnconfirmed) || guard != nil {
		t.Fatalf("original pin skipped marker: %v", err)
	}
	if claim, _, _, err := s.TryClaimUncertainWriteForPin(ctx, before.ID, peerPin); !errors.Is(err, ErrFinalizationChanged) || claim != nil {
		t.Fatalf("peer pin claimed attempt: %v", err)
	}
	pin.mu.Lock()
	if claim, _, _, err := s.TryClaimUncertainWriteForPin(ctx, before.ID, pin); !errors.Is(err, ErrFinalizationBusy) || claim != nil {
		pin.mu.Unlock()
		t.Fatalf("contended original claim: %v", err)
	}
	pin.mu.Unlock()
	claim, frozen, isArchived, err := s.TryClaimUncertainWriteForPin(ctx, before.ID, pin)
	if err != nil || !isArchived || frozen.Cause != next.Cause {
		t.Fatalf("archive claim: %+v %v %v", frozen, isArchived, err)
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
	if release, err := pin.TryCommit(ctx); !errors.Is(err, ErrFinalizationChanged) || release != nil {
		t.Fatalf("peer resolution did not invalidate original projection: %v", err)
	}
	got, isArchived, err := s.ReadRetained(before.ID)
	if err != nil || !isArchived || got.Cause != next.Cause {
		t.Fatalf("retained archive after resolution: %+v %v %v", got, isArchived, err)
	}
}
