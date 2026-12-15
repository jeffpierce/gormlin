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
	h.axReads.restores = make(chan Handle, maxAXReads)
	h.axReads.enabled = map[Handle]axHold{handle: {readers: 1}}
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
	if got := h.axReads.enabled[handle].readers; got != 1 {
		t.Fatalf("after first release: %d holders", got)
	}
	// Leave the ordinary queue full when the last reader cancels.
	h.cmdCh <- enable
	cancel()
	// Do not service the restore until the cancelled call has returned.
	// Its native cleanup must be queued without extending the read deadline.
	if err := dispatchReply(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
	select {
	case restore := <-h.axReads.restores:
		h.executeRequest(<-h.cmdCh)
		if restore != handle || h.axReads.enabled[handle] != (axHold{restoreID: 2}) {
			t.Fatal("last reader lost the restore while the ordinary queue was full")
		}
		h.restorePlatformAccessibility(restore)
		if len(h.axReads.enabled) != 0 {
			t.Fatal("retired handle still owns a restore slot")
		}
	default:
		t.Fatal("second read returned without dispatching restore")
	}
}
