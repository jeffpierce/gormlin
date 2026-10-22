package providerhost

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
)

func (r *routeRecovery) recordRecoveryFailure(id string, row providerruntime.RouteUnavailable,
	cause, dependencyPath string, priorBlocked recoveryDependency, failure error) {
	if cause == "route_settings_invalid" {
		// Strict local validation cannot recover until this exact route target
		// changes. Keep the current observation without retrying identical bytes.
		r.invalid[id] = row.Generation
		delete(r.next, id)
		return
	}
	delay := r.backoff[id] * 2
	if delay < 250*time.Millisecond {
		delay = 250 * time.Millisecond
	}
	if delay > 10*time.Second {
		delay = 10 * time.Second
	}
	r.backoff[id] = delay
	r.next[id] = time.Now().Add(delay)
	if dependencyPath == "" {
		return
	}
	blocked := recoveryDependency{path: dependencyPath, generation: row.Generation,
		cause: cause, lastFailureAt: time.Now().UTC(), failureCount: 1, err: failure}
	if priorBlocked.path == dependencyPath && priorBlocked.generation == row.Generation {
		blocked.failureCount += priorBlocked.failureCount
		blocked.coalescedCount = priorBlocked.coalescedCount
	}
	r.blocked[id] = blocked
}
