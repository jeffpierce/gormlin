//go:build windows || darwin || linux

package main

import (
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// TestStubbornOwnerHelper is a witness tool, not a test: with
// GORMLIN_STUBBORN_OWNER_ROOT set it claims that profile root like a running
// Gormlin and then refuses to exit, so a --restart-running successor or a
// second launch can be watched failing safely. Without the variable it skips.
//
//	GORMLIN_STUBBORN_OWNER_MODE=shutting_down (default): answers every forward
//	  with the typed shutting_down reply.
//	GORMLIN_STUBBORN_OWNER_MODE=ack: acknowledges forwards as delivered and then
//	  does nothing (the 2026-11-22 21:50 hang).
//
// Build it as gormlin-stubborn-owner.exe (the name must contain "gormlin" for
// the successor to offer to end it):
//
//	go test -c -o <scratch>\gormlin-stubborn-owner.exe ./cmd/gormlin
func TestStubbornOwnerHelper(t *testing.T) {
	root := os.Getenv("GORMLIN_STUBBORN_OWNER_ROOT")
	if root == "" {
		t.Skip("witness helper: set GORMLIN_STUBBORN_OWNER_ROOT to run")
	}
	holder, err := singleinstance.Acquire(root, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err != nil || !holder.Primary() {
		t.Fatalf("stubborn owner could not claim %s: %v", root, err)
	}
	if os.Getenv("GORMLIN_STUBBORN_OWNER_MODE") != "ack" {
		holder.SetShuttingDown(true)
	}
	go func() {
		for range holder.Activations() { // acknowledged by the listener on enqueue; never acted on
		}
	}()
	_, _ = io.WriteString(os.Stdout, "stubborn owner holds the profile; end this process to release it\n")
	time.Sleep(time.Hour)
}
