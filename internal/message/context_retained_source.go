package message

import "github.com/jeffpierce/gormlin/internal/contextplan"

// Counts and digests identify the projection without logging transcript bodies.
// Literal retention is a host observation, not a semantic-verification claim.
func (a *Authority) logRetainedContextSource(job *dispatchJob, plan contextplan.Plan, summary string) {
	bytes := 0
	for _, excerpt := range plan.RetainedSource {
		bytes += len(excerpt.Text)
	}
	a.log.Debug("message: exact historical context source retained", "module", "message",
		"operation_id", job.op.operationID, "source_digest", plan.SourceDigest,
		"retained_excerpts", len(plan.RetainedSource), "retained_source_bytes", bytes,
		"narrative_source_bytes", len(plan.Source), "sealed_summary_bytes", len(summary),
		"summary_source_view", plan.SourceView, "summary_source_view_digest", summaryPreparationDigest(plan.Source),
		"method", "host_exact_excerpts_with_generated_narrative")
}
