package anthropic

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Named Anthropic outcomes. Each sentence is Gormlin's own fixed wording built
// from the documented error type, the request fields Anthropic named, and
// Gormlin's own request values (model id, max_tokens, tool name). Anthropic's
// free-form message is read for classification only and never interpolated.

func anthropicFailure(code seam.Code, retry seam.Retryability, presentation seam.Presentation,
	reason, causeType, message string) seam.TypedError {
	return seam.TypedError{Code: code, Phase: seam.PhaseProvider, Retryability: retry,
		Fallback: seam.FallbackNotApplicable, Resumption: seam.ResumptionManual, Presentation: presentation,
		Message:         message,
		UnderlyingCause: seam.UnderlyingCause{Source: "anthropic.messages", Type: causeType, Reason: reason}}
}

func rejected(reason, causeType, message string) *seam.TypedError {
	failure := anthropicFailure(seam.CodeProviderRejected, seam.RetryExplicitPolicyOnly,
		seam.PresentationUserAction, reason, causeType, message)
	return &failure
}

// contextOverflowMessage marks "prompt is too long" style rejections. Their
// compaction-and-retry belongs to the reactive overflow owner, so they keep the
// host classifier path here.
func contextOverflowMessage(message string) bool {
	lower := strings.ToLower(message)
	return strings.Contains(lower, "prompt is too long") || strings.Contains(lower, "exceed context limit") ||
		strings.Contains(lower, "context window") || strings.Contains(lower, "context length")
}

// namedHTTPFailure words an Anthropic 400/402/409/413 from its cause. nil
// leaves the status to the host classifier: 401/403/404/429/5xx already have
// dedicated wording, pacing and quota handling there. applied is what the
// final attempt carried, so a recovery is only described as tried when it was.
func namedHTTPFailure(status int, perr error, wire []byte, model string, applied sendPlan) *seam.TypedError {
	provider, ok := perr.(*providerError)
	if !ok {
		return nil
	}
	errorType, message := providerErrorMessage(provider.bodyPrefix)
	// The type reaches Cause detail, so only a short closed-style token travels.
	errorType = boundedToken(errorType)
	request := fmt.Sprintf(" (HTTP %d, request %s)", status, nonEmpty(provider.requestID, "id unavailable"))
	var failure *seam.TypedError
	switch status {
	case http.StatusBadRequest:
		if contextOverflowMessage(message) {
			return nil
		}
		failure = namedBadRequest(provider, errorType, message, wire, model, request, applied.strip)
	case http.StatusPaymentRequired:
		failure = rejected("billing_error", nonEmpty(errorType, "billing_error"),
			"Anthropic reports a billing problem on this account"+request+". Check the account's billing and credit balance in the Anthropic Console, then send again.")
	case http.StatusConflict:
		failure = rejected("request_conflict", nonEmpty(errorType, "conflict"),
			"Anthropic reported a conflict for this request"+request+". Nothing was generated; send again.")
		failure.Retryability, failure.Presentation = seam.RetrySafeAfterBackoff, seam.PresentationTransient
	case http.StatusRequestEntityTooLarge:
		failure = rejected("request_too_large", nonEmpty(errorType, "request_too_large"),
			"The request is larger than Anthropic accepts"+request+". Remove large images or attachments, or use Summarize context in the Context panel, then send again.")
	default:
		return nil
	}
	failure.UnderlyingCause.ProviderStatus = fmt.Sprint(status)
	failure.UnderlyingCause.ProviderRequestID = provider.requestID
	return failure
}

func namedBadRequest(provider *providerError, errorType, message string, wire []byte, model, request string, stripped bool) *seam.TypedError {
	_, fields := provider.diagnosticShape()
	has := func(field string) bool { return strings.Contains(","+fields+",", ","+field+",") }
	lower := strings.ToLower(message)
	errorType = nonEmpty(errorType, "invalid_request_error")
	switch {
	case thinkingBindingRejection(provider.bodyPrefix) != "" && stripped:
		return rejected("thinking_replay_rejected", errorType,
			"Anthropic rejected the saved reasoning replayed in this conversation"+request+", and Gormlin's automatic recovery (resending without it) did not clear it. Start a new conversation to continue with "+model+".")
	case thinkingBindingRejection(provider.bodyPrefix) != "":
		return rejected("thinking_replay_rejected_unrecovered", errorType,
			"Anthropic rejected the saved reasoning replayed in this conversation"+request+", and this request used up its replays before Gormlin could resend it without that reasoning. Send again; if it repeats, start a new conversation to continue with "+model+".")
	case strings.Contains(lower, "data retention"):
		return rejected("data_retention_required", errorType,
			"Anthropic requires data retention to be enabled on this organization to use "+model+request+". Change the organization's retention setting in the Anthropic Console, or choose a different model.")
	case has("max_tokens"):
		return rejected("max_tokens_rejected", errorType, fmt.Sprintf(
			"Anthropic rejected Max tokens %d for %s%s: it is above what this model accepts. Lower Max tokens in Admin > General (or the agent's maxTokens), then send again.",
			wireInt(wire, "max_tokens"), model, request))
	case has("temperature"):
		return rejected("temperature_rejected", errorType,
			"Anthropic rejected the temperature setting for "+model+request+". Set Temperature to 1 in Admin > General and remove any agent temperature for this model.")
	case has("thinking"):
		return rejected("thinking_setting_rejected", errorType,
			"Anthropic rejected the thinking settings Gormlin sent for "+model+request+". Choose a different model, or report this with the request ID.")
	case has("output_config"):
		return rejected("effort_rejected", errorType,
			"Anthropic rejected the effort setting for "+model+request+". Choose another effort, or Provider default, in the composer.")
	case has("tools"):
		_, name, _ := provider.diagnosticToolFailure(wire)
		return rejected("tool_definition_rejected", errorType,
			"Anthropic rejected the definition of tool \""+name+"\""+request+". Disable that tool or its MCP server in Admin, then send again.")
	case strings.Contains(lower, "anthropic-beta"):
		return rejected("beta_rejected", errorType,
			"Anthropic refused an anthropic-beta feature named on this request"+request+". Check this account's access in the Anthropic Console, and report this with the request ID.")
	}
	return rejected("invalid_request", errorType,
		"Anthropic rejected this request as invalid"+request+". The \"anthropic: error response\" log line names the request fields involved ("+fields+").")
}

