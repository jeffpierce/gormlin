package message

import (
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type contextSourcePlan struct {
	plan               contextplan.Plan
	initialSourceBytes int
	fallbackAttempted  bool
	automaticRequired  bool
}

// prepareContextSourcePlan retries only the empty automatic tail plan. Both
// planner calls receive the same detached request and checkpoint.
func prepareContextSourcePlan(req seam.DispatchRequest, checkpoint *seam.ContextCheckpoint,
	keepTail int64, automaticRequired bool) (contextSourcePlan, error) {
	first, err := contextplan.Prepare(req, checkpoint, keepTail)
	selected := contextSourcePlan{plan: first, initialSourceBytes: len(first.Source), automaticRequired: automaticRequired}
	if err != nil || strings.TrimSpace(first.Source) != "" || !automaticRequired || keepTail <= 0 {
		return selected, err
	}
	selected.fallbackAttempted = true
	selected.plan, err = contextplan.Prepare(req, checkpoint, 0)
	return selected, err
}

func (a *Authority) logContextSummaryPlan(job *dispatchJob, target seam.ContextCheckpointTarget,
	measurement seam.ContextWindowMeasurement, budget contextbudget.Budget, bodyTokens, toolTokens, initialTail int64,
	selection contextSourcePlan, plan contextplan.Plan, planErr error) {
	disposition := "summary_ready"
	if planErr != nil {
		disposition = "planning_error"
	} else if strings.TrimSpace(plan.Source) == "" {
		disposition = "no_eligible_source"
	}
	var input any
	if measurement.InputTokens != nil {
		input = *measurement.InputTokens
	}
	observedAt := ""
	if measurement.ObservedAt != nil && !measurement.ObservedAt.IsZero() {
		observedAt = measurement.ObservedAt.UTC().Format(time.RFC3339Nano)
	}
	a.log.Info("message: context summary planning completed", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, seam.LogKeyTraceID, job.op.traceID,
		"conversation_id", target.ConversationID, "config_revision", job.op.configRevision.String(),
		"accepted_head_id", target.HeadID, "accepted_generation", target.Generation, "working_revision", target.WorkingRevision,
		"usage_attempt_id", measurement.AttemptID, "usage_observed_at", observedAt,
		"usage_input_tokens", input, "usable_tokens", budget.UsableTokens,
		"estimated_body_tokens", bodyTokens, "estimated_tool_tokens", toolTokens,
		"automatic_summary_required", selection.automaticRequired,
		"initial_tail_tokens", initialTail, "initial_source_bytes", selection.initialSourceBytes,
		"fallback_attempted", selection.fallbackAttempted, "source_bytes", len(plan.Source),
		"covered_generation", plan.CoveredGeneration, "covered_working_sequence", plan.CoveredWorkingSequence,
		"disposition", disposition)
}
