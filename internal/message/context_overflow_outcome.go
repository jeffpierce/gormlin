package message

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The operator-facing words for each way overflow recovery can end. All of it
// is Gormlin-authored: numbers and the model id, never provider or transcript
// text. Each sentence says what happened and what to do next. The reason is
// set where the failure happened (context_overflow_budget.go), not read back
// from error wording.
var compactionFailureSentences = map[string]string{
	"no_earlier_context":             "there is no earlier history or finished tool round left to summarize; the current message and its tool results alone are over the limit",
	"summary_rejected":               "the summary request was itself rejected as too long",
	"summary_failed":                 "the summary request failed (its attempt is recorded in Usage)",
	"summary_output_cap_exhausted":   "both summary responses ended at their output caps, so neither was kept",
	"summary_retry_window_too_small": "the model window could not fit a larger summary reserve and source chunk",
	"summary_below_floor":            "the generated summary fell below the minimum size needed for its source",
	"summary_unusable":               "the provider returned no usable bounded summary or requested a tool; no tool was run",
	"thinking_control_unavailable":   "the model does not expose an off or bounded thinking setting for summaries",
	"not_reduced":                    "summarizing did not make the request smaller",
	"still_too_large":                "the compacted conversation is still larger than the limit",
	"window_too_small":               "the model's window is too small to hold a summary",
	"unavailable":                    "context compaction is not available for this conversation's route",
	"cancelled":                      "context preparation was stopped",
	"failed":                         "context preparation failed",
}

func overflowProviderLabel(name string) string {
	switch name {
	case "openai":
		return "OpenAI"
	case "anthropic":
		return "Anthropic"
	case "gemini":
		return "Gemini"
	case "ollama":
		return "Ollama"
	case "codex":
		return "Codex"
	}
	return "The provider"
}

// overflowRejectedSentence says which request the provider refused and why.
func overflowRejectedSentence(r *contextOverflowRecovery, model string) string {
	label := overflowProviderLabel(r.overflow.Provider)
	if r.rejected.kind == rejectedContextSummary {
		return label + " rejected Gormlin's summary request for this conversation as too long for " +
			provider.ModelPossessive(model) + " context window" + provider.OverflowNumbers(r.overflow) + "."
	}
	return label + " rejected this request because " + provider.OverflowCause(label, model, r.overflow) + "."
}

func overflowFailure(kind, reason string, overflow seam.ContextOverflow, prior seam.DispatchOutcome, message string) seam.TypedError {
	typed := seam.NewContextOverflowError("message.context_overflow", overflow, message)
	typed.UnderlyingCause.Type, typed.UnderlyingCause.Reason = kind, reason
	typed.UnderlyingCause.CauseChain = []string{"provider:" + overflow.Provider + ":" + overflow.ProviderCode, kind + ":" + reason}
	if prior.Failure != nil {
		typed.UnderlyingCause.ProviderStatus = prior.Failure.UnderlyingCause.ProviderStatus
		typed.UnderlyingCause.ProviderRequestID = prior.Failure.UnderlyingCause.ProviderRequestID
	}
	return typed
}

// overflowNotRecovered keeps a native provider's own typed error (it names
// the provider's compaction) and names every other refusal to retry.
func overflowNotRecovered(first seam.DispatchOutcome, firstErr error, r *contextOverflowRecovery,
	req seam.DispatchRequest, reason string) (seam.DispatchOutcome, error) {
	var next string
	switch reason {
	case "provider_native_compaction", "preparation_request":
		return first, firstErr
	case "output_already_streamed":
		next = " The reply had already started, so Gormlin did not retry and the partial reply is not repeated. Use /compact summarize or start a new conversation."
	default:
		next = " This conversation cannot be compacted automatically on this route, so the request was not sent again. Start a new conversation or choose a model with a larger context window."
	}
	typed := overflowFailure("not_retried", reason, r.overflow, first, overflowRejectedSentence(r, req.Binding.VendorModelID)+next)
	first.Failure = &typed
	return first, errors.Join(typed, firstErr)
}

func overflowCompactionFailed(r *contextOverflowRecovery, first seam.DispatchOutcome, req seam.DispatchRequest) seam.TypedError {
	sentence, ok := compactionFailureSentences[r.failure]
	if !ok {
		sentence = compactionFailureSentences["failed"]
	}
	notSent := ", so the request was not sent again."
	if r.rejected.kind == rejectedContextSummary {
		notSent = ", so the conversation request was not sent."
	}
	message := overflowRejectedSentence(r, req.Binding.VendorModelID) +
		" Gormlin tried to compact the conversation to fit, but " + sentence + notSent +
		" Choose a model with a larger context window, raise this model's context window, or start a new conversation."
	typed := overflowFailure("compaction_failed", r.failure, r.overflow, first, message)
	switch r.failure {
	case "summary_rejected", "summary_failed", "summary_unusable", "thinking_control_unavailable", "summary_output_cap_exhausted", "summary_retry_window_too_small",
		"summary_below_floor", "not_reduced", "still_too_large", "window_too_small":
		typed.Code = seam.CodeContextSummaryFailed
	}
	return typed
}

func overflowRetryRejected(r *contextOverflowRecovery, again seam.ContextOverflow, retry seam.DispatchOutcome, req seam.DispatchRequest) seam.TypedError {
	label := overflowProviderLabel(r.overflow.Provider)
	sent := ") and retried once, but " + label + " rejected the retry too"
	if r.rejected.kind == rejectedContextSummary {
		sent = ") and sent the request, but " + label + " rejected it too"
	}
	message := overflowRejectedSentence(r, req.Binding.VendorModelID) +
		" Gormlin compacted the conversation (estimated " + provider.FormatTokens(r.estimatedBefore) + " → " +
		provider.FormatTokens(r.estimatedAfter) + " tokens" + sent + provider.OverflowNumbers(again) +
		". Earlier turns stay summarized. Start a new conversation, or choose a model with a larger context window."
	stated := again
	if stated.LimitTokens == nil {
		stated = r.overflow
	}
	return overflowFailure("retry_rejected", "rejected_after_compaction", stated, retry, message)
}
