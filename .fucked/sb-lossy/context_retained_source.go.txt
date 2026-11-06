package message

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// sealContextSummary seals the narrative with its exact excerpts. The bound
// drops the oldest excerpts instead of failing; only a narrative too large to
// seal on its own fails, as an unusable summary.
func (a *Authority) sealContextSummary(job *dispatchJob, plan contextplan.Plan, narrative string) (string, error) {
	sealed, seal, err := contextplan.SealRetainedSummary(narrative, plan.RetainedSource, plan.RetainedDropped)
	if errors.Is(err, contextplan.ErrRetainedNarrativeTooLarge) {
		return "", fmt.Errorf("%w: %w", errContextSummaryUnusable, err)
	}
	if err != nil {
		return "", err
	}
	a.logRetainedContextSource(job, plan, narrative, sealed, seal)
	return sealed, nil
}

// Counts, ids and digests identify the projection without logging transcript
// bodies. Literal retention is a host observation, not a semantic-verification claim.
func (a *Authority) logRetainedContextSource(job *dispatchJob, plan contextplan.Plan, narrative, summary string, seal contextplan.RetainedSeal) {
	firstKept, lastKept := 0, 0
	if kept := plan.RetainedSource[seal.Dropped:]; len(kept) > 0 {
		firstKept, lastKept = kept[0].ID, kept[len(kept)-1].ID
	}
	a.log.Debug("message: exact historical context source retained", "module", "message",
		"operation_id", job.op.operationID, "source_digest", plan.SourceDigest,
		"retained_excerpts", seal.Kept, "retained_source_bytes", seal.KeptBytes,
		"first_kept_id", firstKept, "last_kept_id", lastKept,
		"source_placeholders", strings.Count(plan.Source, "⟦R"), "narrative_placeholders", strings.Count(narrative, "⟦R"),
		"dropped_excerpts", seal.Dropped, "chain_dropped_excerpts", seal.TotalDropped,
		"narrative_source_bytes", len(plan.Source), "sealed_summary_bytes", len(summary), "limit_bytes", seal.Limit,
		"summary_source_view", plan.SourceView, "summary_source_view_digest", summaryPreparationDigest(plan.Source),
		"method", "host_exact_spans_with_generated_narrative")
	if seal.Dropped == 0 {
		return
	}
	// By design, not an operator action: the oldest excerpts leave model
	// context only; the transcript keeps their text.
	a.log.Info("message: oldest exact context excerpts dropped at the envelope bound", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, seam.LogKeyTraceID, job.op.traceID, "conversation_id", job.cmd.ConversationID,
		"decision", "drop_oldest_retained_excerpts", "cause", "retained_envelope_bound",
		"dropped_excerpts", seal.Dropped, "dropped_bytes", seal.DroppedBytes, "limit_bytes", seal.Limit,
		"kept_excerpts", seal.Kept, "kept_bytes", seal.KeptBytes, "envelope_bytes", seal.EnvelopeBytes,
		"chain_dropped_excerpts", seal.TotalDropped, "source_digest", plan.SourceDigest)
}
