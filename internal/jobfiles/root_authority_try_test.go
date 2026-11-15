package jobfiles

import (
	"context"
	"errors"
	"testing"
)

func TestTryRetainRootAuthorityBusyCancelAndGeneration(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	s.lifeMu.Lock()
	if p, err := s.TryRetainRootAuthority(ctx); !errors.Is(err, ErrFinalizationBusy) || p != nil {
		s.lifeMu.Unlock()
		t.Fatalf("wrapper contention: %v", err)
	}
	s.lifeMu.Unlock()
	rootAuthorities.Lock()
	if p, err := s.TryRetainRootAuthority(ctx); !errors.Is(err, ErrFinalizationBusy) || p != nil {
		rootAuthorities.Unlock()
		t.Fatalf("registry contention: %v", err)
	}
	rootAuthorities.Unlock()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if p, err := s.TryRetainRootAuthority(cancelled); !errors.Is(err, context.Canceled) || p != nil {
		t.Fatalf("cancel: %v", err)
	}
	lease, err := s.TryRetainRootAuthority(ctx)
	if err != nil {
		t.Fatal(err)
	}
	generation := lease.Generation()
	if generation == "" {
		t.Fatal("empty generation")
	}
	rootAuthorities.Lock()
	if err = lease.TryClose(); !errors.Is(err, ErrFinalizationBusy) {
		rootAuthorities.Unlock()
		t.Fatalf("busy release: %v", err)
	}
	rootAuthorities.Unlock()
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	peer := New(s.files, nil)
	peerLease, err := peer.TryRetainRootAuthority(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if peerLease.Generation() != generation {
		t.Fatal("closed wrapper replaced retained root generation")
	}
	if err = lease.TryClose(); err != nil {
		t.Fatal(err)
	}
	if err = lease.TryClose(); err != nil {
		t.Fatal(err)
	}
	if err = peer.Close(); err != nil {
		t.Fatal(err)
	}
	if err = peerLease.TryClose(); err != nil {
		t.Fatal(err)
	}
	next := New(s.files, nil)
	defer next.Close()
	fresh, err := next.TryRetainRootAuthority(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.TryClose()
	if fresh.Generation() == generation {
		t.Fatal("released root generation was reused")
	}
	if _, err = s.TryRetainRootAuthority(ctx); !errors.Is(err, ErrStoreClosed) {
		t.Fatalf("closed wrapper retained: %v", err)
	}
}
