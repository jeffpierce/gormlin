package jobfiles

import (
	"context"
	"errors"
	"testing"
)

func baselineFixture(t *testing.T) (*Store, *BaselineWatch, *OwnerOperationLease, Job) {
	t.Helper()
	ctx := context.Background()
	s := newFinalizationStore(t)
	for _, id := range []string{"one", "other"} {
		if err := s.Write(Job{ID: id, Kind: "dag", State: StateDone}); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	stamp, err := s.ScanRetained(ctx, func(e RetainedEntry) error {
		if e.Problem != "" {
			t.Fatalf("scan: %+v", e)
		}
		ids = append(ids, e.ID)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.BeginBaselineWatch(stamp, ids)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	pg, err := b.TryPublish(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pg.Commit()
	pg.Release()
	lease, err := s.TryBeginOwnerOperation(ctx, "one")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := lease.TryRelease(); err != nil {
			t.Error(err)
		}
	})
	before, _, err := s.ReadRetained("one")
	if err != nil {
		t.Fatal(err)
	}
	return s, b, lease, before
}
func TestBaselineWatchSelectedWriteAndABA(t *testing.T) {
	ctx := context.Background()
	s, b, lease, before := baselineFixture(t)
	if err := s.Write(Job{ID: "other", Kind: "dag", State: StateDone, Title: "unrelated"}); err != nil {
		t.Fatal(err)
	}
	_, finishOther, err := s.BeginSidecarMutation(ctx, "other", LogExt)
	if err != nil {
		t.Fatal(err)
	}
	a, err := b.TryPromote(ctx, "one", lease)
	finishOther()
	if err != nil {
		t.Fatalf("unrelated mutation or in-flight sidecar: %v", err)
	}
	defer a.Pin().Close()
	next := before
	next.Title = "updated"
	next = PrepareActiveReplacement(next)
	var notify func()
	matched, attempted, err := s.ReplaceActiveIfUnchangedPinned(ctx, before, next, a.Pin(), &notify)
	if notify != nil {
		notify()
	}
	if err != nil || !matched || !attempted {
		t.Fatalf("replace: %v %v %v", matched, attempted, err)
	}
	g, err := a.TryCommit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	g.Commit()
	g.Release()
	a2, err := b.TryPromote(ctx, "one", lease)
	if err != nil {
		t.Fatalf("own rebase: %v", err)
	}
	defer a2.Pin().Close()
	if err = s.Write(before); err != nil {
		t.Fatal(err)
	}
	if err = s.Write(next); err != nil {
		t.Fatal(err)
	}
	if g, err := a2.TryCommit(ctx); !errors.Is(err, ErrFinalizationChanged) || g != nil {
		t.Fatalf("ABA accepted: %v", err)
	}
}
func TestBaselineWatchUncertainOriginalRebases(t *testing.T) {
	ctx := context.Background()
	s, b, lease, before := baselineFixture(t)
	a, err := b.TryPromote(ctx, "one", lease)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Pin().Close()
	next := before
	next.Title = "uncertain"
	next = PrepareActiveReplacement(next)
	write := s.files.WriteJSON
	s.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
			return err
		}
		return errors.New("synthetic post-write failure")
	}
	var notify func()
	matched, attempted, err := s.ReplaceActiveIfUnchangedPinned(ctx, before, next, a.Pin(), &notify)
	if notify != nil {
		notify()
	}
	if err == nil || matched || !attempted {
		t.Fatalf("uncertainty: %v %v %v", matched, attempted, err)
	}
	claim, _, _, err := s.TryClaimUncertainWriteForPin(ctx, "one", a.Pin())
	if err != nil {
		t.Fatal(err)
	}
	defer claim.Close()
	if err = claim.Sync(ctx, s); err != nil {
		t.Fatal(err)
	}
	guard, err := a.TryCommitUncertain(ctx, claim)
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := guard.Resolve()
	guard.Release()
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	a2, err := b.TryPromote(ctx, "one", lease)
	if err != nil {
		t.Fatalf("resolved rebase: %v", err)
	}
	a2.Pin().Close()
}
func TestBaselineWatchRejectsStaleScanAndActiveSidecar(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "one", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	stamp, err := s.ScanRetained(ctx, func(RetainedEntry) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Write(Job{ID: "other", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if b, err := s.BeginBaselineWatch(stamp, []string{"one"}); !errors.Is(err, ErrRetainedChanged) || b != nil {
		t.Fatalf("stale scan accepted: %v", err)
	}
	stamp = s.RetainedStamp()
	b, err := s.BeginBaselineWatch(stamp, []string{"one"})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	_, finish, err := s.BeginSidecarMutation(ctx, "one", LogExt)
	if err != nil {
		t.Fatal(err)
	}
	if g, err := b.TryPublish(ctx); !errors.Is(err, ErrFinalizationBusy) || g != nil {
		finish()
		t.Fatalf("active sidecar accepted: %v", err)
	}
	finish()
	if g, err := b.TryPublish(ctx); !errors.Is(err, ErrFinalizationChanged) || g != nil {
		t.Fatalf("sidecar end did not invalidate: %v", err)
	}
}
