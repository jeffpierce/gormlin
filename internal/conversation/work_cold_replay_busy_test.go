package conversation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestColdReplayBusyHubDoesNotHoldWorkWriter(t *testing.T) {
	_, _, dispatch, _, _ := workStopFixture(t)
	hub.mu.Lock()
	done := make(chan error, 1)
	go func() { _, _, err := dispatch.Prepare(context.Background()); done <- err }()
	select {
	case err := <-done:
		hub.mu.Unlock()
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "work_replay_hub_busy" {
			t.Fatalf("busy hub did not yield a retryable result: %v", err)
		}
	case <-time.After(2 * time.Second):
		hub.mu.Unlock()
		<-done
		t.Fatal("cold replay waited on the busy hub while holding work state")
	}
	if _, _, err := dispatch.Prepare(context.Background()); err != nil {
		t.Fatalf("verification did not recover: %v", err)
	}
}
