package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Context preparation's own failures. Each failure site returns its sentinel
// (wrapped with numbers where it has them, message text unchanged), so an
// overflow recovery names its compaction failure by identity, never by
// matching wording.
var (
	errContextWindowTooSmall     = errors.New("selected model window is too small to prepare context")
	errContextNotReduced         = errors.New("context preparation did not reduce the provider request")
	errContextStillTooLarge      = errors.New("prepared context exceeds the selected usable input budget")
	errContextSummaryNoSpace     = errors.New("context summary has no input space or source")
	errContextSummaryFraming     = errors.New("context summary framing and previous summary leave no estimated source space")
	errContextSummaryUnavailable = errors.New("context preparation requires the selected route's usage accounting")
	errContextSummaryFailed      = errors.New("prepare conversation context")
	errContextOverflowNoSource   = errors.New("context overflow recovery found no earlier history or finished tool round to summarize")
)

// Which provider request a classified overflow rejected.
const (
	rejectedConversation   = "conversation"
	rejectedContextSummary = "context_summary"
)

// rejectedRequest is the request the provider rejected as too long: its kind,
// usage attempt, and Gormlin's own estimate of its input (the units the
// recovery target is computed in).
type rejectedRequest struct {
	kind      string
	attemptID seam.OpaqueID
	estimate  int64
}

// overflowRejection names the rejected request. A proactive compaction's
// summary request can itself be rejected before the conversation request is
// sent; its size, not the conversation's, is what the provider refused.
func overflowRejection(job *dispatchJob) rejectedRequest {
	if s := job.rejectedSummary; s != nil {
		return *s
	}
	return rejectedRequest{kind: rejectedConversation, attemptID: job.currentUsageAttemptID, estimate: job.preparedEstimate}
}

// noteSummaryRejected records a summary request the provider rejected as too
// long, with the estimate it was sized at.
func (job *dispatchJob) noteSummaryRejected(err error, estimated int64, attempt seam.OpaqueID) {
	if _, overflow := seam.ContextOverflowOf(nil, err); overflow {
		job.rejectedSummary = &rejectedRequest{kind: rejectedContextSummary, attemptID: attempt, estimate: estimated}
	}
}

// noteContextPreparationFailure names why an overflow recovery's compaction
// failed, at the point the preparation error is still intact.
func (job *dispatchJob) noteContextPreparationFailure(err error) {
	if r := job.contextOverflow; r != nil {
		r.failure = contextOverflowFailureReason(err)
	}
}

func contextOverflowFailureReason(err error) string {
	_, overflow := seam.ContextOverflowOf(nil, err)
	var refusal *provider.RequestRefusal
	if errors.As(err, &refusal) && refusal.Reason == "context_summary_thinking_control_unavailable" {
		return "thinking_control_unavailable"
	}
	switch {
	case errors.Is(err, errContextOverflowNoSource):
		return "no_earlier_context"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "cancelled"
	case overflow:
		return "summary_rejected"
	case errors.Is(err, errContextSummaryRetryExhausted):
		return "summary_output_cap_exhausted"
	case errors.Is(err, errContextSummaryRetryNoSpace):
		return "summary_retry_window_too_small"
	case errors.Is(err, errContextSummaryTooShort):
		return "summary_below_floor"
	case errors.Is(err, errContextSummaryUnusable), errors.Is(err, errContextSummaryToolUse):
		return "summary_unusable"
	case errors.Is(err, errContextSummaryUnavailable):
		return "unavailable"
	case errors.Is(err, errContextSummaryFailed):
		return "summary_failed"
	case errors.Is(err, errContextNotReduced):
		return "not_reduced"
	case errors.Is(err, errContextStillTooLarge):
		return "still_too_large"
	case errors.Is(err, errContextWindowTooSmall), errors.Is(err, errContextSummaryNoSpace), errors.Is(err, errContextSummaryFraming):
		return "window_too_small"
	}
	return "failed"
}

// contextOverflowWindow caps the preparation window at the recovery target so
// both the summary requests and the compacted request fit below the limit.
func (job *dispatchJob) contextOverflowWindow(window int64) int64 {
	r := job.contextOverflow
	if r == nil || r.targetWindow <= 0 || window <= r.targetWindow {
		return window
	}
	return r.targetWindow
}

// contextOverflowNoSource ends a recovery that has nothing to summarize: the
// retry would resend the same rejected request.
func (job *dispatchJob) contextOverflowNoSource() error {
	if job.contextOverflow != nil {
		job.contextOverflow.failure = "no_earlier_context"
	}
	return errContextOverflowNoSource
}

// contextOverflowTrigger names a checkpoint saved by overflow recovery.
func (job *dispatchJob) contextOverflowTrigger(trigger string) string {
	if job.contextOverflow != nil {
		return "provider-overflow"
	}
	return trigger
}

// contextFitLimit is the largest prepared request preparation accepts.
// Outside recovery an unviable default reserve keeps the whole window, so
// small models stay usable. In recovery the provider already rejected the
// request at its limit, and its limit counts the reply too (Ollama num_ctx,
// OpenAI Chat's maximum context length), so the retry keeps room for the
// reply: the larger of the summary output reserve and max_tokens, at most a
// quarter of the window.
func (job *dispatchJob) contextFitLimit(viable bool, usable, window, outputTokens, maxTokens int64) int64 {
	if viable {
		return usable
	}
	r := job.contextOverflow
	if r == nil {
		return window
	}
	r.replyAllowance = max(outputTokens, min(maxTokens, window/4))
	return window - r.replyAllowance
}

// overflowTargetWindow chooses the preparation window for recovery, in the
// units of Gormlin's own estimate. A provider-stated limit is used as is,
// unless the provider counted the rejected request larger than Gormlin
// estimated it: then the limit is scaled by estimate/requested, so the
// compacted request fits in the provider's count, not only in Gormlin's.
// Without a stated limit the target is three quarters of the rejected
// request's estimate (or of the provider's count when there is no estimate).
// The resolved model window still applies when smaller.
func overflowTargetWindow(overflow seam.ContextOverflow, estimate int64) (int64, string) {
	switch {
	case overflow.LimitTokens != nil && *overflow.LimitTokens > 0:
		limit := *overflow.LimitTokens
		if r := overflow.RequestedTokens; r != nil && estimate > 0 && *r > estimate {
			return limit * estimate / *r, "provider_limit_scaled_to_estimate"
		}
		return limit, "provider_limit"
	case estimate > 0:
		return estimate * 3 / 4, "rejected_estimate_three_quarters"
	case overflow.RequestedTokens != nil && *overflow.RequestedTokens > 0:
		return *overflow.RequestedTokens * 3 / 4, "provider_requested_three_quarters"
	}
	return 0, "resolved_window"
}

// overflowTargetScale is estimate/requested when the target was scaled, for
// the decision log; 1 otherwise.
func overflowTargetScale(overflow seam.ContextOverflow, estimate int64, source string) float64 {
	if source != "provider_limit_scaled_to_estimate" || overflow.RequestedTokens == nil || *overflow.RequestedTokens <= 0 {
		return 1
	}
	return float64(estimate) / float64(*overflow.RequestedTokens)
}
