package palace

// whiff_pipeline_budget.go — Gormlin-native. The automatic whiff's time budget
// and the one account each run gives of itself.
//
// The whiff runs before a message is sent, so the person waits for it. It has
// one budget for the whole run, never one per segment: when the budget ends
// the run starts no further retrieval, evaluates and packs what it has already
// gathered, and says so on its INFO unit event. Ending on the budget is not a
// failure and does not mark the run degraded. A cause that lost context does
// mark it, and is counted on the run's one unit event with how often it
// occurred, however many candidates or segments it touched.

import (
	"context"
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// WhiffBudget bounds one automatic whiff from the prompt arriving to the
// payload returned. A run whose stores and embedder are healthy needs two
// embedding requests (the prompt's blocks, then every segment's query in one
// batch), each bracketed by model-digest reads that the provider read route
// paces at one per quarter second per origin and shares with memories being
// indexed, one view acquisition, and an in-memory recall per segment: about a
// second when idle, two when writes are being indexed. Three seconds holds
// that with room, and caps what a stalled embedder or a write holding the
// Store can cost the person to a few seconds.
const WhiffBudget = 3 * time.Second

func (p *WhiffPipeline) budget() time.Duration {
	if p.Budget > 0 {
		return p.Budget
	}
	return WhiffBudget
}

// whiffReport is one run's account of itself: what it returned, how long it
// took against its budget, and each cause that lost context.
type whiffReport struct {
	started       time.Time
	budget        time.Duration
	outcome       string
	budgetReached bool
	retrieved     int // segments whose retrieval completed
	segmentedAt   time.Duration
	preparedAt    time.Duration
	changed       int      // candidates left out because their revision moved since recall
	queryVectors  int      // query vectors the run embedded or reused in its one batch
	views         string   // "held": one ViewSet served the run; "per_call": recall acquired its own
	generations   []string // database:sequence/digest-prefix of each View the run held
	causes        map[string]*whiffCause
	order         []string
}

// whiffCause counts one cause across a run: how often it occurred, in how
// many distinct segments, and in which databases.
type whiffCause struct {
	occurrences int
	segments    map[int]struct{}
	databases   []string
}

func (r *whiffReport) fail(cause, database string, segment int) {
	if r.causes == nil {
		r.causes = map[string]*whiffCause{}
	}
	entry := r.causes[cause]
	if entry == nil {
		entry = &whiffCause{segments: map[int]struct{}{}}
		r.causes[cause] = entry
		r.order = append(r.order, cause)
	}
	entry.occurrences++
	if segment >= 0 {
		entry.segments[segment] = struct{}{}
	}
	if database != "" && !slices.Contains(entry.databases, database) {
		entry.databases = append(entry.databases, database)
	}
}

// whiffStopped reports whether the run must start no further work. A caller
// that cancelled marks the run degraded, as it always has; a budget that ended
// marks only the report.
func whiffStopped(parent, budget context.Context, observation *WhiffObservation, report *whiffReport) bool {
	if parent.Err() != nil {
		observation.Degraded = true
		if observation.DegradedCause == "" {
			observation.DegradedCause = "cancelled"
		}
		report.outcome = "cancelled"
		return true
	}
	if budget.Err() != nil {
		report.budgetReached, report.outcome = true, "budget_reached"
		return true
	}
	return false
}

func (r *whiffRun) stopped() bool {
	return whiffStopped(r.parent, r.ctx, r.observation, r.report)
}

// logWhiffDone records the run's one account on its unit when Run returns:
// what was returned and each cause that lost context (whiff_unit.go), and the
// elapsed time against the budget.
func (p *WhiffPipeline) logWhiffDone(unit *diag.Unit, observation *WhiffObservation, report *whiffReport) {
	recordWhiffReport(unit, observation, report)
	unit.Set("budget_ms", report.budget.Milliseconds())
	unit.Set("budget_reached", report.budgetReached)
}
