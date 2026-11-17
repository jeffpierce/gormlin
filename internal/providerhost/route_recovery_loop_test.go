package providerhost

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// recoveryPasses counts the loop's own per-wake DEBUG line.
type recoveryPasses struct{ n atomic.Int64 }

func (c *recoveryPasses) Enabled(context.Context, slog.Level) bool { return true }
func (c *recoveryPasses) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "provider route recovery pass" {
		c.n.Add(1)
	}
	return nil
}
func (c *recoveryPasses) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *recoveryPasses) WithGroup(string) slog.Handler      { return c }

// publishUnavailable makes the runtime publish one route as unavailable, the
// way a failed activation does.
func publishUnavailable(t *testing.T, registry *providerruntime.Registry, revision uint64, routeID string) {
	t.Helper()
	candidate, err := registry.PrepareRoutes(revision, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := candidate.MarkUnavailable(providerruntime.RouteUnavailable{RouteInstanceID: seam.OpaqueID(routeID), AccountID: "account-1",
		RouteTypeID: "RT-OPENAI-COMPAT-HTTP", Generation: 1, Cause: "metadata_generation_unavailable"}); err != nil {
		t.Fatal(err)
	}
	commit := func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}
	if _, err := registry.Activate(context.Background(), revision-1, candidate, commit); err != nil {
		t.Fatal(err)
	}
}

// An idle host runs no pass; a route the runtime publishes unavailable is
// recovered at once; a failed recovery is retried at its backoff time with no
// other event.
func TestRouteRecoveryWakesOnlyOnChangeAndRetryTime(t *testing.T) {
	counter := &recoveryPasses{}
	registry := providerruntime.New(providerruntime.Options{Logger: slog.New(slog.DiscardHandler)})
	t.Cleanup(registry.Close)
	r := newRouteRecoveryState(context.Background(), &Resources{Runtime: registry}, nil, slog.New(counter))
	var mu sync.Mutex
	var attempts []time.Time
	r.attempt = func(context.Context, string, bool) error {
		mu.Lock()
		attempts = append(attempts, time.Now())
		mu.Unlock()
		return errors.New("still unavailable")
	}
	go r.loop()
	t.Cleanup(func() { _ = r.close(context.Background()) })
	attemptsAt := func() []time.Time {
		mu.Lock()
		defer mu.Unlock()
		return append([]time.Time(nil), attempts...)
	}

	time.Sleep(100 * time.Millisecond)
	idle := counter.n.Load()
	time.Sleep(400 * time.Millisecond)
	if got := counter.n.Load(); idle != 1 || got != idle {
		t.Fatalf("passes: %d at start, %d after 400 ms idle; want 1 and no more", idle, got)
	}

	published := time.Now()
	publishUnavailable(t, registry, 1, "route-1")
	waitUntilTrue(t, time.Second, func() bool { return len(attemptsAt()) >= 1 }, "the unavailable route was not recovered")
	first := attemptsAt()[0]
	if took := first.Sub(published); took > 150*time.Millisecond {
		t.Fatalf("recovery started %s after the route was published unavailable", took)
	}

	// The first failure backs off 250 ms; nothing else happens until then.
	waitUntilTrue(t, 2*time.Second, func() bool { return len(attemptsAt()) >= 2 }, "the backed-off route was not retried")
	if gap := attemptsAt()[1].Sub(first); gap < 200*time.Millisecond || gap > time.Second {
		t.Fatalf("retry came %s after the failure, want about 250 ms", gap)
	}
	t.Logf("recovery started %s after publication; retried %s later", first.Sub(published), attemptsAt()[1].Sub(first))
}

func waitUntilTrue(t *testing.T, within time.Duration, done func() bool, what string) {
	t.Helper()
	for deadline := time.Now().Add(within); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s within %s", what, within)
		}
	}
}
