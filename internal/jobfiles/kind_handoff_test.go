package jobfiles

import (
	"context"
	"errors"
	"testing"
)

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
