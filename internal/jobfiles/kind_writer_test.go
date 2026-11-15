package jobfiles

import (
	"context"
	"errors"
	"testing"
)

func TestKindWriterRefusesPeerAndUsesExactOwnedPinnedAttempt(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "run", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(Job{ID: "other-dag", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	before, _, err := s.ReadRetained("run")
	if err != nil {
		t.Fatal(err)
	}
	rootLease, err := s.TryRetainRootAuthority(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = TryJoinKindProjection(ctx, rootLease, "dag", new(int)); err != nil {
		t.Fatal(err)
	}
	op, err := testBeginKindControlOperation(ctx, rootLease, "dag", "run")
	if err != nil {
		t.Fatal(err)
	}
	var handoff *KindOperationHandoff
	if err = s.TryBindKindOperationHandoffInto(op, &handoff); err != nil {
		t.Fatal(err)
	}
	owner, err := s.TryBeginOwnerOperation(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	defer owner.TryRelease()
	pin, err := s.BeginFinalization("run")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	peer := New(s.files, nil)
	defer peer.Close()
	s.mu.Lock()
	s.kindFences = map[string]struct{}{"dag": {}}
	s.mu.Unlock()
	var notice func()
	err = peer.WriteDeferred(Job{ID: "run", Kind: "dag", State: StateDone, Title: "peer"}, &notice)
	if !errors.Is(err, ErrKindOwnerRequired) || notice != nil {
		t.Fatalf("peer writer entered: %v notice=%v", err, notice != nil)
	}
	peerNext := before
	peerNext.Title = "peer"
	matchedPeer, attemptedPeer, _, err := peer.ReplaceActiveIfUnchangedDeferred(ctx, before, PrepareActiveReplacement(peerNext))
	if matchedPeer || attemptedPeer.ID != "" || !errors.Is(err, ErrKindOwnerRequired) {
		t.Fatalf("peer exact writer entered: %v", err)
	}
	stamp, err := peer.ScanRetained(ctx, func(RetainedEntry) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	prepared := PrepareAbsentJob(Job{ID: "new-run", Kind: "dag", State: StateDone})
	created, attempted, err := peer.CreateIfAbsentAtStamp(ctx, stamp, prepared)
	if created || attempted || !errors.Is(err, ErrKindOwnerRequired) {
		t.Fatalf("peer create entered: %v", err)
	}
	createPin, err := peer.BeginFinalization("new-run")
	if err != nil {
		t.Fatal(err)
	}
	defer createPin.Close()
	created, attempted, err = peer.CreateIfAbsentAtStampPinned(ctx, stamp, prepared, createPin, &notice)
	if created || attempted || notice != nil || !errors.Is(err, ErrKindOwnerRequired) {
		t.Fatalf("peer pinned create entered: %v", err)
	}
	if err = peer.Archive("other-dag"); !errors.Is(err, ErrKindOwnerRequired) {
		t.Fatalf("peer archive entered: %v", err)
	}
	if err = peer.Delete("other-dag", "test"); !errors.Is(err, ErrKindOwnerRequired) {
		t.Fatalf("peer delete entered: %v", err)
	}
	if err = peer.WriteSidecar("run", ReviewExt, "value"); !errors.Is(err, ErrKindOwnerRequired) {
		t.Fatalf("peer sidecar entered: %v", err)
	}
	called := false
	err = peer.WithSidecarPath("run", ReviewExt, func(string) error { called = true; return nil })
	if called || !errors.Is(err, ErrKindOwnerRequired) {
		t.Fatalf("peer callback entered: %v", err)
	}
	if _, finish, err := peer.BeginSidecarMutation(ctx, "run", LogExt); finish != nil || !errors.Is(err, ErrKindOwnerRequired) {
		t.Fatalf("peer sidecar lease entered: %v", err)
	}
	if err = peer.DeleteOrphanSidecars("unknown-orphan", "test"); err == nil {
		t.Fatal("unknown orphan kind was accepted")
	}
	next := before
	next.Title = "owned"
	next = PrepareActiveReplacement(next)
	matched, attempted, err := s.ReplaceActiveIfUnchangedPinnedKindOwned(ctx, before, next, pin, owner, op, &notice)
	if notice != nil {
		notice()
	}
	if err != nil || !matched || !attempted {
		t.Fatalf("owned attempt: %v %v %v", matched, attempted, err)
	}
	got, _, err := s.ReadRetained("run")
	if err != nil || got.Title != "owned" {
		t.Fatalf("readback: %q %v", got.Title, err)
	}
	if err = handoff.AcknowledgeRelease(); err != nil {
		t.Fatal(err)
	}
	if err = handoff.TryRelease(); err != nil {
		t.Fatal(err)
	}
}

func TestKindWriterRetainsOriginalAttemptOnErrorAndPanic(t *testing.T) {
	for _, panicWrite := range []bool{false, true} {
		t.Run(map[bool]string{false: "error", true: "panic"}[panicWrite], func(t *testing.T) {
			ctx := context.Background()
			s, batch, owner, before := baselineFixture(t)
			a, err := batch.TryPromote(ctx, "one", owner)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Pin().Close()
			lease, err := s.TryRetainRootAuthority(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err = TryJoinKindProjection(ctx, lease, "dag", new(int)); err != nil {
				t.Fatal(err)
			}
			op, err := testBeginKindControlOperation(ctx, lease, "dag", "one")
			if err != nil {
				t.Fatal(err)
			}
			var handoff *KindOperationHandoff
			if err = s.TryBindKindOperationHandoffInto(op, &handoff); err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			s.kindFences = map[string]struct{}{"dag": {}}
			s.mu.Unlock()
			write := s.files.WriteJSON
			calls := 0
			s.writeJSON = func(path string, v any) error {
				calls++
				if err := write(path, v); err != nil {
					return err
				}
				if panicWrite {
					panic("post-write")
				}
				return errors.New("post-write")
			}
			next := before
			next.Title = "attempt"
			next = PrepareActiveReplacement(next)
			var notice func()
			var writeErr error
			panicked := false
			func() {
				defer func() {
					if notice != nil {
						notice()
					}
					if recover() != nil {
						panicked = true
					}
				}()
				_, _, writeErr = s.ReplaceActiveIfUnchangedPinnedKindOwned(ctx, before, next, a.Pin(), owner, op, &notice)
			}()
			if panicWrite != panicked || (!panicWrite && writeErr == nil) {
				t.Fatalf("write disposition: panic=%v err=%v", panicked, writeErr)
			}
			peer := New(s.files, nil)
			defer peer.Close()
			claim, _, _, err := peer.TryClaimUncertainWriteForPin(ctx, "one", a.Pin())
			if err != nil {
				t.Fatal(err)
			}
			defer claim.Close()
			if err = claim.Sync(ctx, peer); err != nil {
				t.Fatal(err)
			}
			guard, err := a.TryCommitUncertainWithKind(ctx, claim, op, "dag")
			if err != nil {
				t.Fatal(err)
			}
			projection := "attempt"
			cleanup, err := guard.Resolve()
			guard.Release()
			if err != nil {
				t.Fatal(err)
			}
			cleanup()
			if projection != "attempt" || calls != 1 {
				t.Fatalf("recovery repeated original write: %d", calls)
			}
			if err = handoff.AcknowledgeRelease(); err != nil {
				t.Fatal(err)
			}
			if err = handoff.TryRelease(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
