package message

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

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
// A cursor's view also fixes its format: a v1 view (ef0e2c986 and earlier) is
// rebuilt with that build's serializer, prompt and fitting. When no view
// matches, the held turn fails with each view's cause, never a generic wait.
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
	var causes []string
	for _, view := range views {
		plan, prepared, cause, err := requalifySummaryView(view, cursor, state, outer, projected, parent, keepTail, job)
		if err != nil {
			return contextplan.Plan{}, seam.DispatchRequest{}, err
		}
		if cause != "" {
			causes = append(causes, view+": "+cause)
			continue
		}
		if selected != nil && selected.Source != plan.Source {
			return contextplan.Plan{}, seam.DispatchRequest{}, unmatchedSummarySourceFailure(
				[]string{"saved summary source view is ambiguous beyond its saved pending chunk"})
		}
		selected, selectedPending = &plan, prepared
	}
	if selected == nil {
		return contextplan.Plan{}, seam.DispatchRequest{}, unmatchedSummarySourceFailure(causes)
	}
	return *selected, selectedPending, nil
}

const (
	retiredSummaryViewReason     = "retired_summary_source_view"
	unmatchedSummarySourceReason = "held_summary_source_unmatched"
)

// retiredSummaryViewFailure ends a held turn whose saved summary cursor indexes
// a source view this build no longer prepares (the retired retained-source
// envelope's exact-spans-v1 or opaque-literals-v1). Its saved offset and
// pending chunk cannot be mapped onto the plain source, and replaying from the
// start would repeat paid chunks, so the turn fails; the transcript is intact.
func retiredSummaryViewFailure(view string) seam.TypedError {
	return seam.TypedError{Code: seam.CodeContextSummaryFailed, Phase: seam.PhaseValidation,
		Retryability: seam.RetrySafeNow, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationOperatorAttention,
		Message: "This turn was held while compacting with a summary format this build no longer uses (" + view + "), so it was stopped " +
			"instead of resumed. Your transcript and message are retained; send the message again to continue.",
		UnderlyingCause: seam.UnderlyingCause{Source: "message.context", Type: retiredSummaryViewReason, Reason: retiredSummaryViewReason,
			Message: "saved summary cursor names retired source view " + view}}
}

// unmatchedSummarySourceFailure ends a held turn whose saved summary progress
// cannot be rebuilt exactly (source, frozen budget or pending request differ).
// Resuming anyway could replay or skip a paid chunk, and no wait can repair
// saved data, so the turn fails naming every view's cause. Completed summary
// requests stay billed; sending again starts a fresh compaction.
func unmatchedSummarySourceFailure(causes []string) seam.TypedError {
	cause := strings.Join(causes, "; ")
	if cause == "" {
		cause = "no summary source view to requalify"
	}
	return seam.TypedError{Code: seam.CodeContextSummaryFailed, Phase: seam.PhaseValidation,
		Retryability: seam.RetrySafeNow, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationOperatorAttention,
		Message: "This turn was held while compacting, and its saved summary progress no longer matches this conversation (" +
			truncateCause(cause, 300) + "), so it was stopped instead of resumed. Your transcript and message are retained; " +
			"send the message again to compact afresh (summary requests already made stay billed).",
		UnderlyingCause: seam.UnderlyingCause{Source: "message.context", Type: unmatchedSummarySourceReason,
			Reason: unmatchedSummarySourceReason, Message: cause}}
}

// logHeldSummaryCannotResume is the receipt of a held summary that settles
// as a typed failure instead of waiting. A retired view or unqualified budget
// is a known older format (INFO); saved progress that no longer matches, or a
// chunk that cannot be framed, is a broken resume (ERROR) with its cause.
func (a *Authority) logHeldSummaryCannotResume(job *dispatchJob, parkID seam.OpaqueID, err error) {
	var typed seam.TypedError
	errors.As(err, &typed)
	log := a.logWith(job.op.operationID, job.op.traceID)
	attrs := []any{"receipt", true, "park_id", parkID, "decision", "fail_held_turn", "cause", typed.UnderlyingCause.Reason,
		"cause_detail", typed.UnderlyingCause.Message, "effect", "the held turn fails with the typed error; the transcript is unchanged"}
	if isRetiredSummaryView(err) || isUnqualifiedSummaryBudget(err) {
		log.Info("message: held summary cannot resume", attrs...)
		return
	}
	log.Error("message: held summary cannot resume", attrs...)
}

// heldSummarySettles reports whether a resume error is one no wait repairs:
// every context_summary_failed (retired view, unqualified budget, unmatched
// source, a chunk that cannot be framed) and a raw framing or window-too-small
// error. With the grant unused, runPolicyRestore discards such a parked summary
// and the turn compacts again; with no summary left it settles typed. Anything
// else (a store read, policy runtime) is a dependency the loop may wait on.
func heldSummarySettles(err error) bool {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed.Code == seam.CodeContextSummaryFailed
	}
	return errors.Is(err, errContextSummaryFraming) || errors.Is(err, errContextSummaryNoSpace) || errors.Is(err, errContextWindowTooSmall)
}

func isRetiredSummaryView(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Reason == retiredSummaryViewReason
}

func isUnmatchedSummarySource(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Reason == unmatchedSummarySourceReason
}
