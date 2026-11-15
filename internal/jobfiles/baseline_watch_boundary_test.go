package jobfiles

import (
	"context"
	"errors"
	"testing"
)

func TestBaselineWatchCrossWrapperAndPlacement(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "one", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	peer := New(s.files, nil)
	defer func() {
		if err := peer.Close(); err != nil {
			t.Error(err)
		}
	}()
	if !s.SameAuthority(peer) {
		t.Fatal("peer did not share authority")
	}
	stamp, err := s.ScanRetained(ctx, func(RetainedEntry) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	batch, err := s.BeginBaselineWatch(stamp, []string{"one"})
	if err != nil {
		t.Fatal(err)
	}
	defer batch.Close()
	place, err := peer.BeginPlacement("one")
	if err != nil {
		t.Fatal(err)
	}
	if g, err := batch.TryPublish(ctx); !errors.Is(err, ErrFinalizationBusy) || g != nil {
		place.Release()
		t.Fatalf("placement was ignored: %v", err)
	}
	place.Release()
	guard, err := batch.TryPublish(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = guard.Commit(); err != nil {
		t.Fatal(err)
	}
	guard.Release()
	if err = guard.Commit(); !errors.Is(err, ErrFinalizationClosed) {
		t.Fatalf("released guard committed: %v", err)
	}
	lease, err := peer.TryBeginOwnerOperation(ctx, "one")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := lease.TryRelease(); err != nil {
			t.Error(err)
		}
	}()
	if err = peer.Write(Job{ID: "one", Kind: "dag", State: StateDone, Title: "peer"}); err != nil {
		t.Fatal(err)
	}
	if a, err := batch.TryPromote(ctx, "one", lease); !errors.Is(err, ErrFinalizationChanged) || a != nil {
		t.Fatalf("peer mutation was ignored: %v", err)
	}
}
func TestBaselineWatchBudgetAndLeaseIdentity(t *testing.T) {
	s := newFinalizationStore(t)
	stamp := s.RetainedStamp()
	watches := make([]*BaselineWatch, 0, MaxBaselineWatchBatches)
	for i := 0; i < MaxBaselineWatchBatches; i++ {
		b, err := s.BeginBaselineWatch(stamp, nil)
		if err != nil {
			t.Fatal(err)
		}
		watches = append(watches, b)
	}
	if b, err := s.BeginBaselineWatch(stamp, nil); !errors.Is(err, ErrBaselineWatchCapacity) || b != nil {
		t.Fatalf("empty-batch budget ignored: %v", err)
	}
	for _, b := range watches {
		b.Close()
	}
	b, err := s.BeginBaselineWatch(stamp, nil)
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	if b, err := s.BeginBaselineWatch(stamp, make([]string, MaxBaselineWatchEntries+1)); !errors.Is(err, ErrBaselineWatchCapacity) || b != nil {
		t.Fatalf("entry budget ignored: %v", err)
	}
	s2, b2, lease, _ := baselineFixture(t)
	_ = s2
	wrong, err := s2.TryBeginOwnerOperation(context.Background(), "other")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := wrong.TryRelease(); err != nil {
			t.Error(err)
		}
	}()
	if a, err := b2.TryPromote(context.Background(), "one", wrong); !errors.Is(err, ErrFinalizationChanged) || a != nil {
		t.Fatalf("foreign lease accepted: %v", err)
	}
	a, err := b2.TryPromote(context.Background(), "one", lease)
	if err != nil {
		t.Fatal(err)
	}
	a.Pin().Close()
}
