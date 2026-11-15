package jobfiles

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func TestKindProjectionPeersShareExactRootGeneration(t *testing.T) {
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
	x, y := new(int), new(int)
	var got [2]any
	var installed [2]bool
	var errs [2]error
	var wg sync.WaitGroup
	for i, item := range []struct {
		lease     *RootAuthorityLease
		candidate any
	}{{la, x}, {lb, y}} {
		wg.Add(1)
		go func(i int, l *RootAuthorityLease, candidate any) {
			defer wg.Done()
			for {
				got[i], installed[i], errs[i] = TryJoinKindProjection(ctx, l, "dag", candidate)
				if !errors.Is(errs[i], ErrFinalizationBusy) {
					return
				}
			}
		}(i, item.lease, item.candidate)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || got[0] != got[1] || installed[0] == installed[1] {
		t.Fatalf("joins: %v %v %v", got, installed, errs)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if p, created, err := TryJoinKindProjection(canceled, la, "other", new(int)); p != nil || created || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v %v %v", p, created, err)
	}
}

func TestKindProjectionDoesNotCrossRootGenerations(t *testing.T) {
	ctx := context.Background()
	a := newFinalizationStore(t)
	lease, err := a.TryRetainRootAuthority(ctx)
	if err != nil {
		t.Fatal(err)
	}
	old, created, err := TryJoinKindProjection(ctx, lease, "dag", new(int))
	if err != nil || !created {
		t.Fatalf("first join: %v %v", created, err)
	}
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	if err = lease.TryClose(); err != nil {
		t.Fatal(err)
	}
	if _, _, err = TryJoinKindProjection(ctx, lease, "dag", new(int)); !errors.Is(err, ErrStoreClosed) {
		t.Fatalf("closed lease: %v", err)
	}
	b := New(a.files, nil)
	defer b.Close()
	next, err := b.TryRetainRootAuthority(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer next.TryClose()
	current, created, err := TryJoinKindProjection(ctx, next, "dag", new(int))
	if err != nil || !created || current == old {
		t.Fatalf("new generation reused projection: %v %v", created, err)
	}
}
