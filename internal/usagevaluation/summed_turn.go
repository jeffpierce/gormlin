package usagevaluation

import "github.com/jeffpierce/gormlin/internal/seam"

// summedTurn is the single-request evidence pricing bands a native turn by.
// A thread_cumulative observation (Codex) reports the thread's lifetime
// totals, and the attempt's counters are their difference over the turn: the
// sum of every model request the turn made. Its "last" counters are the
// turn's last single request. Any other scope is one request's own counters.
func summedTurn(o *seam.UsageObservation) *seam.PricingSummedTurn {
	if o == nil || o.Scope != "thread_cumulative" {
		return nil
	}
	turn := &seam.PricingSummedTurn{}
	if o.Last != nil {
		last := *o.Last
		turn.LastRequest = &last
	}
	return turn
}
