package jobfiles

import (
	"context"
	"errors"
	"testing"
)

func TestTryAdmissionsRemainResponsiveUnderJobsContention(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	s.mu.Lock()
	if stamp, err := s.TryRetainedStamp(ctx); !errors.Is(err, ErrFinalizationBusy) || stamp.Epoch != "" {
		s.mu.Unlock()
		t.Fatalf("stamp: %+v %v", stamp, err)
	}
	if pin, err := s.TryBeginFinalization(ctx, "one"); !errors.Is(err, ErrFinalizationBusy) || pin != nil {
		s.mu.Unlock()
		t.Fatalf("pin: %v", err)
	}
	if lease, err := s.TryBeginOwnerOperation(ctx, "one"); !errors.Is(err, ErrFinalizationBusy) || lease != nil {
		s.mu.Unlock()
		t.Fatalf("lease: %v", err)
	}
	s.mu.Unlock()
	stamp, err := s.TryRetainedStamp(ctx)
	if err != nil || stamp.Epoch == "" {
		t.Fatalf("stamp after release: %+v %v", stamp, err)
	}
	pin, err := s.TryBeginFinalization(ctx, "one")
	if err != nil {
		t.Fatal(err)
	}
	lease, err := s.TryBeginOwnerOperation(ctx, "one")
	if err != nil {
		pin.Close()
		t.Fatal(err)
	}
	lease.state.mu.Lock()
	if err = lease.TryRelease(); !errors.Is(err, ErrFinalizationBusy) {
		lease.state.mu.Unlock()
		t.Fatalf("busy lease release: %v", err)
	}
	lease.state.mu.Unlock()
	if err = lease.TryRelease(); err != nil {
		t.Fatal(err)
	}
	if err = pin.TryClose(); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = s.TryRetainedStamp(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled stamp: %v", err)
	}
}
