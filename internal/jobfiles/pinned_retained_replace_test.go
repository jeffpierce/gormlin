package jobfiles

import (
	"context"
	"testing"
)

func TestPinnedRetainedReplacementPreservesArchiveHome(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "archived", Kind: "synthetic", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if err := s.Archive("archived"); err != nil {
		t.Fatal(err)
	}
	before, archived, err := s.ReadRetained("archived")
	if err != nil || !archived {
		t.Fatalf("read archived: %v %v", archived, err)
	}
	next := before
	next.Cause = "retained diagnostic"
	next = PrepareActiveReplacement(next)
	pin, err := s.BeginFinalization(before.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	var notify func()
	matched, attempted, err := s.ReplaceRetainedIfUnchangedPinned(ctx, before, next, false, pin, &notify)
	if err != nil || matched || attempted || notify != nil {
		t.Fatalf("wrong home was not no-effect: %v %v %v", matched, attempted, err)
	}
	matched, attempted, err = s.ReplaceRetainedIfUnchangedPinned(ctx, before, next, true, pin, &notify)
	if notify != nil {
		notify()
	}
	if err != nil || !matched || !attempted {
		t.Fatalf("archive replacement: %v %v %v", matched, attempted, err)
	}
	confirmed, err := s.ConfirmRetainedReplacement(ctx, next, true)
	if err != nil || !confirmed {
		t.Fatalf("exact archive confirmation: %v %v", confirmed, err)
	}
	guard, err := pin.TryCommit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	guard()
	after, stillArchived, err := s.ReadRetained("archived")
	if err != nil || !stillArchived || after.Cause != next.Cause {
		t.Fatalf("archive changed home or body: %+v %v %v", after, stillArchived, err)
	}
}
