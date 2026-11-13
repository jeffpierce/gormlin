package modeldiscovery

import (
	"testing"
	"time"
)

// A failed route listing must leave its cause in the retained log: the first
// failure warns, a route that stays down warns again after routeFailureRewarn,
// a new cause warns at once, and the success that follows is a receipt.
func TestDecideRouteFinishKeepsFailureCause(t *testing.T) {
	var m memory
	route := RouteCoordinate{AccountID: "account", RouteInstanceID: "relay", RouteTypeID: "type",
		RouteGeneration: 51, CredentialReference: "credential"}
	at := time.Date(2026, 11, 13, 4, 0, 0, 0, time.UTC)
	finish := func(outcome Outcome, cause string, after time.Duration) routeFinishDecision {
		return m.decideRouteFinish(RouteObservation{Route: route, Outcome: outcome, Cause: cause,
			CredentialGeneration: 1}, at.Add(after))
	}
	steps := []struct {
		outcome  Outcome
		cause    string
		after    time.Duration
		decision string
		warn     bool
		receipt  bool
		repeats  int
	}{
		{Unavailable, "provider_unreachable", 0, "listing_failed", true, false, 0},
		{Unavailable, "provider_unreachable", time.Minute, "listing_failure_repeated", false, false, 1},
		{Unavailable, "provider_unreachable", 16 * time.Minute, "listing_failure_persists", true, false, 2},
		{Unavailable, "provider_unreachable", 17 * time.Minute, "listing_failure_repeated", false, false, 1},
		{Failed, "provider_http_502", 18 * time.Minute, "listing_failed", true, false, 0},
		{Success, "inventory_observed", 19 * time.Minute, "listing_recovered", false, true, 0},
		{Success, "inventory_observed", 20 * time.Minute, "listing_observed", false, false, 0},
	}
	for i, step := range steps {
		got := finish(step.outcome, step.cause, step.after)
		if got.decision != step.decision || got.warn != step.warn || got.receipt != step.receipt || got.repeats != step.repeats {
			t.Fatalf("step %d: got decision=%s warn=%v receipt=%v repeats=%d, want %s %v %v %d",
				i, got.decision, got.warn, got.receipt, got.repeats, step.decision, step.warn, step.receipt, step.repeats)
		}
	}
}
