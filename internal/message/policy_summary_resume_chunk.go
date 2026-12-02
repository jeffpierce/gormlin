package message

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func validSummaryChunkBounds(source string, offset, size int) bool {
	end := offset + size
	return size > 0 && offset >= 0 && offset < len(source) && end >= offset && end <= len(source) &&
		(offset == 0 || utf8.RuneStart(source[offset])) && (end == len(source) || utf8.RuneStart(source[end]))
}

// resumedSummaryChunk prepares the next chunk at the saved offset: legacy views
// keep their old fitting, v2 uses the attributed chunker, and a pending compact
// retry is rebuilt at its saved size and must match the parked digest.
func resumedSummaryChunk(base seam.DispatchRequest, plan contextplan.Plan, cursor policySummaryCursor, summary string,
	offset int, budget contextSummaryBudget, tokens int64, compactPending bool) (seam.DispatchRequest, int, int64, error) {
	limit := budget.inputLimit(tokens)
	if contextplan.LegacySourceView(plan.SourceView) {
		if compactPending {
			return seam.DispatchRequest{}, 0, 0, errors.New("message: a legacy source view cannot have a compact retry pending")
		}
		return nextContextSummaryChunkWithin(base, plan.SourceView, summary, plan.Source[offset:], limit, tokens)
	}
	if !compactPending {
		return nextAttributedSummaryChunk(base, summary, plan.Source, offset, limit, tokens)
	}
	size := cursor.PendingSourceBytes
	if !validSummaryChunkBounds(plan.Source, offset, size) {
		return seam.DispatchRequest{}, 0, 0, errors.New("message: pending compact chunk bounds are outside the source")
	}
	spans, err := attributedSourceSpans(plan.Source)
	if err != nil {
		return seam.DispatchRequest{}, 0, 0, err
	}
	request := contextSummaryRequest(base, plan.SourceView, summary, attributedChunkText(plan.Source, offset, offset+size, spans), tokens)
	request.ContextPreparationInstructions = contextbrief.CompactSummaryInstruction
	estimate := contextplan.Estimate(request)
	switch {
	case estimate > limit:
		return seam.DispatchRequest{}, 0, 0, fmt.Errorf("%w: compact pending chunk estimates %d, input budget %d", errContextSummaryFraming, estimate, limit)
	case !cursor.pendingRequestMatches(request): // the cursor's own digest version ("" legacy, pending-v2)
		return seam.DispatchRequest{}, 0, 0, errors.New("message: rebuilt compact pending request differs from the parked request digest")
	}
	return request, size, estimate, nil
}

// summaryResumeMismatch settles a retained summary whose saved progress cannot
// be rebuilt exactly. The restore loop breaks on it (isUnmatchedSummarySource)
// instead of waiting: no wait repairs saved data.
func summaryResumeMismatch(format string, args ...any) error {
	return unmatchedSummarySourceFailure([]string{fmt.Sprintf(format, args...)})
}

// laterChunkFailure settles a chunk after the first that cannot be fitted once
// earlier chunks were admitted and billed. It is typed (context_summary_failed)
// and carries the fitter's own cause, not just its reason token. A framing failure
// names two causes (the full prompt's and the compact prompt's), so it gets room
// for both.
func laterChunkFailure(fitErr error, completed []seam.OpaqueID) error {
	limit := 300
	var framing *contextSummaryFramingFailure
	if errors.As(fitErr, &framing) {
		limit = 700
	}
	typed := contextPreparationFailure(fitErr, completed)
	typed.UnderlyingCause.Message = truncateCause(fitErr.Error(), limit)
	return typed
}

// failResumedChunk settles a later chunk that no prompt can frame: the ERROR
// receipt, then the typed failure. fitErr is the full prompt's own fit error, or
// the *contextSummaryFramingFailure that adds why the compact prompt could not
// frame it either (nothing was sent for the chunk then); both causes are logged.
func (a *Authority) failResumedChunk(job *dispatchJob, view string, chunk int, fitErr error, completed []seam.OpaqueID) error {
	cause, compact := fitErr.Error(), []any{}
	var framing *contextSummaryFramingFailure
	if errors.As(fitErr, &framing) {
		cause = framing.Cause.Error() // the full prompt's own cause; the compact prompt's is compact_cause
		compactCause := ""
		if framing.CompactCause != nil {
			compactCause = framing.CompactCause.Error()
		}
		compact = []any{"compact_cause", compactCause}
	}
	a.log.Error("message: resumed summary chunk could not be fitted", append([]any{"module", "message", "operation_id", job.op.operationID,
		"chunk", chunk, "source_view", view, "decision", "fail_resume", "cause", cause}, append(compact, "failure_reason", contextSummaryFailureReason(fitErr),
		"completed_attempts", len(completed), "effect", "the turn fails with the typed error; earlier summary requests stay billed")...)...)
	return laterChunkFailure(fitErr, completed)
}
