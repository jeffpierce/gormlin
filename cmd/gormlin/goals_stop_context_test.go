package main

import (
	"context"
	"testing"
	"time"
)

func TestGoalStopEffectsContextRetainsValuesAndFollowsHost(t *testing.T) {
	type key struct{}
	host, cancelHost := context.WithCancel(context.Background())
	sourceBase := context.WithValue(context.Background(), key{}, "accepted-request")
	source, cancelSource := context.WithCancel(sourceBase)
	effects, release := goalStopEffectsContextFactory(host)(source)
	defer release()

	cancelSource()
	if effects.Err() != nil {
		t.Fatalf("source cancellation reached effects context: %v", effects.Err())
	}
	if got := effects.Value(key{}); got != "accepted-request" {
		t.Fatalf("accepted request value = %v", got)
	}

	cancelHost()
	waitForContextCancellation(t, effects)

	alreadyCanceledHost, cancelAlreadyCanceledHost := context.WithCancel(context.Background())
	cancelAlreadyCanceledHost()
	lateEffects, releaseLate := goalStopEffectsContextFactory(alreadyCanceledHost)(sourceBase)
	defer releaseLate()
	waitForContextCancellation(t, lateEffects)
}

func waitForContextCancellation(t *testing.T, ctx context.Context) {
	t.Helper()
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("host lifetime cancellation did not reach effects context")
	}
}
