package anthropic

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

var toolErrorPath = regexp.MustCompile(`tools(?:\[\d+\]|\.\d+)(?:\.[a-z_]+)*`)
var toolErrorIndex = regexp.MustCompile(`^tools(?:\[(\d+)\]|\.(\d+))`)

// anthropic429Category retains only a documented, closed-set cause. A
// truncated response, unknown details code, or contradictory Retry-After
// evidence cannot authorize a transient-rate-limit or spend-cap conclusion.
func anthropic429Category(prefix []byte, retryAfterMS *int64) string {
	var body struct {
		Error struct {
			Type    string `json:"type"`
			Details struct {
				ErrorCode string `json:"error_code"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(prefix, &body) != nil || body.Error.Type != "rate_limit_error" {
		return ""
	}
	switch {
	case body.Error.Details.ErrorCode == "enforced_spend_limit_reached" && retryAfterMS == nil:
		return "enforced_spend_limit_reached"
	case body.Error.Details.ErrorCode == "" && retryAfterMS != nil:
		return "rate_limit_error"
	default:
		return ""
	}
}

// diagnosticShape reads only an allowlisted error type and request-field names.
// Anthropic's free-form message can echo submitted content, so it never enters
// logs, receipts or the operator transcript.
func (e *providerError) diagnosticShape() (string, string) {
	var body struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(e.bodyPrefix, &body) != nil {
		return "unparsed", "unparsed"
	}
	kind := boundedRaw(body.Error.Type)
	switch body.Error.Type {
	case "invalid_request_error", "authentication_error", "permission_error", "not_found_error", "rate_limit_error", "api_error", "overloaded_error",
		"billing_error", "request_too_large":
		kind = body.Error.Type
	}
	fields := make([]string, 0, 3)
	if contextOverflowMessage(body.Error.Message) {
		fields = append(fields, "prompt_too_long")
	}
	if thinkingBindingRejection(e.bodyPrefix) == "conversation" {
		fields = append(fields, "thinking_bound_to_changed_prefix")
	}
	for _, field := range []string{"temperature", "output_config", "thinking", "tools", "messages", "system", "cache_control", "max_tokens", "model"} {
		if strings.Contains(strings.ToLower(body.Error.Message), field) {
			fields = append(fields, field)
		}
	}
	if len(fields) == 0 {
		return kind, "unclassified"
	}
	return kind, strings.Join(fields, ",")
}

// diagnosticToolPath retains only an API field path, never the free-form
// provider message. This identifies a rejected catalog entry without
// exposing tool descriptions, prompts or user data in operational logs.
func (e *providerError) diagnosticToolPath() string {
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(e.bodyPrefix, &body) != nil {
		return "absent"
	}
	if path := toolErrorPath.FindString(body.Error.Message); path != "" {
		return path
	}
	return "absent"
}

// diagnosticToolFailure joins an allowlisted provider field path to the tool
// name at that request index. It reads names only from the outgoing tool list;
// neither the request body nor the provider's free-form message is returned.
func (e *providerError) diagnosticToolFailure(requestBody []byte) (string, string, string) {
	path := e.diagnosticToolPath()
	match := toolErrorIndex.FindStringSubmatch(path)
	if len(match) != 3 {
		return path, "absent", "tool_definition_rejected"
	}
	index := match[1]
	if index == "" {
		index = match[2]
	}
	var request struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	name := "unresolved"
	if json.Unmarshal(requestBody, &request) == nil {
		if n, err := strconv.Atoi(index); err == nil && n >= 0 && n < len(request.Tools) {
			candidate := request.Tools[n].Name
			if validDiagnosticToolName(candidate) {
				name = candidate
			}
		}
	}
	cause := "tool_definition_rejected"
	if strings.Contains(path, "input_schema") {
		cause = "invalid_tool_schema"
		var body struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(e.bodyPrefix, &body) == nil {
			message := strings.ToLower(body.Error.Message)
			if strings.Contains(message, "unsupported") || strings.Contains(message, "not supported") {
				cause = "unsupported_schema_feature"
			}
		}
	}
	return path, name, cause
}

var diagnosticToolNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func validDiagnosticToolName(name string) bool { return diagnosticToolNamePattern.MatchString(name) }

// boundedRaw carries a provider-reported value verbatim when it is token-shaped
// (at most 64 bytes of identifier characters); an absent value reads
// "unreported" and a free-text one "non_token_value", so no message body is logged.
func boundedRaw(v string) string {
	if v == "" {
		return "unreported"
	}
	if len(v) > 64 {
		return "non_token_value"
	}
	for _, r := range v {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("_-.[]", r) {
			return "non_token_value"
		}
	}
	return v
}
