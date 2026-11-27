package outcome

import (
	"fmt"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const ollamaReasonRecorded = "Ollama's stated reason is recorded with this failure (Cause detail) and in the log as \"ollama request rejected\"."

// ollamaRejection words the Ollama failures the adapter classifies from
// Ollama's answer (internal/provider/ollama/http_error_classify.go and
// response_failure.go). Like the rest of presentationMessage it never
// interpolates the provider's text: each classified type has fixed wording,
// and the model ID comes from Gormlin's own binding. Ollama's sanitized
// reason stays on the typed cause and the WARN log line. "" falls through to
// the shared status wording. A refused key or access names the credential the
// route actually uses: the cloud API key, the Ollama app's ollama.com sign-in
// (relay), or the local server's own origin and host checks.
func ollamaRejection(routeType seam.OpaqueID, causeType, model string, status int) string {
	suffix := ""
	if status != 0 {
		suffix = " (HTTP " + strconv.Itoa(status) + ")"
	}
	if causeType == "provider_auth_rejected" || causeType == "provider_access_refused" {
		switch routeType {
		case "RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY":
			return fmt.Sprintf("The Ollama app's ollama.com sign-in was refused for model '%s'%s. Sign in again with 'ollama signin' (or in the Ollama app), and check that it is the account enrolled for this connection in Admin › Providers. %s", model, suffix, ollamaReasonRecorded)
		case "RT-OLLAMA-LOCAL-PROXY":
			return fmt.Sprintf("The local Ollama server refused this request for model '%s'%s. Check the server's OLLAMA_ORIGINS and OLLAMA_HOST settings, and any proxy in front of it. %s", model, suffix, ollamaReasonRecorded)
		}
	}
	switch causeType {
	case "model_tools_unsupported":
		return fmt.Sprintf("Ollama reports that model '%s' does not support tools%s. Choose a model whose Ollama capabilities include tools, or update the model in Ollama.", model, suffix)
	case "model_thinking_unsupported":
		return fmt.Sprintf("Ollama reports that model '%s' does not support thinking%s. Choose a different effort setting or model.", model, suffix)
	// Reached when the newest message carries the image: an earlier image is
	// retried once as a placeholder instead (message/image_provider_rejection.go).
	case "model_image_input_unsupported":
		return fmt.Sprintf("Ollama reports that model '%s' does not accept images%s. Gormlin sent the image because Ollama had not reported this model's capabilities to Gormlin. Remove the image from your message to send the text, or choose a model whose Ollama capabilities include vision.", model, suffix)
	case "model_image_input_failed_vision_reported":
		return fmt.Sprintf("Ollama could not take images for model '%s'%s, although Ollama lists vision among its capabilities; the model's image support may be missing or damaged in Ollama. Remove the image from your message to send the text, pull the model again in Ollama, or choose another vision model.", model, suffix)
	case "model_insufficient_memory":
		return fmt.Sprintf("Ollama does not have enough memory to run model '%s'%s. Unload other models, lower the context window, or choose a smaller model.", model, suffix)
	case "provider_rejected":
		return fmt.Sprintf("Ollama rejected this request for model '%s'%s. %s", model, suffix, ollamaReasonRecorded)
	case "provider_server_error":
		return fmt.Sprintf("Ollama reported a server error for model '%s'%s. The request did not complete; send again, and if it repeats check the Ollama server. %s", model, suffix, ollamaReasonRecorded)
	case "provider_auth_rejected":
		return fmt.Sprintf("Ollama cloud rejected this account's API key%s. Check or replace the key in Admin › Providers. %s", suffix, ollamaReasonRecorded)
	case "provider_access_refused":
		return fmt.Sprintf("Ollama refused this account access to model '%s'%s; it may need a different Ollama plan. %s", model, suffix, ollamaReasonRecorded)
	case "usage_limit_reached":
		return fmt.Sprintf("Ollama cloud reports this account reached its usage limit%s. Wait for the limit window to reset, or check the account's plan at ollama.com.", suffix)
	case "rate_limited":
		return fmt.Sprintf("Ollama cloud is rate-limiting this account%s. Wait a moment before sending again.", suffix)
	case "stream_provider_error":
		return fmt.Sprintf("Ollama stopped with an error while answering with model '%s'. Ollama's stated reason is recorded with this failure (Cause detail) and in the log as \"ollama response failed\".", model)
	}
	if message, ok := ollamaResponseRefusals[causeType]; ok {
		return fmt.Sprintf(message, model)
	}
	return ""
}

// ollamaResponseRefusals word answers Ollama sent that Gormlin could not
// accept. Ollama answered, so the turn is a definite failure, never "may have
// reached the provider".
var ollamaResponseRefusals = map[string]string{
	"invalid_response_json":         "Ollama answered for model '%s' with data Gormlin could not read. The turn did not complete; send again.",
	"response_done_field_missing":   "Ollama answered for model '%s' without its completion marker. The turn did not complete; send again.",
	"unexpected_remote_inference":   "Ollama answered for model '%s' from a remote server, but this connection is local-only. Choose a local model, or this model under an Ollama cloud connection.",
	"unexpected_response_role":      "Ollama answered for model '%s' with an unexpected message role. The turn did not complete; send again.",
	"unsupported_response_message":  "Ollama answered for model '%s' with content Gormlin cannot accept. The turn did not complete; send again.",
	"unsupported_tool_call_type":    "Model '%s' asked for a tool call of a kind Gormlin does not support. The turn did not complete; send again, or choose a different model.",
	"invalid_tool_call_index":       "Model '%s' produced a malformed tool call. The turn did not complete; send again, or choose a model with stronger tool use.",
	"invalid_tool_call_response":    "Model '%s' produced a malformed tool call. The turn did not complete; send again, or choose a model with stronger tool use.",
	"duplicate_provider_tool_id":    "Model '%s' repeated a tool call ID. The turn did not complete; send again.",
	"tool_call_limit_exceeded":      "Model '%s' asked for more tool calls in one turn than Gormlin accepts. The turn did not complete; send again.",
	"truncated_tool_turn":           "Model '%s' ran out of room while writing a tool call, so the call was cut off. The turn did not complete; raise Max tokens or the context window, then send again.",
	"unsupported_done_reason":       "Ollama ended the answer for model '%s' for a reason Gormlin does not recognize. The turn did not complete; send again.",
	"tool_calls_done_without_calls": "Ollama ended the answer for model '%s' saying it was asking for a tool call, but no tool call arrived. The turn did not complete; send again, or choose a different model.",
	"stream_size_exceeded":          "Ollama's answer for model '%s' was larger than Gormlin accepts. The turn did not complete.",
	"response_size_exceeded":        "Ollama's answer for model '%s' was larger than Gormlin accepts. The turn did not complete.",
	"invalid_usage_envelope":        "Ollama answered for model '%s' with unreadable usage counts. The turn did not complete; send again.",
	"invalid_usage_fact":            "Ollama answered for model '%s' with unreadable usage counts. The turn did not complete; send again.",
}

// observedOllama429Code reads the adapter's qualified 429 code: only a reason
// that names a usage limit or a rate limit decides which one it is.
func observedOllama429Code(evidence []seam.Evidence) string {
	if observedHTTPFailure(evidence) != 429 {
		return ""
	}
	code := ""
	for _, row := range evidence {
		if !inferenceHTTPSource(row.Source) {
			continue
		}
		if row.Source != "ollama.chat" || (row.ProviderErrorCode != "usage_limit_reached" && row.ProviderErrorCode != "rate_limited") {
			return ""
		}
		if code != "" && code != row.ProviderErrorCode {
			return ""
		}
		code = row.ProviderErrorCode
	}
	return code
}
