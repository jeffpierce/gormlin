package conversation

import (
	"context"
	"testing"
	"time"
)

// A cold replay whose command targets the origin's own conversation reads no
// rollover link, so another holder of the rollover books neither delays nor
// refuses it.
func TestColdReplayBusyHubDoesNotHoldWorkWriter(t *testing.T) {
	_, _, dispatch, _, _ := workStopFixture(t)
	hub.mu.Lock()
	done := make(chan error, 1)
	go func() { _, _, err := dispatch.Prepare(context.Background()); done <- err }()
	select {
	case err := <-done:
		hub.mu.Unlock()
		if err != nil {
			t.Fatalf("a busy rollover book refused the replay: %v", err)
		}
	case <-time.After(2 * time.Second):
		hub.mu.Unlock()
		<-done
		t.Fatal("cold replay waited on the busy rollover book")
	}
	if _, _, err := dispatch.Prepare(context.Background()); err != nil {
		t.Fatalf("a second replay failed: %v", err)
	}
}
