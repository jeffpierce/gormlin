package goalruntime

import (
	"context"
	"testing"
	"time"
)

// The goal store names the moment a parked goal becomes due for a check-in,
// and a check-in's own write raises the store's signal so the scheduler reads
// that moment again; once the goal is no longer parked nothing is due.
func TestParkedGoalNamesItsCheckInMomentAndAWriteRaisesTheSignal(t *testing.T) {
	r, c, _, _, _, _ := childWakeRetryFixture(t)
	ctx := context.Background()
	changes := r.store.Subscribe()
	defer changes.Close()
	select {
	case <-changes.C():
	default:
	}
	interval := time.Hour
	due, parked, err := r.store.NextCheckIn(ctx, interval)
	if err != nil || !parked {
		t.Fatalf("parked goal: due=%v parked=%v err=%v", due, parked, err)
	}
	if until := time.Until(due); until <= interval-time.Minute || until > interval {
		t.Fatalf("check-in due in %s, want about %s", until, interval)
	}
	time.Sleep(5 * time.Millisecond)
	if started, err := r.CheckInOnParkedGoals(ctx, ctx, c, time.Millisecond, syntheticChildRoute); err != nil || started != 1 {
		t.Fatalf("check-in: started=%d err=%v", started, err)
	}
	select {
	case <-changes.C():
	default:
		t.Fatal("the check-in's goal write did not raise the store's signal")
	}
	if _, parked, err := r.store.NextCheckIn(ctx, time.Millisecond); err != nil || parked {
		t.Fatalf("after the check-in: parked=%v err=%v", parked, err)
	}
}
