package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// A held child wake is rechecked when something it reads changes, a burst of
// changes is one recheck, an idle host does not recheck on a clock, and with
// no wake held a change does not start a recheck at all (gormlin_bugs:270:
// the loop rechecked every 30 s while a wake was held, forever).
func TestGoalChildWakeWatchRechecksOnChangeNotOnClock(t *testing.T) {
	gap, fallback := childWakeRecheckGap, childWakeFallback
	childWakeRecheckGap, childWakeFallback = 100*time.Millisecond, statewatch.Backoff{First: time.Hour, Max: time.Hour}
	defer func() { childWakeRecheckGap, childWakeFallback = gap, fallback }()

	var passes atomic.Int32
	var held atomic.Bool
	held.Store(true)
	retry := func(context.Context) error {
		passes.Add(1)
		if held.Load() {
			return errors.New("goal child wake successor chain unavailable")
		}
		return nil
	}
	signal := make(chan struct{}, 1)
	hub := statewatch.NewHub()
	ctx, cancel := context.WithCancel(context.Background())
	w := &windowStartup{ctx: ctx, log: slog.New(slog.NewTextHandler(io.Discard, nil)), published: true,
		normal: &windowNormal{retryChildWakes: retry, childWakeRetry: signal, stateHub: hub}}
	done := make(chan struct{})
	go func() { defer close(done); w.watchGoalChildWakes() }()
	defer func() { cancel(); <-done }()

	base := int32(0) // rechecks a burst may add beyond its first (one more at the end of the gap)
	expect := func(when string, want int32) {
		t.Helper()
		time.Sleep(400 * time.Millisecond)
		if got := passes.Load(); got != want+base {
			t.Fatalf("%s: %d rechecks, want %d", when, got, want+base)
		}
	}
	expect("held wake, nothing changed", 1)
	hub.Changed(seam.StateTopicConversationInbox, seam.StateScopeGlobal, 0)
	expect("a chat inbox changed", 2)
	for i := 0; i < 10; i++ {
		hub.Changed(seam.StateTopicConversationInbox, seam.StateScopeGlobal, 0)
	}
	time.Sleep(400 * time.Millisecond)
	if got := passes.Load(); got < 3 || got > 4 {
		t.Fatalf("a burst of ten changes: %d rechecks, want 3 (or 4: one at its start, one at the end of the gap)", got)
	}
	base = passes.Load() - 3
	hub.Changed(seam.StateTopicJobs, seam.StateScopeGlobal, 0)
	expect("an unrelated jobs change", 3)
	held.Store(false)
	signal <- struct{}{}
	expect("the child observer's failure signal", 4)
	hub.Changed(seam.StateTopicConversationInbox, seam.StateScopeGlobal, 0)
	expect("a change with no wake held", 4)
	signal <- struct{}{}
	expect("the failure signal with no wake held", 5)
}
