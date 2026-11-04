package message

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// contextStillTooLarge is a compaction whose result still does not fit: what
// cannot be summarized (the current message, this operation's tool rounds, a
// note about an unfinished earlier turn, Gormlin's instructions) plus the
// summary is over the usable budget on its own.
type contextStillTooLarge struct {
	estimated, budget, window int64
	route                     seam.OpaqueID
}

func (e contextStillTooLarge) Error() string {
	return fmt.Sprintf("%s: estimated %d, budget %d; retained source is unchanged", errContextStillTooLarge, e.estimated, e.budget)
}
func (e contextStillTooLarge) Unwrap() error { return errContextStillTooLarge }

func contextPreparationFailure(cause error, attempts []seam.OpaqueID) seam.TypedError {
	if !isContextSummaryFailure(cause) {
		step, named := contextPrepStep(cause)
		token := step.step
		if !named {
			token = prepStepUnclassified
		}
		var typed seam.TypedError
		if errors.As(cause, &typed) && typed.Message != "" {
			if typed.UnderlyingCause.Reason == "" {
				typed.UnderlyingCause = seam.UnderlyingCause{Source: "message.context", Type: token, Reason: token, Message: typed.Message}
			}
			return typed
		}
		return seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
			Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationOperatorAttention,
			Message: "Conversation context could not be prepared. The conversation request was not sent; the original transcript and input are retained.",
			UnderlyingCause: seam.UnderlyingCause{Source: "message.context", Type: token, Reason: token, Message: cause.Error()}}
	}
	reason := contextSummaryFailureReason(cause)
	message := outcome.ContextSummaryFailureMessage(reason, len(attempts) > 0)
	causeMessage := contextSummaryCauseDetail(cause, reason)
	var retained contextplan.RetainedEnvelopeTooLarge
	if errors.As(cause, &retained) {
		message = retainedTooLargeMessage(retained, len(attempts) > 0)
	}
	var tooLarge contextStillTooLarge
	if errors.As(cause, &tooLarge) {
		message = fmt.Sprintf("Gormlin could not prepare this conversation because its completed summary still leaves a request of about %s tokens, more than the %s tokens "+
			"a %s-token context window leaves after reserving room for the reply. The current message, this turn's tool results, any unfinished-turn note, "+
			"and Gormlin's instructions fill the remaining space. Your transcript and message are retained. Choose a model with a larger context window, "+
			"raise this model's context window, or start a new conversation.",
			provider.FormatTokens(tooLarge.estimated), provider.FormatTokens(tooLarge.budget), provider.FormatTokens(tooLarge.window))
		if len(attempts) > 0 {
			message += " Summary provider attempts are recorded in Usage."
		}
	}
	underlying := seam.UnderlyingCause{Source: "message.context", Type: reason, Reason: reason, Message: causeMessage}
	var providerFailure seam.TypedError
	if errors.As(cause, &providerFailure) {
		underlying.ProviderStatus = providerFailure.UnderlyingCause.ProviderStatus
		underlying.ProviderRequestID = providerFailure.UnderlyingCause.ProviderRequestID
	}
	return seam.TypedError{Code: seam.CodeContextSummaryFailed, Phase: seam.PhaseValidation,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry,
		Presentation: seam.PresentationOperatorAttention, Message: message, UnderlyingCause: underlying}
}

func isContextSummaryFailure(cause error) bool {
	var floor contextSummaryFloorError
	var tooLarge contextStillTooLarge
	var retained contextplan.RetainedEnvelopeTooLarge
	return errors.As(cause, &floor) || errors.As(cause, &tooLarge) || errors.As(cause, &retained) ||
		errors.Is(cause, errContextSummaryFailed) || errors.Is(cause, errContextSummaryOutputCapped) ||
		errors.Is(cause, errContextSummaryRetryExhausted) || errors.Is(cause, errContextSummaryRetryNoSpace) ||
		errors.Is(cause, errContextSummaryTooShort) || errors.Is(cause, errContextSummaryToolUse) ||
		errors.Is(cause, errContextSummaryUnusable) || errors.Is(cause, errContextWindowTooSmall) ||
		errors.Is(cause, errContextSummaryNoSpace) || errors.Is(cause, errContextSummaryFraming) ||
		errors.Is(cause, errContextNotReduced) || errors.Is(cause, errContextStillTooLarge) ||
		errors.Is(cause, errContextSummaryUnavailable)
}

func contextSummaryCauseDetail(cause error, reason string) string {
	var retained contextplan.RetainedEnvelopeTooLarge
	if errors.As(cause, &retained) {
		return retained.Error()
	}
	var floor contextSummaryFloorError
	if errors.As(cause, &floor) {
		return floor.Error()
	}
	var tooLarge contextStillTooLarge
	if errors.As(cause, &tooLarge) {
		return tooLarge.Error()
	}
	switch reason {
	case "output_cap_exhausted":
		return "both summary attempts ended at their output limits; neither response was kept"
	case "retry_window_too_small":
		return "the selected context window could not fit a larger output reserve and source chunk"
	case "summary_below_floor":
		return "the generated summary fell below its minimum size relative to the source"
	case "summary_unusable":
		return "the provider returned no usable bounded summary"
	case "provider_failed":
		return "the provider did not complete the summary request"
	case "thinking_control_unavailable":
		return "the selected model does not expose an off or bounded thinking setting for summaries"
	default:
		return reason
	}
}
