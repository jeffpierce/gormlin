package providerhost

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// recoveryGap is the least time between two passes that wakes started. A
// recovery that succeeds reports both the runtime's new route set and its own
// end; the two are read in one pass. A route the runtime keeps listing
// unavailable after an attempt reported success is not retried faster than this.
const recoveryGap = 250 * time.Millisecond

// recoveryDependencyRecheck is how long a route blocked on its saved
// executable waits before the executable is looked for again. A route edit or
// a request that uses the route looks at once.
const recoveryDependencyRecheck = 10 * time.Second

// loop recovers unavailable routes in the background. It makes one pass at
// start, then one when the runtime publishes its unavailable routes, when a
// recovery attempt ends, or when the earliest backing-off route's retry time
// arrives. With every route available it holds no timer.
func (r *routeRecovery) loop() {
	defer close(r.done)
	statewatch.Relay(r.ctx.Done(), r.resources.Runtime.RouteChanges(), r.wake)
	r.log.Info("provider route recovery watch started", "module", "providerhost", "receipt", true,
		"wakes_on", "the runtime publishing its unavailable routes (a route failing, recovering or changing generation), a recovery attempt ending, the earliest retry time of a backing-off route")
	statewatch.Loop{Wake: r.wake.C(), Gap: recoveryGap, Pass: r.pass}.Run(r.ctx)
}

// pass starts recovery of each unavailable route whose retry time has come and
// returns the earliest retry time still ahead, or the zero time when no route
// is backing off. A route whose attempt is running is skipped: its end wakes
// the loop.
func (r *routeRecovery) pass(now time.Time) time.Time {
	rows := r.resources.Runtime.Diagnostics().Unavailable
	var earliest time.Time
	later := func(at time.Time) {
		if earliest.IsZero() || at.Before(earliest) {
			earliest = at
		}
	}
	started := 0
	for _, row := range rows {
		id := string(row.RouteInstanceID)
		r.mu.Lock()
		if row.Cause == "route_settings_invalid" {
			r.invalid[id] = row.Generation
			r.mu.Unlock()
			continue
		}
		invalidGeneration, invalid := r.invalid[id]
		if invalid && invalidGeneration != row.Generation {
			delete(r.invalid, id)
			delete(r.next, id)
			delete(r.backoff, id)
			invalid = false
		}
		if invalid {
			r.mu.Unlock()
			continue
		}
		r.releaseChangedStreak(id, row)
		next := r.next[id]
		blocked := r.blocked[id]
		_, running := r.running[id]
		r.mu.Unlock()
		if running {
			continue
		}
		if now.Before(next) {
			later(next)
			continue
		}
		if blocked.path != "" && blocked.generation == row.Generation && !r.recoveryDependencyReady(row, blocked.path) {
			retry := now.Add(recoveryDependencyRecheck)
			r.mu.Lock()
			r.next[id] = retry
			r.mu.Unlock()
			later(retry)
			continue
		}
		r.start(row)
		started++
	}
	r.log.Debug("provider route recovery pass", "module", "providerhost", "unavailable", len(rows),
		"started", started, "next_retry_at", earliest)
	return earliest
}
