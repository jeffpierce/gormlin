package message

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// requalifySummaryView rebuilds one view's source and the saved pending chunk
// and compares them with what the cursor froze. A mismatch is returned as a
// cause naming the first difference; err is only a cursor that can never
// resume (its frozen budget is unqualified).
func requalifySummaryView(view string, cursor policySummaryCursor, state policyCheckpointState,
	outer, projected seam.DispatchRequest, parent *seam.ContextCheckpoint, keepTail int64,
	job *dispatchJob) (contextplan.Plan, seam.DispatchRequest, string, error) {
	plan, err := contextplan.Prepare(outer, parent, keepTail, view)
	if err != nil {
		return plan, seam.DispatchRequest{}, "prepare source: " + err.Error(), nil
	}
	if cause := validatePolicySummaryPlan(cursor, plan, projected, job); cause != "" {
		return plan, seam.DispatchRequest{}, cause, nil
	}
	compact, known := cursor.pendingInstruction()
	switch {
	case !known:
		return plan, seam.DispatchRequest{}, fmt.Sprintf("unknown pending instruction version %q", cursor.PendingInstructionVersion), nil
	case compact && !cursor.RetryPending:
		return plan, seam.DispatchRequest{}, "compact pending instruction on a chunk that is not a retry", nil
	case compact && contextplan.LegacySourceView(view):
		return plan, seam.DispatchRequest{}, "compact pending instruction on a legacy source view, which never retries compact", nil
	}
	pendingBase := projected
	pendingBase.ContextSummaryRetry = cursor.RetryPending
	var pending seam.DispatchRequest
	var consumed int
	if view == contextplan.SourceViewAttributed {
		budget, budgetErr := cursor.summaryBudget()
		if budgetErr != nil {
			return plan, seam.DispatchRequest{}, "", budgetErr
		}
		pending, consumed, err = rebuildAttributedPending(pendingBase, cursor, plan.Source, budget, compact)
	} else if cursor.BudgetVersion == "" {
		// Reconstruct legacy bytes with their original fitting rule only for
		// identity checking; missing units never authorize dispatch.
		pending, consumed, _, err = nextContextSummaryChunk(pendingBase, view, cursor.RollingSummary,
			plan.Source[cursor.SourceOffset:], cursor.WindowTokens, cursor.pendingOutputTokens())
	} else {
		budget, budgetErr := cursor.summaryBudget()
		if budgetErr != nil {
			return plan, seam.DispatchRequest{}, "", budgetErr
		}
		pending, consumed, _, err = nextContextSummaryChunkWithin(pendingBase, view, cursor.RollingSummary,
			plan.Source[cursor.SourceOffset:], budget.inputLimit(cursor.pendingOutputTokens()), cursor.pendingOutputTokens())
	}
	switch {
	case err != nil:
		return plan, seam.DispatchRequest{}, "fit pending chunk: " + err.Error(), nil
	case consumed != cursor.PendingSourceBytes:
		return plan, seam.DispatchRequest{}, fmt.Sprintf("pending chunk refits to %d bytes, saved %d", consumed, cursor.PendingSourceBytes), nil
	case !validSummaryChunkBounds(plan.Source, cursor.SourceOffset, consumed):
		return plan, seam.DispatchRequest{}, "pending chunk bounds are not on rune boundaries inside the source", nil
	}
	prepared, err := contextplan.Project(pending, nil)
	switch {
	case err != nil:
		return plan, seam.DispatchRequest{}, "project pending request: " + err.Error(), nil
	case !policyJSONEqual(capturePolicyRequest(pending), state.Canonical):
		return plan, seam.DispatchRequest{}, "canonical pending request differs", nil
	case !policyJSONEqual(capturePolicyRequest(prepared), state.Pending):
		return plan, seam.DispatchRequest{}, "prepared pending request differs", nil
	case !cursor.pendingRequestMatches(pending):
		return plan, seam.DispatchRequest{}, pendingDigestCause(cursor, pending), nil
	}
	return plan, prepared, "", nil
}

