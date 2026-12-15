//go:build windows

package cef

import (
	"context"
	"errors"
	"testing"
	"time"
)

// The first reader finishes with another enable queued. Cancellation of the
// second reader must still dispatch the restore the first reader skipped.
func TestCancelledAXEnableReleasesLastHold(t *testing.T) {
	h := dispatchTestHost()
	defer h.closeDispatch()
	const handle Handle = 7
	h.axReads.enabled = map[Handle]int{handle: 1}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- h.holdPlatformAccessibility(ctx, 2, handle) }()
	var enable *doRequest
	select {
	case enable = <-h.cmdCh:
	case <-time.After(2 * time.Second):
		t.Fatal("second read did not dispatch enable")
	}
	h.releasePlatformAccessibility(1, handle)
	if got := h.platformAccessibilityHolders(handle); got != 1 {
		t.Fatalf("after first release: %d holders", got)
	}
	cancel()
	// Do not service the restore until the cancelled call has returned.
	// Its native cleanup must be queued without extending the read deadline.
	if err := dispatchReply(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
	select {
	case restore := <-h.cmdCh:
		h.executeRequest(enable)
		if h.platformAccessibilityHolders(handle) != 0 {
			t.Fatal("restore dispatched with a reader still active")
		}
		// No live native browser in this dispatch test.
		h.cancelQueued(restore, context.Canceled)
		h.executeRequest(restore)
	default:
		t.Fatal("second read returned without dispatching restore")
	}
}
