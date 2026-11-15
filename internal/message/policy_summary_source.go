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
	if cursor.SourceView != "" && !contextplan.ValidSourceView(cursor.SourceView) {
		return contextplan.Plan{}, seam.DispatchRequest{}, retiredSummaryViewFailure(cursor.SourceView)
	}
	views := []string{cursor.SourceView}
	if cursor.SourceView == "" {
		views = []string{contextplan.SourceViewCanonical, contextplan.SourceViewHistorical}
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
		var pending seam.DispatchRequest
		var consumed int
		if cursor.BudgetVersion == "" {
			// Reconstruct legacy bytes with their original fitting rule only for
			// identity checking; missing units never authorize dispatch.
			pending, consumed, _, err = nextContextSummaryChunk(pendingBase, cursor.RollingSummary,
				plan.Source[cursor.SourceOffset:], cursor.WindowTokens, cursor.pendingOutputTokens())
		} else {
			budget, budgetErr := cursor.summaryBudget()
			if budgetErr != nil {
				return contextplan.Plan{}, seam.DispatchRequest{}, budgetErr
			}
			pending, consumed, _, err = nextContextSummaryChunkWithin(pendingBase, cursor.RollingSummary,
				plan.Source[cursor.SourceOffset:], budget.inputLimit(cursor.pendingOutputTokens()), cursor.pendingOutputTokens())
		}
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

const retiredSummaryViewReason = "retired_summary_source_view"

// retiredSummaryViewFailure ends a held turn whose saved summary cursor indexes
// a source view this build no longer prepares (the retired retained-source
// envelope's exact-spans-v1 or opaque-literals-v1). Its saved offset and
// pending chunk cannot be mapped onto the plain source, and replaying from the
// start would repeat paid chunks, so the turn fails; the transcript is intact.
func retiredSummaryViewFailure(view string) seam.TypedError {
	return seam.TypedError{Code: seam.CodeContextSummaryFailed, Phase: seam.PhaseValidation,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry,
		Presentation: seam.PresentationOperatorAttention,
		Message: "This turn was held while compacting with a summary format this build no longer uses (" + view + "), so it was stopped " +
			"instead of resumed. Your transcript and message are retained; send the message again to continue.",
		UnderlyingCause: seam.UnderlyingCause{Source: "message.context", Type: retiredSummaryViewReason, Reason: retiredSummaryViewReason,
			Message: "saved summary cursor names retired source view " + view}}
}

func isRetiredSummaryView(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Reason == retiredSummaryViewReason
}
