package jobfiles

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestKindHandoffRetainsUnconfirmedAttemptUntilRecovery(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "run", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	lease, err := s.TryRetainRootAuthority(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = TryJoinKindProjection(ctx, lease, "dag", new(int)); err != nil {
		t.Fatal(err)
	}
	op, err := testBeginKindControlOperation(ctx, lease, "dag", "run")
	if err != nil {
		t.Fatal(err)
	}
	var h *KindOperationHandoff
	if err = s.TryBindKindOperationHandoffInto(op, &h); err != nil {
		t.Fatal(err)
	}
	if err = h.Transfer(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.Done():
		t.Fatal("transfer completed without acknowledgement")
	default:
	}
	if err = s.Close(); !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("wrapper closed while handoff pending: %v", err)
	}
	write := s.files.WriteJSON
	s.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
			return err
		}
		return errors.New("injected post-write failure")
	}
	if err = s.Write(Job{ID: "run", Kind: "dag", State: StateDone, Title: "attempt"}); err == nil {
		t.Fatal("missing post-write failure")
	}
	if err = h.AcknowledgeRelease(); err != nil {
		t.Fatal(err)
	}
	if err = h.TryRelease(); !errors.Is(err, ErrWriteUnconfirmed) && !errors.Is(err, ErrFinalizationBusy) {
		t.Fatalf("unconfirmed attempt released: %v", err)
	}
	select {
	case <-h.Done():
		t.Fatal("unconfirmed marker was discarded")
	default:
	}
	if err = s.Close(); !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("wrapper lost pending use: %v", err)
	}
	claim, _, _, err := s.ClaimUncertainWrite("run")
	if err != nil {
		t.Fatal(err)
	}
	if err = claim.Sync(ctx, s); err != nil {
		t.Fatal(err)
	}
	g, err := claim.TryCommit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := g.Resolve()
	g.Release()
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	claim.Close()
	select {
	case <-h.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("acknowledged resolved handoff did not drain")
	}
	if err = s.Close(); err != nil {
		t.Fatalf("resolved wrapper did not close: %v", err)
	}
}

func TestKindHandoffRequiresDedicatedLease(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	l, err := s.TryRetainRootAuthority(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer l.TryClose()
	if _, _, err = TryJoinKindProjection(ctx, l, "dag", new(int)); err != nil {
		t.Fatal(err)
	}
	a, err := testBeginKindOperation(ctx, l, "dag", "a")
	if err != nil {
		t.Fatal(err)
	}
	defer a.TryClose()
	b, err := testBeginKindOperation(ctx, l, "dag", "b")
	if err != nil {
		t.Fatal(err)
	}
	defer b.TryClose()
	var h *KindOperationHandoff
	if err := s.TryBindKindOperationHandoffInto(a, &h); h != nil || !errors.Is(err, ErrFinalizationChanged) {
		t.Fatalf("shared lease accepted: %v", err)
	}
}
