package ollama

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// unitEvents records this package's events of the given kinds. The unit
// listener is process-wide, so tests that use it do not run in parallel.
func unitEvents(t *testing.T, kinds ...string) func() []diag.UnitEvent {
	t.Helper()
	var mu sync.Mutex
	var got []diag.UnitEvent
	diag.SetUnitListener(func(ev diag.UnitEvent) {
		for _, kind := range kinds {
			if ev.Kind == kind {
				mu.Lock()
				got = append(got, ev)
				mu.Unlock()
			}
		}
	})
	t.Cleanup(func() { diag.SetUnitListener(nil) })
	return func() []diag.UnitEvent {
		mu.Lock()
		defer mu.Unlock()
		return append([]diag.UnitEvent(nil), got...)
	}
}

// eventFields renders an event's fields as key -> fmt %v, for assertions.
func eventFields(ev diag.UnitEvent) map[string]string {
	out := make(map[string]string, len(ev.Fields))
	for _, f := range ev.Fields {
		out[f.Key] = fmt.Sprint(f.Value.Any())
	}
	return out
}

// recordInUnit runs record against a fresh unit and returns its one event.
func recordInUnit(t *testing.T, err error, record func(*diag.Unit)) diag.UnitEvent {
	t.Helper()
	events := unitEvents(t, "test.ollama")
	func() {
		_, u := diag.StartUnit(context.Background(), nil, diag.UnitSpec{Kind: "test.ollama", Module: "provider.ollama"})
		defer u.End(&err)
		record(u)
	}()
	got := events()
	if len(got) != 1 {
		t.Fatalf("events = %d, want 1", len(got))
	}
	return got[0]
}

// A physical-memory read failure keeps its own error for the event instead of
// collapsing it to a placeholder (context_memory.go used to flatten it).
func TestPhysicalMemoryErrorReachesThePreparationEvent(t *testing.T) {
	readErr := errors.New("sysctl hw.memsize: operation not permitted")
	estimate := estimateContextMemoryWindow(8192, 1000, kvCacheProfile{}, 0, readErr)
	if estimate.cause != "physical_memory_unavailable" || !errors.Is(estimate.memoryErr, readErr) {
		t.Fatalf("estimate = %q, %v", estimate.cause, estimate.memoryErr)
	}
	ev := recordInUnit(t, nil, func(u *diag.Unit) { contextWindowPlan{memoryErr: estimate.memoryErr}.note(u) })
	if got := eventFields(ev)["window.physical_memory_error"]; got != readErr.Error() {
		t.Fatalf("window.physical_memory_error = %q", got)
	}
}