// pendingDigestCause names why a rebuilt pending request failed the cursor's
// digest: a digest version this build does not know, or a real mismatch. A new
// (pending-v2) cursor binds the instruction text, so a stripped compact marker
// or any other instruction change lands here; legacy cursors do not.
func pendingDigestCause(cursor policySummaryCursor, pending seam.DispatchRequest) string {
	if _, err := PendingRequestDigest(cursor.PendingDigestVersion, pending); err != nil {
		return fmt.Sprintf("unknown pending digest version %q", cursor.PendingDigestVersion)
	}
	return fmt.Sprintf("pending request digest differs (digest version %q)", cursor.PendingDigestVersion)
}

// validatePolicySummaryPlan names the first way a rebuilt plan differs from
// the cursor's frozen coverage and budget, or "" when it matches.
func validatePolicySummaryPlan(cursor policySummaryCursor, plan contextplan.Plan, projected seam.DispatchRequest, job *dispatchJob) string {
	switch {
	case plan.SourceDigest != cursor.SourceDigest:
		return fmt.Sprintf("source digest differs (rebuilt %d bytes)", len(plan.Source))
	case cursor.SourceView != "" && cursor.SourceView != plan.SourceView:
		return "source view differs"
	case cursor.PreparedSourceDigest != "" && cursor.PreparedSourceDigest != summaryPreparationDigest(plan.Source):
		return "prepared source digest differs"
	case plan.CoveredGeneration != cursor.CoveredGeneration || plan.CoveredWorkingSequence != cursor.CoveredWorkingSequence ||
		!policyJSONEqual(plan.SummarizedTurns, cursor.SummarizedTurns):
		return "covered history differs"
	case cursor.OutputTokens < 256 || cursor.OutputTokens >= cursor.WindowTokens ||
		cursor.pendingOutputTokens() <= 0 || cursor.pendingOutputTokens() >= cursor.WindowTokens:
		return "frozen output budget is out of range"
	case cursor.SourceOffset >= len(plan.Source) || !utf8.ValidString(plan.Source) ||
		(cursor.SourceOffset > 0 && !utf8.RuneStart(plan.Source[cursor.SourceOffset])):
		return "saved offset is outside the source or not on a rune boundary"
	case projected.Command.OperationID != job.cmd.OperationID || projected.History.Conversation.ConversationID != job.cmd.ConversationID ||
		projected.History.Conversation.Generation != job.cmd.ExpectedConversationGeneration:
		return "projection differs from the accepted conversation"
	}
	return ""
}

// rebuildAttributedPending rebuilds a v2 view's retained pending chunk the way
// it was sent: through the attributed chunker, so every fragment repeats its
// row attribution. A full-instruction chunk is refitted from the saved offset.
// A compact retry was fitted under the shorter compact instruction, which the
// attributed chunker cannot be given, so it is rebuilt over exactly the saved
// span and must still fit the frozen budget; the digest check that follows
// proves it is the request that was sent.
func rebuildAttributedPending(base seam.DispatchRequest, cursor policySummaryCursor, source string,
	budget contextSummaryBudget, compact bool) (seam.DispatchRequest, int, error) {
	out := cursor.pendingOutputTokens()
	limit := budget.inputLimit(out)
	if !compact {
		pending, consumed, _, err := nextAttributedSummaryChunk(base, cursor.RollingSummary, source, cursor.SourceOffset, limit, out)
		return pending, consumed, err
	}
	end := cursor.SourceOffset + cursor.PendingSourceBytes
	if !validSummaryChunkBounds(source, cursor.SourceOffset, cursor.PendingSourceBytes) {
		return seam.DispatchRequest{}, 0, errors.New("compact pending span is outside the source or not on rune boundaries")
	}
	spans, err := attributedSourceSpans(source)
	if err != nil {
		return seam.DispatchRequest{}, 0, err
	}
	pending := contextSummaryRequest(base, contextplan.SourceViewAttributed, cursor.RollingSummary,
		attributedChunkText(source, cursor.SourceOffset, end, spans), out)
	pending.ContextPreparationInstructions = contextbrief.CompactSummaryInstruction
	if estimate := contextplan.Estimate(pending); estimate > limit {
		return seam.DispatchRequest{}, 0, fmt.Errorf("compact pending chunk estimates %d, over its frozen input budget %d", estimate, limit)
	}
	return pending, cursor.PendingSourceBytes, nil
}
