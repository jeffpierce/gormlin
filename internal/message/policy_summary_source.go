package message

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func summaryPreparationDigest(source string) string {
	digest := sha256.Sum256([]byte(source))
	return hex.EncodeToString(digest[:])
}

// Older cursors did not name their source projection. Requalify their exact
// saved pending data before selecting one; never replay a completed chunk or
// silently change the remaining source when different views share a prefix.
func requalifyPolicySummarySource(cursor policySummaryCursor, state policyCheckpointState,
	outer, projected seam.DispatchRequest, parent *seam.ContextCheckpoint, keepTail int64,
	job *dispatchJob) (contextplan.Plan, seam.DispatchRequest, error) {
	views := []string{cursor.SourceView}
	if cursor.SourceView == "" {
		views = []string{contextplan.SourceViewOpaque, contextplan.SourceViewCanonical, contextplan.SourceViewHistorical}
	}
	var selected *contextplan.Plan
	var selectedPending seam.DispatchRequest
	for _, view := range views {
		plan, err := contextplan.Prepare(outer, parent, keepTail, view)
		if err != nil || validatePolicySummaryPlan(cursor, plan, projected, job) != nil {
			continue
		}
		pendingBase := projected
		pendingBase.ContextSummaryRetry = cursor.RetryPending
		pending, consumed, _, err := nextContextSummaryChunk(pendingBase, cursor.RollingSummary,
			plan.Source[cursor.SourceOffset:], cursor.WindowTokens, cursor.pendingOutputTokens())
		if err != nil || consumed != cursor.PendingSourceBytes || !validSummaryChunkBounds(plan.Source, cursor.SourceOffset, consumed) {
			continue
		}
		prepared, err := contextplan.Project(pending, nil)
		if err != nil || !policyJSONEqual(capturePolicyRequest(pending), state.Canonical) ||
			!policyJSONEqual(capturePolicyRequest(prepared), state.Pending) || !matchesSummaryPendingDigest(cursor, pending) {
			continue
		}
		if selected != nil && selected.Source != plan.Source {
			return contextplan.Plan{}, seam.DispatchRequest{}, errors.New("message: retained summary source view is ambiguous beyond its saved pending chunk")
		}
		selected, selectedPending = &plan, prepared
	}
	if selected == nil {
		return contextplan.Plan{}, seam.DispatchRequest{}, errors.New("message: no qualified summary source view matches the saved pending data and remaining-source boundary")
	}
	return *selected, selectedPending, nil
}
