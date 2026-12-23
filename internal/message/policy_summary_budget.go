package message

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const unqualifiedSummaryBudgetReason = "held_summary_budget_unqualified"

// summaryBudget reads only explicitly frozen units. Older cursors did not
// retain the provider bound or calibration, so their original pending request
// cannot be safely requalified by guessing either value.
func (cursor policySummaryCursor) summaryBudget() (contextSummaryBudget, error) {
	budget := contextSummaryBudget{Window: cursor.WindowTokens, ProviderWindow: cursor.ProviderWindowTokens,
		PreparationWindow: cursor.PreparationWindowTokens, KeepTail: cursor.KeepTailTokens,
		FinalFitLimit: cursor.FinalFitLimitTokens, Cuts: cursor.SummaryCuts, RequestLimit: cursor.SummaryRequestLimit,
		Scale: cursor.EstimateScale, RecoveryBound: cursor.RecoveryBound}
	if cursor.BudgetVersion != contextSummaryBudgetVersion || !budget.valid() || !cursor.reservesFitWindow() {
		return contextSummaryBudget{}, unqualifiedSummaryBudgetFailure()
	}
	return budget, nil
}

// reservesFitWindow is the one rule for a saved cursor's output reserves: both
// are positive and smaller than the window, in the same unit. The reserves are
// provider tokens. WindowTokens is the estimator's unit once a cursor has a
// budget version (a refused request shrinks it), so those compare with the
// provider window; older cursors saved only the one window.
func (cursor policySummaryCursor) reservesFitWindow() bool {
	window := cursor.WindowTokens
	if cursor.BudgetVersion != "" {
		window = cursor.ProviderWindowTokens
	}
	pending := cursor.pendingOutputTokens()
	return cursor.OutputTokens > 0 && cursor.OutputTokens < window && pending > 0 && pending < window
}

func unqualifiedSummaryBudgetFailure() seam.TypedError {
	return seam.TypedError{Code: seam.CodeContextSummaryFailed, Phase: seam.PhaseValidation,
		Retryability: seam.RetrySafeNow, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationOperatorAttention,
		Message:      "This held summary does not record the provider-window and estimator units needed to resume safely. The original transcript and completed summary attempts are retained; send the message again to continue.",
		UnderlyingCause: seam.UnderlyingCause{Source: "message.context", Type: unqualifiedSummaryBudgetReason,
			Reason: unqualifiedSummaryBudgetReason, Message: "the saved summary budget cannot be qualified"}}
}

func isUnqualifiedSummaryBudget(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Reason == unqualifiedSummaryBudgetReason
}
