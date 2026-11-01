package gemini

import (
	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// finishFailure names why Gemini ended a 200 response without a usable
// result. Kind is Gormlin's own code; token is Google's closed enum value
// (finish reason, block reason, or RPC status) and detail is Google's
// sanitized finishMessage or error message, kept for Cause detail and logs.
type finishFailure struct {
	kind   string
	token  string
	detail string
	stream *HTTPError
}

const partialKept = " Any text that already appeared is kept."

func (f finishFailure) typed(model, requestID string) seam.TypedError {
	if f.stream != nil {
		// An error object inside a 200 stream carries the same envelope as an
		// HTTP rejection; the reply that already streamed is kept.
		typed := rejectionFailure(f.stream, model, requestID)
		typed.Message += partialKept
		typed.UnderlyingCause.Type = "stream_" + typed.UnderlyingCause.Type
		if typed.UnderlyingCause.ProviderStatus == "" {
			typed.UnderlyingCause.ProviderStatus = "200"
		}
		return typed
	}
	sentence, retry := finishSentence(f.kind, f.token, model)
	message := "Gemini " + f.kind
	if f.token != "" {
		message += " " + f.token
	}
	if f.detail != "" {
		message += ": " + f.detail
	}
	return seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider, Retryability: retry,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual, Presentation: seam.PresentationUserAction,
		Message: sentence, UnderlyingCause: seam.UnderlyingCause{Source: "provider.gemini", Type: f.kind,
			Message: message, ProviderStatus: "200", ProviderRequestID: requestID}}
}

func finishSentence(kind, token, model string) (string, seam.Retryability) {
	label := "finish reason " + token
	switch kind {
	case "prompt_blocked":
		return "Gemini blocked this prompt before answering (block reason " + token + "). Nothing was generated. Rephrase the request or remove the flagged content, then send again.", seam.RetryExplicitPolicyOnly
	case "safety_stop":
		return outcome.SafetyFilterMessage("Gemini", token) + partialKept, seam.RetryExplicitPolicyOnly
	case "recitation_stop":
		return "Gemini stopped this reply because it closely matched existing material (" + label + ")." + partialKept + " Rephrase the request, for example ask for a summary instead of verbatim text.", seam.RetryExplicitPolicyOnly
	case "language_stop":
		return "Gemini stopped this reply because it does not support the requested language (" + label + ")." + partialKept, seam.RetryExplicitPolicyOnly
	case "malformed_tool_call":
		return "Gemini produced a malformed tool call and stopped (" + label + ")." + partialKept + " Send again; if it repeats, simplify the request or reduce the enabled tools.", seam.RetryExplicitPolicyOnly
	case "unexpected_tool_call":
		return "Gemini tried to call a tool this request did not offer (" + label + ")." + partialKept + " Send again; if it repeats, check the enabled tools in Admin.", seam.RetryExplicitPolicyOnly
	case "too_many_tool_calls":
		return "Gemini stopped because the reply made more tool calls than it allows in one turn (" + label + ")." + partialKept + " Ask for fewer steps at once.", seam.RetryExplicitPolicyOnly
	case "missing_thought_signature":
		return "Gemini refused this turn's history because a tool call lacks its thought signature (" + label + "). This follows a model or account switch in the middle of a tool turn. Send a new message so the turn starts fresh on model '" + model + "', or switch back to the original model.", seam.RetryExplicitPolicyOnly
	case "max_tokens_tool_turn_truncated":
		return "Gemini reached the output token limit in the middle of a tool call (" + label + ")." + partialKept + " Raise max tokens for this model or agent in Admin, then send again.", seam.RetryExplicitPolicyOnly
	case "image_output_unsupported":
		return "Model '" + model + "' replied with an image or other media, which Gormlin's chat cannot display." + partialKept + " Choose a text chat model for this conversation.", seam.RetryExplicitPolicyOnly
	case "unreadable_response":
		if token == "thought_signature_invalid" {
			return "Gemini returned a part with a thought signature Gormlin could not safely keep. The reply was stopped instead of dropping that signature. See the \"gemini dispatch ended\" receipt for the part kind and signature size; send again.", seam.RetryCauseDependent
		}
		return "Gemini returned a reply Gormlin cannot read (reason " + token + ")." + partialKept + " The exact cause is in the log line \"gemini dispatch ended\"; send again.", seam.RetryCauseDependent
	default:
		return "Gemini stopped this reply without completing it (" + label + ")." + partialKept + " Google's stated reason, if any, is under Cause detail. Send again.", seam.RetryCauseDependent
	}
}

// finishKind maps Google's finish reason to Gormlin's failure code. STOP and
// MAX_TOKENS are handled by the decoder before this is consulted.
func finishKind(reason string) string {
	switch reason {
	case "SAFETY", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY", "IMAGE_PROHIBITED_CONTENT":
		return "safety_stop"
	case "RECITATION", "IMAGE_RECITATION":
		return "recitation_stop"
	case "LANGUAGE":
		return "language_stop"
	case "MALFORMED_FUNCTION_CALL":
		return "malformed_tool_call"
	case "UNEXPECTED_TOOL_CALL":
		return "unexpected_tool_call"
	case "TOO_MANY_TOOL_CALLS":
		return "too_many_tool_calls"
	case "MISSING_THOUGHT_SIGNATURE":
		return "missing_thought_signature"
	default:
		return "provider_finish_failure"
	}
}
