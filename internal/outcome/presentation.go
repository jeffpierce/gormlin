package outcome

import (
	"fmt"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// presentationMessage changes operator wording only. It must not infer retry
// safety, remote cancellation, account ownership or billing from an HTTP status.
// Cause messages and provider bodies are deliberately never interpolated.
func presentationMessage(code seam.Code, ev seam.ClassificationEvidence, fallback string) string {
	provider := providerName(ev.Binding)
	switch code {
	case seam.CodeRouteUnavailable:
		if ev.Binding != nil && ev.Binding.RouteTypeID == "RT-OLLAMA-LOCAL-PROXY" {
			for _, evidence := range ev.Evidence {
				if evidence.Source == "ollama.preflight" && evidence.ProviderStatus == "transport_error:preflight" {
					return "Gormlin could not reach the local Ollama endpoint. Check that the configured local server is running and reachable."
				}
			}
		}
		return provider + " is unavailable. Check this account's provider setup in Admin."
	case seam.CodeCredentialUnavailable:
		return "Gormlin could not load the selected account's credentials. Check this account's provider setup in Admin."
	case seam.CodeStreamTerminalLost:
		return "The provider stream ended without a confirmed final result. The request may have reached the provider; inspect its recovery record if one is available before repeating it."
	case seam.CodeRateLimited:
		if observedHTTPFailure(ev.Evidence) == 429 {
			return provider + " limited this request (HTTP 429). Wait for the provider's limit to clear before another attempt."
		}
		return provider + " limited this request. Wait for the provider's limit to clear before another attempt."
	case seam.CodeProviderRejected:
		if ev.Binding != nil && isOllamaRoute(ev.Binding.RouteTypeID) &&
			ev.Cause != nil && ev.Cause.Source == "provider.ollama" && ev.Cause.Type == "model_not_found" {
			return fmt.Sprintf("Model ID '%s' is invalid. Try a different name.", ev.Binding.VendorModelID)
		}
		if ev.Binding != nil && isOllamaRoute(ev.Binding.RouteTypeID) && ev.Cause != nil && ev.Cause.Source == "provider.ollama" {
			if message := ollamaRejection(ev.Binding.RouteTypeID, ev.Cause.Type, string(ev.Binding.VendorModelID), observedHTTPFailure(ev.Evidence)); message != "" {
				return message
			}
		}
		if message := codexRejection(ev); message != "" {
			return message
		}
		if ObservedAccountQuotaHold(ev.Evidence) {
			if observedAnthropic429Code(ev.Evidence) == "enforced_spend_limit_reached" {
				return "Anthropic reports that this account reached its monthly API spend limit (HTTP 429). Check its billing and spend limit before sending again."
			}
			return "OpenAI reports insufficient API quota (HTTP 429). Check this account's credits, billing, and project limits before sending again."
		}
		status := observedHTTPFailure(ev.Evidence)
		if ev.Cause != nil && ev.Cause.Source == "provider.openai" && ev.Cause.Reason == "replayed_history_item_rejected" {
			// openai.ReasonReplayedItemRejected: not a model or route problem.
			return "OpenAI refused an item Gormlin re-sent from this chat's history" + httpSuffix(status) +
				"OpenAI does not keep that item between requests. Gormlin leaves it out from now on, so sending your message again continues this chat."
		}
		if status == 0 {
			return provider + " could not complete this request. Check the selected model and provider setup in Admin."
		}
		suffix := " (HTTP " + strconv.Itoa(status) + "). "
		switch status {
		case 401:
			return provider + " rejected authentication" + suffix + "Check the selected account's credentials in Admin."
		case 403:
			return provider + " refused access" + suffix + "Check the selected account's access to this model."
		case 404:
			return provider + " could not find the requested resource" + suffix + "Check the exact model and route in Admin."
		case 429:
			return provider + " returned HTTP 429, but Gormlin cannot confirm whether this is a temporary rate limit or an account quota hold. Check this account's provider limits and billing before sending again."
		default:
			if status >= 500 {
				return provider + " reported a server error" + suffix + "The request did not complete successfully."
			}
			return provider + " rejected this request" + suffix + "Check the selected model and provider setup in Admin."
		}
	}
	return fallback
}

func httpSuffix(status int) string {
	if status == 0 {
		return ". "
	}
	return " (HTTP " + strconv.Itoa(status) + "). "
}

func providerName(binding *seam.BindingCoordinate) string {
	if binding != nil {
		switch binding.RouteTypeID {
		case "RT-OPENAI-API-HTTP":
			return "OpenAI"
		case "RT-ANTHROPIC-API-MESSAGES", "RT-ANTHROPIC-SUBSCRIPTION-MESSAGES":
			return "Anthropic"
		case "RT-GEMINI-API-GENERATE-CONTENT":
			return "Gemini"
		case "RT-OPENAI-COMPAT-HTTP":
			return "The OpenAI-compatible host"
		case "RT-OLLAMA-LOCAL-PROXY":
			return "Local Ollama"
		case "RT-OLLAMA-SUBSCRIPTION-CLOUD-HTTP":
			return "Ollama cloud"
		case "RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY":
			return "Ollama cloud through the local server"
		case codexRouteTypeID:
			return "Codex (ChatGPT subscription)"
		}
	}
	return "The selected provider"
}

func isOllamaRoute(route seam.OpaqueID) bool {
	return route == "RT-OLLAMA-LOCAL-PROXY" || route == "RT-OLLAMA-SUBSCRIPTION-CLOUD-HTTP" || route == "RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY"
}

// Only inference-response evidence from these adapters supplies an HTTP status.
// Conflicting or malformed evidence stays generic instead of choosing a cause.
func observedHTTPFailure(evidence []seam.Evidence) int {
	status := 0
	for _, row := range evidence {
		if !inferenceHTTPSource(row.Source) {
			continue
		}
		value, err := strconv.Atoi(row.ProviderStatus)
		if err != nil || len(row.ProviderStatus) != 3 || value < 400 || value > 599 {
			return 0
		}
		if status != 0 && status != value {
			return 0
		}
		status = value
	}
	return status
}

// ObservedInferenceHTTPFailure exposes the classifier's exact HTTP evidence
// decision to the message lane's future-request pacing. Zero means that no
// consistent inference HTTP failure was observed.
func ObservedInferenceHTTPFailure(evidence []seam.Evidence) int {
	return observedHTTPFailure(evidence)
}

// ObservedGeminiInBandResponse requires actual HTTP 200 Gemini inference
// evidence. It does not interpret the provider's separate error envelope.
func ObservedGeminiInBandResponse(evidence []seam.Evidence) bool {
	found := false
	for _, row := range evidence {
		if !inferenceHTTPSource(row.Source) {
			continue
		}
		if (row.Source != "gemini.generateContent" && row.Source != "gemini.streamGenerateContent") || row.ProviderStatus != "200" {
			return false
		}
		found = true
	}
	return found
}

// GeminiInBandTransient recognizes only Gemini's typed stream failure classes;
// ProviderStatus remains the actual outer HTTP status, never the RPC code.
func GeminiInBandTransient(failure *seam.TypedError) bool {
	if failure == nil || failure.UnderlyingCause.Source != "provider.gemini" || failure.UnderlyingCause.ProviderStatus != "200" {
		return false
	}
	switch failure.UnderlyingCause.Type {
	case "stream_rate_limited":
		return failure.Code == seam.CodeRateLimited
	case "stream_server_error", "stream_unavailable", "stream_deadline_exceeded":
		return failure.Code == seam.CodeProviderRejected
	default:
		return false
	}
}

func inferenceHTTPSource(source string) bool {
	switch source {
	case "anthropic.messages", "openai.chat.completions", "openai.responses", "gemini.generateContent", "gemini.streamGenerateContent", "ollama.chat":
		return true
	default:
		return false
	}
}
