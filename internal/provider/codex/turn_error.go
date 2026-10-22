package codex

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// codexTurnError is the app-server TurnError ({message, codexErrorInfo,
// additionalDetails}) reduced to a closed reason code, an optional upstream
// HTTP status, and a bounded single-line provider sentence. The sentence is
// Codex's own user-facing text (for example the usage-limit reset time); it
// is never transcript content and never carries credentials.
type codexTurnError struct {
	Reason     string
	HTTPStatus int
	Message    string
	Details    string
}

const maxProviderSentenceRunes = 300

// decodeTurnError reads one TurnError object. A missing or malformed object
// yields ok=false so callers keep their own fallback cause.
func decodeTurnError(raw json.RawMessage) (codexTurnError, bool) {
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return codexTurnError{}, false
	}
	var wire struct {
		Message           string          `json:"message"`
		CodexErrorInfo    json.RawMessage `json:"codexErrorInfo"`
		AdditionalDetails *string         `json:"additionalDetails"`
	}
	if json.Unmarshal(raw, &wire) != nil {
		return codexTurnError{}, false
	}
	reason, status := classifyCodexErrorInfo(wire.CodexErrorInfo)
	reason = connectionStatusReason(reason, status)
	out := codexTurnError{Reason: reason, HTTPStatus: status, Message: providerSentence(wire.Message)}
	if wire.AdditionalDetails != nil {
		out.Details = providerSentence(*wire.AdditionalDetails)
	}
	return out, true
}

// classifyCodexErrorInfo maps the CodexErrorInfo union (a camelCase string or a
// single-key object carrying httpStatusCode) onto Gormlin's snake_case codes.
func classifyCodexErrorInfo(raw json.RawMessage) (string, int) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "unclassified", 0
	}
	var name string
	if json.Unmarshal(trimmed, &name) == nil {
		return codexErrorReason(name), 0
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(trimmed, &object) != nil || len(object) != 1 {
		return "other", 0
	}
	for key, value := range object {
		var detail struct {
			HTTPStatusCode *int `json:"httpStatusCode"`
		}
		_ = json.Unmarshal(value, &detail)
		status := 0
		if detail.HTTPStatusCode != nil && *detail.HTTPStatusCode >= 100 && *detail.HTTPStatusCode <= 599 {
			status = *detail.HTTPStatusCode
		}
		return codexErrorReason(key), status
	}
	return "other", 0
}

// connectionStatusReason refines the connection-family codes by the upstream
// HTTP status. The real app-server reports a missing or rejected sign-in as
// httpConnectionFailed{httpStatusCode:401} (witnessed on codex-cli 0.163), which
// must read as a sign-in problem, not a network one.
func connectionStatusReason(reason string, status int) string {
	switch reason {
	case "http_connection_failed", "response_stream_connection_failed", "response_stream_disconnected", "response_too_many_failed_attempts":
	default:
		return reason
	}
	switch {
	case status == 401:
		return "unauthorized"
	case status == 403:
		return "forbidden"
	case status == 429:
		return "rate_limit_exceeded"
	case status >= 500:
		return "server_unavailable"
	}
	return reason
}

func codexErrorReason(name string) string {
	switch name {
	case "contextWindowExceeded":
		return "context_window_exceeded"
	case "sessionBudgetExceeded":
		return "session_budget_exceeded"
	case "usageLimitExceeded":
		return "usage_limit_exceeded"
	case "rateLimitExceeded":
		return "rate_limit_exceeded"
	case "flexUnavailable":
		return "flex_unavailable"
	case "serverOverloaded":
		return "server_overloaded"
	case "cyberPolicy", "misalignmentPolicyViolation":
		return "policy_blocked"
	case "tooManyDenials":
		return "too_many_denials"
	case "httpConnectionFailed":
		return "http_connection_failed"
	case "responseStreamConnectionFailed":
		return "response_stream_connection_failed"
	case "responseStreamDisconnected":
		return "response_stream_disconnected"
	case "responseTooManyFailedAttempts":
		return "response_too_many_failed_attempts"
	case "internalServerError":
		return "internal_server_error"
	case "unauthorized":
		return "unauthorized"
	case "badRequest":
		return "bad_request"
	case "threadRollbackFailed":
		return "thread_rollback_failed"
	case "sandboxError":
		return "sandbox_error"
	case "activeTurnNotSteerable":
		return "active_turn_not_steerable"
	default:
		return "other"
	}
}

// providerSentence keeps one bounded line: control characters become spaces,
// runs of whitespace collapse, and long text is cut on a rune boundary.
func providerSentence(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > maxProviderSentenceRunes {
		runes := []rune(s)
		s = string(runes[:maxProviderSentenceRunes]) + "…"
	}
	return s
}

// TurnFailure is the typed error a failed Codex turn returns. Its cause lands
// on the receipt (cause_reason) and selects the user-visible sentence.
type TurnFailure struct {
	Reason     string
	HTTPStatus int
	Message    string
	Retries    int
}

func (e *TurnFailure) Error() string {
	text := "codex: remote turn failed: " + e.Reason
	if e.HTTPStatus != 0 {
		text += " (HTTP " + strconv.Itoa(e.HTTPStatus) + ")"
	}
	return text
}

// DispatchCause carries Codex's own bounded sentence as the cause detail, so
// a usage-limit reset time or overload explanation reaches the operator.
func (e *TurnFailure) DispatchCause() seam.UnderlyingCause {
	cause := seam.UnderlyingCause{Source: "provider.codex", Type: "turn_failed", Reason: e.Reason, Message: e.Message}
	if cause.Message == "" {
		cause.Message = e.Error()
	}
	if e.HTTPStatus != 0 {
		cause.ProviderStatus = strconv.Itoa(e.HTTPStatus)
	}
	return cause
}

func newTurnFailure(observed codexTurnError, retries int) *TurnFailure {
	message := observed.Message
	if observed.Details != "" && observed.Details != message {
		message = providerSentence(message + " " + observed.Details)
	}
	return &TurnFailure{Reason: observed.Reason, HTTPStatus: observed.HTTPStatus, Message: message, Retries: retries}
}
