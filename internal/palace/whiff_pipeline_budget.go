package palace

// whiff_pipeline_budget.go — Gormlin-native. The automatic whiff's one account
// of itself.
//
// The whiff runs before a message is sent, so the person waits for it. It runs
// until its stores and its embedder are done with it: nothing the run owns puts
// a deadline on its embedding or its retrieval. An embedding request is bounded
// by exactly ONE deadline, the operator's memory_embedding_timeout, applied
// where the request is made (embedding_http.go); a caller that wraps a Palace
// embedding call in a deadline of its own cuts the memories out of the message,
// which is the failure this file exists to prevent. Only the caller's own
// cancellation — the operator pressing Stop, the turn being abandoned — ends a
// run early, and that is reported as cancelled.
//
// Waiting is not a fault: a stage that holds the message for longer than a few
// seconds is reported once, at INFO, naming the stage and how long it held. A
// cause that lost context marks the run degraded; its one unit event records
// the first cause and counts every occurrence, however many segments it touched.

import (
	"context"
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// whiffSlowStageNotice is when a stage's hold on the message is worth one INFO
// line. It is a logging threshold and never a deadline: nothing is cut at it.
const whiffSlowStageNotice = 3 * time.Second

// The stages whose wait is measured for that line, named as the run reports
// them.
const (
	whiffStageSegmentation = "segmentation_embed"
	whiffStageQueryEmbed   = "query_embed"
	whiffStageRecall       = "recall"
)

// whiffReport is one run's account of itself: what it returned, how long each
// stage held the message, and each cause that lost context.
type whiffReport struct {
	started     time.Time
	outcome     string
	retrieved   int // segments whose retrieval completed
	segmentedAt time.Duration
	preparedAt  time.Duration
	finalizeAt  time.Duration // when ranking, pull-ins, budget and pack began
	// reached marks which of the three offsets above were set. An offset of 0
	// is a real reading: Windows' monotonic clock steps in ~0.5 ms ticks, so a
	// fast run can reach a stage in the tick it started (whiff_unit.go).
	reached       whiffReached
	recallTime    time.Duration // summed over every segment's recall call
	changed       int           // candidates left out because their revision moved since recall
	queryVectors  int           // query vectors the run embedded or reused in its one batch
	views         string        // "held": one ViewSet served the run; "per_call": recall acquired its own
	generations   []string      // database:sequence/digest-prefix of each View the run held
	causes        map[string]*whiffCause
	order         []string
	owned         map[string]bool // lost causes whose WARN another owner logs (whiff_outage_owner.go)
	slowStage     string
	slowStageHeld time.Duration
}

// whiffReached is which stage offsets a run actually recorded.
type whiffReached struct{ segmented, prepared, finalized bool }

// mark records one stage offset as reached, at the time since the run began.
func (r *whiffReport) mark(offset *time.Duration, reached *bool) {
	*offset, *reached = time.Since(r.started), true
}

// observeStage keeps the longest hold any one stage took on the message, so the
// run can say where the person's wait went in a single line.
func (r *whiffReport) observeStage(stage string, held time.Duration) {
	if held >= whiffSlowStageNotice && held > r.slowStageHeld {
		r.slowStage, r.slowStageHeld = stage, held
	}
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

// whiffCancelled reports whether the caller stopped the run. Only the caller's
// own cancellation ends a whiff: the run holds no budget of its own, so there is
// no other stop to tell it apart from.
func whiffCancelled(ctx context.Context, observation *WhiffObservation, report *whiffReport) bool {
	if ctx.Err() == nil {
		return false
	}
	observation.Degraded = true
	if observation.DegradedCause == "" {
		observation.DegradedCause = "cancelled"
	}
	report.outcome = "cancelled"
	return true
}

func (r *whiffRun) stopped() bool {
	return whiffCancelled(r.ctx, r.observation, r.report)
}

// logWhiffDone writes the one INFO line that says how long a slow stage held
// the message, one WARN per cause that lost context, then the run's one INFO
// summary: elapsed time and what was returned.
func (p *WhiffPipeline) logWhiffDone(unit *diag.Unit, observation *WhiffObservation, report *whiffReport) {
	if report.slowStageHeld >= whiffSlowStageNotice {
		unit.Set("slow_stage", report.slowStage)
		unit.Set("slow_stage_ms", report.slowStageHeld.Milliseconds())
		unit.Set("slow_stage_notice_ms", whiffSlowStageNotice.Milliseconds())
	}
	recordWhiffReport(unit, observation, report)
}
