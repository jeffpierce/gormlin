package jobfiles

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/filestore"
	"testing"
)

func TestOwnerLeaseTryValidateExactWrapperAndLifetime(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	files, err := filestore.New(s.files.Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	peer := New(files, nil)
	defer peer.Close()
	lease, err := s.TryBeginOwnerOperation(ctx, "one")
	if err != nil {
		t.Fatal(err)
	}
	if err = lease.TryValidate(ctx, s, "one"); err != nil {
		t.Fatal(err)
	}
	if err = lease.TryValidate(ctx, peer, "one"); !errors.Is(err, ErrFinalizationChanged) {
		t.Fatalf("peer wrapper: %v", err)
	}
	if err = lease.TryValidate(ctx, s, "other"); !errors.Is(err, ErrFinalizationChanged) {
		t.Fatalf("other ID: %v", err)
	}
	if err = s.Close(); !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("active lease allowed close: %v", err)
	}
	lease.mu.Lock()
	err = lease.TryValidate(ctx, s, "one")
	lease.mu.Unlock()
	if !errors.Is(err, ErrFinalizationBusy) {
		t.Fatalf("lease contention: %v", err)
	}
	s.lifeMu.Lock()
	err = lease.TryValidate(ctx, s, "one")
	s.lifeMu.Unlock()
	if !errors.Is(err, ErrFinalizationBusy) {
		t.Fatalf("wrapper contention: %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err = lease.TryValidate(canceled, s, "one"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if err = lease.TryRelease(); err != nil {
		t.Fatal(err)
	}
	if err = lease.TryValidate(ctx, s, "one"); !errors.Is(err, ErrFinalizationChanged) {
		t.Fatalf("released lease: %v", err)
	}
}
