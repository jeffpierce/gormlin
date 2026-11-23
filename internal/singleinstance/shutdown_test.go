//go:build windows

package singleinstance

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A primary that has decided to quit answers a forward with the typed
// shutting_down reply, delivers nothing, and still answers a probe with its pid;
// declining the quit restores normal delivery.
func TestForwardDuringShutdownGetsTypedReplyAndIsNotDelivered(t *testing.T) {
	root := filepath.Join(t.TempDir(), "profile")
	log := quietLogger()
	primary, err := Acquire(root, log)
	if err != nil || !primary.Primary() {
		t.Fatalf("acquire primary: %v", err)
	}
	defer primary.Close()

	primary.SetShuttingDown(true)
	pid, err := ForwardPID(root, FocusPayload, 2*time.Second, log)
	if !errors.Is(err, ErrOwnerShuttingDown) || pid != uint32(os.Getpid()) {
		t.Fatalf("forward during shutdown: pid=%d err=%v, want pid %d and ErrOwnerShuttingDown", pid, err, os.Getpid())
	}
	select {
	case got := <-primary.Activations():
		t.Fatalf("a shutting-down owner must not queue the activation, got %q", got)
	case <-time.After(100 * time.Millisecond):
	}
	if probed, err := Probe(root, 2*time.Second, log); err != nil || probed != uint32(os.Getpid()) {
		t.Fatalf("probe during shutdown: pid=%d err=%v", probed, err)
	}

	primary.SetShuttingDown(false)
	if err := Forward(root, FocusPayload, 2*time.Second, log); err != nil {
		t.Fatalf("forward after the quit was declined: %v", err)
	}
	select {
	case got := <-primary.Activations():
		if got != FocusPayload {
			t.Fatalf("received %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("activation not delivered after shutdown was cancelled")
	}
}

func TestShutdownGreetingRoundTrips(t *testing.T) {
	if pid, ok := parseGreeting(greetingFor(1234)); !ok || pid != 1234 {
		t.Fatalf("greeting round trip: %d %v", pid, ok)
	}
	if _, ok := parseGreeting("singleinstance:ok"); ok {
		t.Fatal("a non-greeting must not parse")
	}
}
