package jobfiles

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestOwnedPinnedReplacementUsesExactLiveLeaseWithoutWaitingForRoot(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "target", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	before, _, err := s.ReadRetained("target")
	if err != nil {
		t.Fatal(err)
	}
	lease, err := s.TryBeginOwnerOperation(ctx, "target")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := lease.TryRelease(); err != nil {
			t.Errorf("owner release: %v", err)
		}
	}()
	pin, err := s.BeginFinalization("target")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	next := before
	next.Title = "owned"
	next = PrepareActiveReplacement(next)
	files, err := filestore.New(s.files.Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	peer := New(files, nil)
	defer peer.Close()
	var notify func()
	if matched, attempted, err := peer.ReplaceActiveIfUnchangedPinnedOwned(ctx, before, next, pin, lease, &notify); !errors.Is(err, ErrFinalizationChanged) || matched || attempted || notify != nil {
		t.Fatalf("wrong wrapper: %v %v %v", matched, attempted, err)
	}
	s.mu.Lock()
	matched, attempted, err := s.ReplaceActiveIfUnchangedPinnedOwned(ctx, before, next, pin, lease, &notify)
	s.mu.Unlock()
	if !errors.Is(err, ErrFinalizationBusy) || matched || attempted || notify != nil {
		t.Fatalf("root contention: %v %v %v", matched, attempted, err)
	}
	matched, attempted, err = s.ReplaceActiveIfUnchangedPinnedOwned(ctx, before, next, pin, lease, &notify)
	if err != nil || !matched || !attempted || notify == nil {
		t.Fatalf("owned replacement: %v %v %v", matched, attempted, err)
	}
	notify()
	if err = s.Close(); !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("lease lost wrapper hold: %v", err)
	}
	got, _, err := s.ReadRetained("target")
	if err != nil || got.Title != "owned" {
		t.Fatalf("result: %+v %v", got, err)
	}
}
