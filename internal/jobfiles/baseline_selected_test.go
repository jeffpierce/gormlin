package jobfiles

import (
	"context"
	"errors"
	"testing"
)

func TestSelectedBaselineIndependentOfCatalogBudget(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "one", Kind: "dag", State: StateDone, Title: "original"}); err != nil {
		t.Fatal(err)
	}
	stamp := s.RetainedStamp()
	batches := make([]*BaselineWatch, 0, MaxBaselineWatchBatches)
	for i := 0; i < MaxBaselineWatchBatches; i++ {
		b, err := s.BeginBaselineWatch(stamp, nil)
		if err != nil {
			t.Fatal(err)
		}
		batches = append(batches, b)
	}
	defer func() {
		for _, b := range batches {
			b.Close()
		}
	}()
	lease, err := s.TryBeginOwnerOperation(ctx, "one")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := lease.TryRelease(); err != nil {
			t.Error(err)
		}
	}()
	selected, job, archived, err := s.BeginSelectedBaseline(ctx, "one", lease)
	if err != nil {
		t.Fatal(err)
	}
	defer selected.Close()
	if archived || job.Title != "original" {
		t.Fatalf("wrong exact read: %+v %v", job, archived)
	}
	if err = s.Write(Job{ID: "other", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	pg, err := selected.TryPublish(ctx)
	if err != nil {
		t.Fatalf("unrelated mutation blocked selection: %v", err)
	}
	if err = pg.Commit(); err != nil {
		t.Fatal(err)
	}
	pg.Release()
	a, err := selected.TryPromote(ctx, "one", lease)
	if err != nil {
		t.Fatal(err)
	}
	a.Pin().Close()
}
func TestSelectedBaselineRejectsPostReadABAAndWrongLease(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	original := Job{ID: "one", Kind: "dag", State: StateDone, Title: "original"}
	if err := s.Write(original); err != nil {
		t.Fatal(err)
	}
	lease, err := s.TryBeginOwnerOperation(ctx, "one")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := lease.TryRelease(); err != nil {
			t.Error(err)
		}
	}()
	selected, before, _, err := s.BeginSelectedBaseline(ctx, "one", lease)
	if err != nil {
		t.Fatal(err)
	}
	defer selected.Close()
	changed := before
	changed.Title = "changed"
	if err = s.Write(changed); err != nil {
		t.Fatal(err)
	}
	if err = s.Write(before); err != nil {
		t.Fatal(err)
	}
	if pg, err := selected.TryPublish(ctx); !errors.Is(err, ErrFinalizationChanged) || pg != nil {
		t.Fatalf("post-read ABA accepted: %v", err)
	}
	other, err := s.TryBeginOwnerOperation(ctx, "one")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := other.TryRelease(); err != nil {
			t.Error(err)
		}
	}()
	fresh, _, _, err := s.BeginSelectedBaseline(ctx, "one", lease)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	pg, err := fresh.TryPublish(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = pg.Commit(); err != nil {
		t.Fatal(err)
	}
	pg.Release()
	if a, err := fresh.TryPromote(ctx, "one", other); !errors.Is(err, ErrFinalizationChanged) || a != nil {
		t.Fatalf("replacement lease accepted: %v", err)
	}
}
func TestSelectedBaselineCapacityReleases(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "one", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	lease, err := s.TryBeginOwnerOperation(ctx, "one")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := lease.TryRelease(); err != nil {
			t.Error(err)
		}
	}()
	selected := make([]*BaselineWatch, 0, MaxSelectedBaselineWatches)
	for i := 0; i < MaxSelectedBaselineWatches; i++ {
		b, _, _, err := s.BeginSelectedBaseline(ctx, "one", lease)
		if err != nil {
			t.Fatal(err)
		}
		selected = append(selected, b)
	}
	if b, _, _, err := s.BeginSelectedBaseline(ctx, "one", lease); !errors.Is(err, ErrBaselineWatchCapacity) || b != nil {
		t.Fatalf("selected budget ignored: %v", err)
	}
	for _, b := range selected {
		b.Close()
	}
	b, _, _, err := s.BeginSelectedBaseline(ctx, "one", lease)
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
}
