package jobfiles

import (
	"context"
	"errors"
	"testing"
)

func TestFinalizationTryCloseRetainsBusyAuthority(t *testing.T) {
	s := newFinalizationStore(t)
	p, err := s.BeginFinalization("one")
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	if err = p.TryClose(); !errors.Is(err, ErrFinalizationBusy) {
		s.mu.Unlock()
		t.Fatalf("locked Jobs authority: %v", err)
	}
	s.mu.Unlock()
	rootAuthorities.Lock()
	if err = p.TryClose(); !errors.Is(err, ErrFinalizationBusy) {
		rootAuthorities.Unlock()
		t.Fatalf("locked root registry: %v", err)
	}
	rootAuthorities.Unlock()
	release, err := p.TryCommit(context.Background())
	if err != nil {
		t.Fatalf("busy close consumed pin: %v", err)
	}
	if err = p.TryClose(); !errors.Is(err, ErrFinalizationBusy) {
		release()
		t.Fatalf("active guard close: %v", err)
	}
	release()
	if err = p.TryClose(); err != nil {
		t.Fatalf("close retry: %v", err)
	}
	if err = p.TryClose(); err != nil {
		t.Fatalf("repeat close: %v", err)
	}
	if _, err = p.TryCommit(context.Background()); !errors.Is(err, ErrFinalizationClosed) {
		t.Fatalf("closed pin remained usable: %v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.finalization) != 0 {
		t.Fatal("finalization watch leaked")
	}
}
