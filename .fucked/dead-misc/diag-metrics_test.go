package diag

import (
	"encoding/json"
	"sync"
	"testing"
	"time"
)

func TestCounterConcurrentAdd(t *testing.T) {
	const (
		workers        = 8
		incrementsEach = 1_000
	)

	registry := new(Registry)
	counter := registry.Counter("bridge", "requests")
	var group sync.WaitGroup
	group.Add(workers)
	for range workers {
		go func() {
			defer group.Done()
			for range incrementsEach {
				counter.Add(1)
			}
		}()
	}
	group.Wait()

	want := uint64(workers * incrementsEach)
	if got := counter.Load(); got != want {
		t.Fatalf("counter.Load() = %d, want %d", got, want)
	}
	if got := registry.Snapshot().Counters["bridge.requests"]; got != want {
		t.Fatalf("snapshot counter = %d, want %d", got, want)
	}
}

func TestDurationConcurrentObserve(t *testing.T) {
	const (
		workers          = 8
		observationsEach = 250
	)

	registry := new(Registry)
	duration := registry.Duration("bridge", "latency")
	var group sync.WaitGroup
	var wantSum uint64
	for worker := range workers {
		milliseconds := uint64(worker + 1)
		wantSum += milliseconds * observationsEach
		group.Add(1)
		go func(milliseconds uint64) {
			defer group.Done()
			for range observationsEach {
				duration.Observe(time.Duration(milliseconds) * time.Millisecond)
			}
		}(milliseconds)
	}
	group.Wait()

	got := registry.Snapshot().Durations["bridge.latency"]
	wantCount := uint64(workers * observationsEach)
	if got.Count != wantCount {
		t.Fatalf("duration count = %d, want %d", got.Count, wantCount)
	}
	if got.SumMs != wantSum {
		t.Fatalf("duration sum_ms = %d, want %d", got.SumMs, wantSum)
	}
	if got.MaxMs != workers {
		t.Fatalf("duration max_ms = %d, want %d", got.MaxMs, workers)
	}
}

func TestSnapshotJSON(t *testing.T) {
	registry := new(Registry)
	registry.Counter("diag", "events").Add(3)
	registry.Duration("diag", "latency").Observe(12 * time.Millisecond)

	encoded, err := json.Marshal(registry.Snapshot())
	if err != nil {
		t.Fatalf("json.Marshal(snapshot): %v", err)
	}

	var decoded Snapshot
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(snapshot): %v; JSON=%s", err, encoded)
	}
	if got := decoded.Counters["diag.events"]; got != 3 {
		t.Fatalf("decoded counter = %d, want 3; JSON=%s", got, encoded)
	}
	if got := decoded.Durations["diag.latency"]; got != (DurationStats{Count: 1, SumMs: 12, MaxMs: 12}) {
		t.Fatalf("decoded duration = %+v, want count=1 sum_ms=12 max_ms=12; JSON=%s", got, encoded)
	}
}

func TestDurationStats(t *testing.T) {
	tests := []struct {
		name         string
		observations []time.Duration
		want         DurationStats
	}{
		{
			name:         "whole milliseconds",
			observations: []time.Duration{2 * time.Millisecond, 7 * time.Millisecond, 4 * time.Millisecond},
			want:         DurationStats{Count: 3, SumMs: 13, MaxMs: 7},
		},
		{
			name:         "sub-millisecond values truncate",
			observations: []time.Duration{500 * time.Microsecond, 1500 * time.Microsecond},
			want:         DurationStats{Count: 2, SumMs: 1, MaxMs: 1},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			registry := new(Registry)
			duration := registry.Duration("diag", "latency")
			for _, observation := range test.observations {
				duration.Observe(observation)
			}
			if got := registry.Snapshot().Durations["diag.latency"]; got != test.want {
				t.Fatalf("duration = %+v, want %+v", got, test.want)
			}
		})
	}
}
