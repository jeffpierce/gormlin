package cef

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestBoundedPumpDeadline(t *testing.T) {
	now := time.Unix(1700000000, 0)
	for _, tc := range []struct {
		delay int64
		want  time.Duration
	}{
		{-1, 0}, {0, 0}, {2, 2 * time.Millisecond},
		{100000, 4 * time.Millisecond}, {1<<31 - 1, 4 * time.Millisecond},
		{1<<63 - 1, 4 * time.Millisecond},
	} {
		var due atomic.Int64
		scheduleBoundedPump(&due, tc.delay, now, 4*time.Millisecond)
		if got := time.Unix(0, due.Load()).Sub(now); got != tc.want {
			t.Fatalf("delay %d: got %v, want %v", tc.delay, got, tc.want)
		}
	}
}

func TestIdlePumpPreservesPendingAndConsumePreservesReplacement(t *testing.T) {
	var due atomic.Int64
	now := time.Unix(1700000000, 0)
	scheduleBoundedPump(&due, 0, now, 4*time.Millisecond)
	observed := due.Load()
	scheduleBoundedPump(&due, 1<<31-1, now.Add(time.Millisecond), 4*time.Millisecond)
	if due.Load() != observed {
		t.Fatal("idle callback replaced pending immediate work")
	}
	scheduleBoundedPump(&due, 2, now.Add(time.Millisecond), 4*time.Millisecond)
	replacement := due.Load()
	if due.CompareAndSwap(observed, 0) || due.Load() != replacement {
		t.Fatal("consuming observed work erased a concurrent replacement")
	}
	if !due.CompareAndSwap(replacement, 0) || due.Load() != 0 {
		t.Fatal("completed current deadline was not consumed")
	}
}
