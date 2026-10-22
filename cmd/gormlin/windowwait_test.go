package main

import (
	"context"
	"testing"
	"time"
)

// Captured after the packaged native-close/process-exit replay.
// A native close must not need a CLI diagnostic timer.
func TestWindowWaitNativeCloseWithoutDiagnosticTimer(t *testing.T) {
	done := make(chan struct{})
	close(done)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if got := waitForWindowExit(ctx, done, -1, nil); got != "shell-closed" {
		t.Fatalf("native close returned %q", got)
	}
}

func TestWindowWaitCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := waitForWindowExit(ctx, nil, -1, nil); got != "interrupt" {
		t.Fatalf("cancellation returned %q", got)
	}
}

func TestWindowWaitDiagnosticTimer(t *testing.T) {
	if got := waitForWindowExit(context.Background(), nil, 0, nil); got != "exit-after-seconds" {
		t.Fatalf("diagnostic timer returned %q", got)
	}
}
