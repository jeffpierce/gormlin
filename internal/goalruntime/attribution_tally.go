package goalruntime

import "sync"

// AttributionRecoveryCounts is what one ReconcileUsageAttribution run found:
// the last full pass's view of each linked child, and every attempt newly
// attributed across all passes of the run.
type AttributionRecoveryCounts struct {
	Candidates        int `json:"candidates"`
	NewlyAttributed   int `json:"newly_attributed"`
	AlreadyAttributed int `json:"already_attributed"`
	NoUsageAttempts   int `json:"no_usage_attempts"`
	Incomplete        int `json:"incomplete"`
	Conflict          int `json:"conflict"`
}

type attributionTally struct {
	mu    sync.Mutex
	pass  AttributionRecoveryCounts
	newly int
}

func (t *attributionTally) reset() {
	t.mu.Lock()
	t.pass, t.newly = AttributionRecoveryCounts{}, 0
	t.mu.Unlock()
}

func (t *attributionTally) startPass() {
	t.mu.Lock()
	t.pass = AttributionRecoveryCounts{}
	t.mu.Unlock()
}

func (t *attributionTally) add(f func(*AttributionRecoveryCounts)) {
	t.mu.Lock()
	f(&t.pass)
	t.mu.Unlock()
}

func (t *attributionTally) attributed(changed bool) {
	t.mu.Lock()
	if changed {
		t.newly++
	} else {
		t.pass.AlreadyAttributed++
	}
	t.mu.Unlock()
}

func (t *attributionTally) counts() AttributionRecoveryCounts {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.pass
	c.NewlyAttributed = t.newly
	return c
}

// LastAttributionRecovery reports the counts of the most recent
// ReconcileUsageAttribution run.
func (r *Runtime) LastAttributionRecovery() AttributionRecoveryCounts { return r.tally.counts() }
