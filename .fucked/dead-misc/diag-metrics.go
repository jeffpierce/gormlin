// Package diag provides the process-local metrics used by Gormlin diagnostics.
package diag

import (
	"sync"
	"sync/atomic"
	"time"
)

// Registry is a small in-process metrics registry. Its zero value is ready for
// use. Metric keys are module and metric names only; callers must not put an
// operation ID in name. Passing an ID-shaped name is a caller bug, and the
// registry deliberately does not validate names.
type Registry struct {
	mu        sync.RWMutex
	counters  map[string]*Counter
	durations map[string]*Duration
}

// Counter is a monotonically increasing uint64 metric. Its zero value is
// ready for use.
type Counter struct {
	value atomic.Uint64
}

// Duration records the number, total whole milliseconds, and maximum whole
// milliseconds of observed non-negative durations. Its zero value is ready
// for use.
type Duration struct {
	count atomic.Uint64
	sumMs atomic.Uint64
	maxMs atomic.Uint64
}

// DurationStats is the JSON-serialisable representation of a Duration.
type DurationStats struct {
	Count uint64 `json:"count"`
	SumMs uint64 `json:"sum_ms"`
	MaxMs uint64 `json:"max_ms"`
}

// Snapshot is a point-in-time view of a Registry. The maps are always
// initialised, including for an empty registry, so they encode as JSON objects
// rather than null.
type Snapshot struct {
	Counters  map[string]uint64        `json:"counters"`
	Durations map[string]DurationStats `json:"durations"`
}

var defaultRegistry Registry

// Default returns the process-wide default registry.
func Default() *Registry {
	return &defaultRegistry
}

// Counter returns the counter identified by module and name, creating it when
// necessary. The key contains only module and name; per-operation labels are
// intentionally not supported.
func (r *Registry) Counter(module, name string) *Counter {
	key := metricKey(module, name)

	r.mu.RLock()
	counter := r.counters[key]
	r.mu.RUnlock()
	if counter != nil {
		return counter
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.counters == nil {
		r.counters = make(map[string]*Counter)
	}
	if counter = r.counters[key]; counter == nil {
		counter = new(Counter)
		r.counters[key] = counter
	}
	return counter
}

// Add increments the counter by n.
func (c *Counter) Add(n uint64) {
	c.value.Add(n)
}

// Load returns the counter's current value.
func (c *Counter) Load() uint64 {
	return c.value.Load()
}

// Duration returns the duration metric identified by module and name, creating
// it when necessary. The key contains only module and name; per-operation
// labels are intentionally not supported.
func (r *Registry) Duration(module, name string) *Duration {
	key := metricKey(module, name)

	r.mu.RLock()
	duration := r.durations[key]
	r.mu.RUnlock()
	if duration != nil {
		return duration
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.durations == nil {
		r.durations = make(map[string]*Duration)
	}
	if duration = r.durations[key]; duration == nil {
		duration = new(Duration)
		r.durations[key] = duration
	}
	return duration
}

// Observe records value in whole milliseconds. Negative durations are ignored;
// elapsed-time observations are expected to be non-negative.
func (d *Duration) Observe(value time.Duration) {
	if value < 0 {
		return
	}

	milliseconds := uint64(value / time.Millisecond)
	d.count.Add(1)
	d.sumMs.Add(milliseconds)
	for {
		maximum := d.maxMs.Load()
		if milliseconds <= maximum || d.maxMs.CompareAndSwap(maximum, milliseconds) {
			return
		}
	}
}

// Snapshot returns the registry's current values without stopping metric
// writers. Registry membership is protected by a short read lock, while
// metric values are loaded atomically; concurrent observations may therefore
// land on either side of this snapshot.
func (r *Registry) Snapshot() Snapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()

	snapshot := Snapshot{
		Counters:  make(map[string]uint64, len(r.counters)),
		Durations: make(map[string]DurationStats, len(r.durations)),
	}
	for key, counter := range r.counters {
		snapshot.Counters[key] = counter.Load()
	}
	for key, duration := range r.durations {
		snapshot.Durations[key] = DurationStats{
			Count: duration.count.Load(),
			SumMs: duration.sumMs.Load(),
			MaxMs: duration.maxMs.Load(),
		}
	}
	return snapshot
}

func metricKey(module, name string) string {
	return module + "." + name
}