// streamFailure words a reply that ended early or with a mid-stream error
// event. maxTokens is the ceiling actually sent; purpose is the request's
// seam.DispatchRequest.Purpose.
func streamFailure(err error, maxTokens int, purpose string) *seam.TypedError {
	var stop *StopReasonError
	var providerErr *SSEProviderError
	switch {
	case errors.As(err, &stop):
		return stopReasonFailure(stop, maxTokens, purpose)
	case errors.As(err, &providerErr):
		return midStreamFailure(providerErr.Type)
	}
	return nil
}

// stopReasonFailure words a refusal or a max_tokens stop. A refused reply's
// partial text is discarded (seam.ReasonSafetyRefusal), as Anthropic directs.
// A context summary's max_tokens stop is its fixed output reserve, not the
// Max tokens setting, so it names that and gives no Admin advice.
func stopReasonFailure(stop *StopReasonError, maxTokens int, purpose string) *seam.TypedError {
	if stop.Reason == "refusal" {
		category := ""
		if stop.Category != "" {
			category = " (category: " + stop.Category + ")"
		}
		return rejected(seam.ReasonSafetyRefusal, "refusal", "Claude declined to continue this reply: Anthropic's safety classifier stopped it"+category+
			". Its partial text was discarded and will not be sent back to Claude. Rephrase the request, or choose a different model.")
	}
	if purpose == ContextSummaryPurpose {
		failure := rejected("context_summary_output_reserve_reached", "max_tokens", fmt.Sprintf(
			"Claude's context summary filled its fixed %d-token output reserve (thinking counts toward it) before it finished, so Gormlin stopped this compaction rather than keep a cut-off summary. The conversation is unchanged; Max tokens in Admin does not affect this reserve.", maxTokens))
		failure.Presentation = seam.PresentationTransient
		return failure
	}
	failure := rejected("max_tokens_reached", "max_tokens", fmt.Sprintf(
		"Claude's reply stopped at the Max tokens limit (%d output tokens; thinking counts toward it). The reply above is incomplete. Raise Max tokens in Admin > General (or the agent's maxTokens), or ask Claude to continue.", maxTokens))
	failure.Presentation = seam.PresentationUserAction
	return failure
}

func midStreamFailure(errorType string) *seam.TypedError {
	switch errorType {
	case "overloaded_error":
		failure := anthropicFailure(seam.CodeProviderRejected, seam.RetrySafeAfterBackoff, seam.PresentationTransient, "overloaded", errorType,
			"Anthropic was overloaded and stopped this reply partway (overloaded_error). The request itself was fine; send again in a moment. Any partial reply above is incomplete.")
		return &failure
	case "api_error":
		failure := anthropicFailure(seam.CodeProviderRejected, seam.RetrySafeAfterBackoff, seam.PresentationTransient, "provider_internal_error", errorType,
			"Anthropic hit an internal error partway through this reply (api_error). Send again; any partial reply above is incomplete.")
		return &failure
	case "rate_limit_error":
		failure := anthropicFailure(seam.CodeRateLimited, seam.RetrySafeAfterBackoff, seam.PresentationTransient, "rate_limited", errorType,
			"Anthropic rate-limited this reply partway (rate_limit_error). Wait a moment, then send again. Any partial reply above is incomplete.")
		return &failure
	}
	failure := anthropicFailure(seam.CodeProviderRejected, seam.RetryUnknown, seam.PresentationTransient, "stream_error_event", errorType,
		"Anthropic ended this reply with an error ("+errorType+"). Any partial reply above is incomplete. Send again; if it repeats, the anthropic.sse.receipt log line has the error type.")
	return &failure
}

func nonEmpty(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func wireInt(body []byte, field string) int {
	var request map[string]json.RawMessage
	var value int
	if json.Unmarshal(body, &request) == nil {
		_ = json.Unmarshal(request[field], &value)
	}
	return value
}
