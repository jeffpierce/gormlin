package bridge

import (
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaClipboardRequest = "gormlin.clipboard.request.v1"
	SchemaClipboardResult  = "gormlin.clipboard.result.v1"
	SchemaClipboardOutcome = "gormlin.clipboard.outcome.v1"
)

func init() {
	schemaTable[KindEvent][SchemaClipboardRequest] = struct{}{}
	schemaTable[KindEvent][SchemaClipboardOutcome] = struct{}{}
	schemaTable[KindCommand][SchemaClipboardResult] = struct{}{}
}

type ClipboardResult struct {
	RequestID string
	Action    string
	Outcome   string
	Cause     string
}

type clipboardResultPayload struct {
	RequestID string `json:"request_id"`
	Action    string `json:"action"`
	Outcome   string `json:"outcome"`
	Cause     string `json:"cause,omitempty"`
}

// ClipboardResultHandler accepts only a result for an outstanding
// operator-initiated shell clipboard request.
type ClipboardResultHandler func(ClipboardResult) error

func (r *Router) routeClipboardResult(env Envelope, deps Deps, log *slog.Logger) {
	if env.Kind != KindCommand {
		log.Warn("bridge: clipboard result rejected", "schema", SchemaClipboardResult,
			"correlation_id", env.CorrelationID, "cause", "command_required")
		r.replyError(env, seam.CodeProtocolUnqualified, "clipboard result must be a command", log)
		return
	}
	var wire clipboardResultPayload
	if err := json.Unmarshal(env.Payload, &wire); err != nil || !validClipboardResult(wire) {
		log.Warn("bridge: clipboard result rejected", "schema", SchemaClipboardResult,
			"correlation_id", env.CorrelationID, "cause", "invalid_result")
		r.replyError(env, seam.CodeProtocolUnqualified, "invalid clipboard result", log)
		return
	}
	if deps.ClipboardResult == nil {
		log.Warn("bridge: clipboard result rejected", "schema", SchemaClipboardResult,
			"correlation_id", env.CorrelationID, "request_id", wire.RequestID,
			"action", wire.Action, "outcome", wire.Outcome, "cause", "handler_unavailable")
		r.replyError(env, seam.CodeRouteUnavailable, "clipboard result handler is unavailable", log)
		return
	}
	cause := wire.Cause
	if wire.Outcome != "ok" {
		cause = clipboardCause(cause)
	} else {
		cause = ""
	}
	result := ClipboardResult{RequestID: wire.RequestID, Action: wire.Action,
		Outcome: wire.Outcome, Cause: cause}
	if err := deps.ClipboardResult(result); err != nil {
		log.Info("shell.clipboard.result", "module", string(seam.ModuleShell),
			"receipt", true, "operation_id", result.RequestID,
			"request_id", result.RequestID, "action", result.Action,
			"outcome", result.Outcome, "decision", "rejected",
			"cause", "request_not_pending")
		r.replyError(env, seam.CodeProtocolUnqualified, "clipboard result was not accepted", log)
		return
	}
	log.Info("shell.clipboard.result", "module", string(seam.ModuleShell),
		"receipt", true, "operation_id", result.RequestID,
		"request_id", result.RequestID, "action", result.Action,
		"outcome", result.Outcome, "decision", "recorded", "cause", result.Cause)
	kind, payload := Outbound(KindReply, SchemaClipboardResult, env.CorrelationID,
		map[string]any{"request_id": result.RequestID, "action": result.Action,
			"outcome": result.Outcome, "accepted": true})
	r.post(kind, payload, env.CorrelationID)
}

func validClipboardResult(result clipboardResultPayload) bool {
	if result.RequestID == "" || len(result.RequestID) > 128 ||
		strings.ContainsAny(result.RequestID, " \r\n\t") {
		return false
	}
	if result.Action != "copy_image" && result.Action != "copy_text" {
		return false
	}
	if result.Outcome != "ok" && result.Outcome != "failed" {
		return false
	}
	return result.Cause == "" || clipboardCauseAllowed(result.Cause)
}

func clipboardCauseAllowed(cause string) bool {
	switch cause {
	case "NotAllowedError", "SecurityError", "DataError", "TypeError",
		"InvalidStateError", "AbortError", "TimeoutError", "UnknownError", "ClipboardError",
		"clipboard_api_unavailable", "clipboard_write_failed":
		return true
	default:
		return false
	}
}

func clipboardCause(cause string) string {
	if cause == "" {
		return "clipboard_write_failed"
	}
	if clipboardCauseAllowed(cause) {
		return cause
	}
	return "clipboard_write_failed"
}

// PostClipboardRequest delivers one right-click menu request to the shell.
func (r *Router) PostClipboardRequest(payload any) error {
	kind, body := Outbound(KindEvent, SchemaClipboardRequest,
		string(seam.NewOpaqueID()), payload)
	return r.ch.PostToPage(kind, body)
}

// PostClipboardOutcome carries browser-content write results to the shell.
func (r *Router) PostClipboardOutcome(payload any) error {
	kind, body := Outbound(KindEvent, SchemaClipboardOutcome,
		string(seam.NewOpaqueID()), payload)
	return r.ch.PostToPage(kind, body)
}
