package jobfiles

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestKindOperationRetainsExactRootAndSeparatesRuns(t *testing.T) {
	ctx := context.Background()
	a := newFinalizationStore(t)
	b := New(a.files, nil)
	defer b.Close()
	la, err := a.TryRetainRootAuthority(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer la.TryClose()
	lb, err := b.TryRetainRootAuthority(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lb.TryClose()
	if _, _, err = TryJoinKindProjection(ctx, la, "dag", new(int)); err != nil {
		t.Fatal(err)
	}
	op, err := testBeginKindOperation(ctx, la, "dag", "run-one")
	if err != nil {
		t.Fatal(err)
	}
	if other, err := testBeginKindOperation(ctx, lb, "dag", "run-one"); other != nil || !errors.Is(err, ErrFinalizationBusy) {
		t.Fatalf("same run: %v", err)
	}
	other, err := testBeginKindOperation(ctx, lb, "dag", "run-two")
	if err != nil {
		t.Fatalf("unrelated run: %v", err)
	}
	if err = la.TryClose(); !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("pending operation lost root lease: %v", err)
	}
	if err = other.TryClose(); err != nil {
		t.Fatal(err)
	}
	if err = op.TryClose(); err != nil {
		t.Fatal(err)
	}
	if err = op.TryClose(); err != nil {
		t.Fatal(err)
	}
	peer, err := testBeginKindOperation(ctx, lb, "dag", "run-one")
	if err != nil {
		t.Fatal(err)
	}
	if err = peer.TryClose(); err != nil {
		t.Fatal(err)
	}
}

func TestKindOperationCapacityRefusalHasNoEffect(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	lease, err := s.TryRetainRootAuthority(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.TryClose()
	if _, _, err = TryJoinKindProjection(ctx, lease, "dag", new(int)); err != nil {
		t.Fatal(err)
	}
	ops := make([]*KindOperation, 0, maxKindOperations)
	for i := 0; i < maxKindOperations; i++ {
		op, err := testBeginKindOperation(ctx, lease, "dag", fmt.Sprintf("run-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		ops = append(ops, op)
	}
	defer func() {
		for _, op := range ops {
			_ = op.TryClose()
		}
	}()
	if op, err := testBeginKindOperation(ctx, lease, "dag", "overflow"); op != nil || !errors.Is(err, ErrKindOperationCapacity) {
		t.Fatalf("capacity: %v", err)
	}
	controls := make([]*KindOperation, 0, maxKindControlOperations)
	for i := 0; i < maxKindControlOperations; i++ {
		op, err := testBeginKindControlOperation(ctx, lease, "dag", fmt.Sprintf("control-%d", i))
		if err != nil {
			t.Fatalf("reserved control %d: %v", i, err)
		}
		controls = append(controls, op)
	}
	defer func() {
		for _, op := range controls {
			_ = op.TryClose()
		}
	}()
	if op, err := testBeginKindControlOperation(ctx, lease, "dag", "control-overflow"); op != nil || !errors.Is(err, ErrKindControlCapacity) {
		t.Fatalf("control capacity: %v", err)
	}
	if err := ops[1].TryClose(); err != nil {
		t.Fatalf("original operation could not resume: %v", err)
	}
	if err = ops[0].TryClose(); err != nil {
		t.Fatal(err)
	}
	op, err := testBeginKindOperation(ctx, lease, "dag", "overflow")
	if err != nil {
		t.Fatal(err)
	}
	if err = op.TryClose(); err != nil {
		t.Fatal(err)
	}
}

func TestKindOperationCloseBusyRetainsOwnership(t *testing.T) {
	s := newFinalizationStore(t)
	lease, err := s.TryRetainRootAuthority(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer lease.TryClose()
	if _, _, err = TryJoinKindProjection(context.Background(), lease, "dag", new(int)); err != nil {
		t.Fatal(err)
	}
	op, err := testBeginKindOperation(context.Background(), lease, "dag", "run")
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	err = op.TryClose()
	s.mu.Unlock()
	if !errors.Is(err, ErrFinalizationBusy) {
		t.Fatalf("close while root busy: %v", err)
	}
	if err = lease.TryClose(); !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("busy close dropped lease: %v", err)
	}
	if err = op.TryClose(); err != nil {
		t.Fatal(err)
	}
}

func TestKindOperationJoinsOriginalBaselineGuard(t *testing.T) {
	ctx := context.Background()
	s, batch, owner, _ := baselineFixture(t)
	rootLease, err := s.TryRetainRootAuthority(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rootLease.TryClose()
	if _, _, err = TryJoinKindProjection(ctx, rootLease, "dag", new(int)); err != nil {
		t.Fatal(err)
	}
	op, err := testBeginKindOperation(ctx, rootLease, "dag", "one")
	if err != nil {
		t.Fatal(err)
	}
	defer op.TryClose()
	a, err := batch.TryPromote(ctx, "one", owner)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Pin().Close()
	if g, err := a.TryCommitWithKind(ctx, op, "other"); g != nil || !errors.Is(err, ErrFinalizationChanged) {
		t.Fatalf("wrong kind: %v", err)
	}
	g, err := a.TryCommitWithKind(ctx, op, "dag")
	if err != nil {
		t.Fatal(err)
	}
	if err := op.TryClose(); !errors.Is(err, ErrFinalizationBusy) {
		t.Fatalf("guard did not retain operation: %v", err)
	}
	if err := g.Commit(); err != nil {
		t.Fatal(err)
	}
	g.Release()
	if err := op.TryClose(); err != nil {
		t.Fatal(err)
	}
}

func TestKindControlOriginalCommitSurvivesFullPools(t *testing.T) {
	ctx := context.Background()
	s, batch, owner, _ := baselineFixture(t)
	lease, err := s.TryRetainRootAuthority(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.TryClose()
	if _, _, err = TryJoinKindProjection(ctx, lease, "dag", new(int)); err != nil {
		t.Fatal(err)
	}
	original, err := testBeginKindControlOperation(ctx, lease, "dag", "one")
	if err != nil {
		t.Fatal(err)
	}
	defer original.TryClose()
	var held []*KindOperation
	defer func() {
		for _, op := range held {
			_ = op.TryClose()
		}
	}()
	for i := 0; i < maxKindOperations; i++ {
		op, err := testBeginKindOperation(ctx, lease, "dag", fmt.Sprintf("ordinary-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, op)
	}
	for i := 1; i < maxKindControlOperations; i++ {
		op, err := testBeginKindControlOperation(ctx, lease, "dag", fmt.Sprintf("control-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, op)
	}
	if op, err := testBeginKindControlOperation(ctx, lease, "dag", "overflow"); op != nil || !errors.Is(err, ErrKindControlCapacity) {
		t.Fatalf("control capacity: %v", err)
	}
	a, err := batch.TryPromote(ctx, "one", owner)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Pin().Close()
	g, err := a.TryCommitWithKind(ctx, original, "dag")
	if err != nil {
		t.Fatalf("original action could not resume: %v", err)
	}
	if err = g.Commit(); err != nil {
		t.Fatal(err)
	}
	g.Release()
}

func testBeginKindOperation(ctx context.Context, lease *RootAuthorityLease, kind, id string) (*KindOperation, error) {
	var op *KindOperation
	err := TryBeginKindOperationInto(ctx, lease, kind, id, &op)
	return op, err
}
func testBeginKindControlOperation(ctx context.Context, lease *RootAuthorityLease, kind, id string) (*KindOperation, error) {
	var op *KindOperation
	err := TryBeginKindControlOperationInto(ctx, lease, kind, id, &op)
	return op, err
}
