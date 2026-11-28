package provider

import "strings"

// UnrecognizedValue stands in for a provider error token or request parameter
// that is not on the documented lists below. A host's error body can put any
// text in those slots (a parameter path that quotes the request, a code a
// proxy invented), so only values Gormlin knows reach a durable record: an
// event's fields, its cause, a typed error's message or evidence.
const UnrecognizedValue = "unrecognized"

// knownErrorTokens are the error types and codes the supported vendors
// document (Anthropic, OpenAI and the compatible hosts Gormlin ships routes
// for), plus the classifier names Gormlin assigns itself.
var knownErrorTokens = setOf(
	// Anthropic error types.
	"invalid_request_error", "authentication_error", "permission_error", "not_found_error",
	"request_too_large", "rate_limit_error", "api_error", "overloaded_error", "billing_error",
	"timeout_error", "error",
	// OpenAI and compatible error types and codes.
	"invalid_api_key", "insufficient_quota", "rate_limit_exceeded", "server_error",
	"context_length_exceeded", "model_not_found", "invalid_value", "invalid_type",
	"missing_required_parameter", "unknown_parameter", "unsupported_parameter", "unsupported_value",
	"string_above_max_length", "content_filter", "content_policy_violation", "tokens_exceeded",
	"engine_overloaded", "service_unavailable", "bad_gateway", "gateway_timeout",
	"model_overloaded", "model_not_available", "invalid_model", "authentication_failed",
	"permission_denied", "not_found", "too_many_requests", "payment_required", "insufficient_credits",
	"moderation_error", "invalid_prompt", "tool_use_failed", "unsupported_country_region_territory",
	"internal_error", "upstream_error", "provider_error", "timeout",
)

// knownRequestParameters are the top-level request fields of the Chat
// Completions and Messages APIs a host can name in a rejection.
var knownRequestParameters = setOf(
	"model", "messages", "max_tokens", "max_completion_tokens", "temperature", "top_p", "top_k",
	"n", "stream", "stream_options", "stop", "stop_sequences", "presence_penalty",
	"frequency_penalty", "logit_bias", "logprobs", "top_logprobs", "user", "seed", "tools",
	"tool_choice", "parallel_tool_calls", "response_format", "functions", "function_call",
	"reasoning_effort", "reasoning", "modalities", "audio", "prediction", "metadata", "store",
	"service_tier", "system", "thinking", "betas", "anthropic_version", "anthropic_beta",
	"provider", "transforms", "route", "models", "usage", "include_reasoning", "verbosity",
	"web_search_options", "prompt", "input",
)

// KnownErrorToken returns token when it is a documented vendor error type or
// code, UnrecognizedValue for any other non-empty value, and "" for none.
func KnownErrorToken(token string) string {
	token = strings.TrimSpace(token)
	switch {
	case token == "":
		return ""
	case knownErrorTokens[token], numericCode(token):
		return token
	}
	return UnrecognizedValue
}

// KnownRequestParameter returns the documented top-level field a rejected
// parameter names ("messages" for "messages[3].content"), UnrecognizedValue
// when the field is not documented, and "" for none. The path below the field
// is dropped: an index or key there can be copied from the request.
func KnownRequestParameter(param string) string {
	param = strings.TrimSpace(param)
	if param == "" {
		return ""
	}
	root := param
	if i := strings.IndexAny(root, ".[ "); i >= 0 {
		root = root[:i]
	}
	if knownRequestParameters[root] {
		return root
	}
	return UnrecognizedValue
}

// numericCode is an HTTP-style numeric error code ("429"), which carries no
// host text.
func numericCode(token string) bool {
	if len(token) > 4 {
		return false
	}
	for _, r := range token {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func setOf(values ...string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, v := range values {
		out[v] = true
	}
	return out
}
