package palace

// whiff_unit.go — Gormlin-native. What one automatic whiff's unit event
// carries (kind palace.whiff, started and ended by WhiffPipeline.Run).
//
// The whiff is one unit with its own unit_id. Segmentation, the run's query
// embedding and every segment's recall run under its ctx, so each recall's own
// palace.recall event names this whiff as parent_unit_id. The event replaces
// the "whiff done" INFO line, the one WARN per cause that lost context, the
// per-candidate whiff_admission lines and the per-segment whiff_retrieval
// lines: the run's account is fields, its admissions and lost context are
// counts.
//
// A whiff is a read. Its effect is observed once anything was retrieved, none
// otherwise. A run that lost context (its embedder down, a recall refused, a
// View or the claims unavailable) is the one thing an operator acts on: the
// event is then marked operator-actionable, which writes it at WARN, and its
// cause names the first cause that lost context. Every other end is INFO. A
// run that lost context only to an embedder outage is INFO too: that outage's
// one WARN is the recall query-embedding episode's (whiff_outage_owner.go).

import (
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// whiffLostContextEffect is the effect of any cause that lost context.
const whiffLostContextEffect = "what this cause touched is missing from this message's context"

// recordWhiffReport records the run's account on its unit and settles the
// unit's outcome, effect and cause.
func recordWhiffReport(unit *diag.Unit, observation *WhiffObservation, report *whiffReport) {
	if unit == nil || observation == nil || report == nil {
		return
	}
	unit.SetOutcome(whiffUnitOutcome(report.outcome))
	unit.Set("whiff_outcome", report.outcome)
	effect := seam.EffectNone
	if report.retrieved > 0 || observation.Considered > 0 {
		effect = seam.EffectObserved
	}
	unit.SetEffect(effect)

	recordWhiffStages(unit, report)
	unit.Set("segments", observation.PromptSegments)
	unit.Set("segments_retrieved", report.retrieved)
	unit.Set("considered", observation.Considered)
	unit.Set("hits", len(observation.Payload.Hits))
	unit.Set("truncated", observation.Payload.TruncatedCount)
	unit.Set("candidates_changed", report.changed)
	unit.Set("query_vectors", report.queryVectors)
	unit.Set("views", report.views)
	unit.Set("generations", strings.Join(report.generations, ","))
	unit.Set("degraded", observation.Degraded)
	if observation.DegradedCause != "" {
		unit.Set("degraded_cause", observation.DegradedCause)
	}
	recordWhiffLostContext(unit, report, observation.Degraded)
}

// whiffUnitOutcome maps the run's own outcome onto the unit vocabulary. This
// run adds no deadline of its own; caller cancellation is recorded directly.
func whiffUnitOutcome(outcome string) seam.UnitOutcome {
	switch outcome {
	case "ineligible", "no_query":
		return seam.UnitOutcomeNoop
	case "cancelled":
		return seam.UnitOutcomeCancelled
	}
	return seam.UnitOutcomeCompleted
}

// recordWhiffStages turns the report's offsets into stage timings:
// segmentation (from the prompt arriving), prepare (views and query vectors)
// and retrieve (every segment's recall, the candidate gates and the pack),
// with retrieve's two named parts: recall (the recall calls) and finalize
// (rank, pull-ins, budget and pack).
func recordWhiffStages(unit *diag.Unit, report *whiffReport) {
	for _, stage := range whiffStageTimes(report, time.Since(report.started)) {
		unit.AddStage(stage.name, stage.d)
	}
}

type whiffStageTime struct {
	name string
	d    time.Duration
}

// A stage is listed when the run reached it, never by whether its offset is
// nonzero: on Windows a fast run reads 0 for every offset inside one ~0.5 ms
// clock tick, and the unit then carried no stage_ms at all (flaky
// TestWhiffRecallsAreChildrenOfTheWhiffUnit, w2miss).
func whiffStageTimes(report *whiffReport, elapsed time.Duration) []whiffStageTime {
	var out []whiffStageTime
	if report.reached.segmented {
		out = append(out, whiffStageTime{"segmentation", report.segmentedAt})
	}
	if report.reached.prepared {
		out = append(out, whiffStageTime{"prepare", report.preparedAt - report.segmentedAt},
			whiffStageTime{"retrieve", elapsed - report.preparedAt}, whiffStageTime{"recall", report.recallTime})
	}
	if report.reached.finalized {
		out = append(out, whiffStageTime{"finalize", elapsed - report.finalizeAt})
	}
	return out
}

// whiffStageMillis is the same timings for the caller's receipt.
func whiffStageMillis(report *whiffReport) map[string]int64 {
	out := map[string]int64{"total": time.Since(report.started).Milliseconds()}
	for _, stage := range whiffStageTimes(report, time.Since(report.started)) {
		out[stage.name] = stage.d.Milliseconds()
	}
	return out
}

// recordWhiffLostContext counts each cause that lost context and names them
// all, with how many segments and which databases each touched. Only a run
// degraded as a whole is operator-actionable here: one database's trouble
// while the others read is logged by the caller under the streak rule
// (palacecontext whiff_database_streak.go), not as a WARN on every turn.
func recordWhiffLostContext(unit *diag.Unit, report *whiffReport, degraded bool) {
	if len(report.order) == 0 {
		return
	}
	parts := make([]string, 0, len(report.order))
	for _, cause := range report.order {
		entry := report.causes[cause]
		unit.Count("lost."+cause, int64(entry.occurrences))
		part := fmt.Sprintf("%s:%d/%d", cause, entry.occurrences, len(entry.segments))
		if len(entry.databases) > 0 {
			part += "@" + strings.Join(entry.databases, "+")
		}
		parts = append(parts, part)
	}
	unit.Set("lost_context", strings.Join(parts, ","))
	unit.Set("lost_context_effect", whiffLostContextEffect)
	unit.SetCause(seam.Cause{Source: "internal/palace", Type: report.order[0], Detail: whiffLostContextEffect})
	if report.lostOnlyToOwnedOutage() {
		// The embedder outage's one WARN is the recall episode's, not one per turn.
		unit.Set("outage_warn_owner", whiffOutageOwner)
		return
	}
	if degraded {
		unit.MarkOperatorActionable()
	}
}
