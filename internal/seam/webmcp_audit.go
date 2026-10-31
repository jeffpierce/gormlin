package seam

// WebMCPAudit is one WebMCP audit line in the usage home: the payload of a
// usagelog line of kind "webmcp" (usage/<YYYY-MM>.jsonl, which already carries
// the line's time). internal/webmcp writes it; nothing in Gormlin reads it
// back, and the usage, billing and subscription replays skip the kind. A line
// is at most 4 KiB: Origin and URLRedacted are at most 1024 bytes each and Tool
// is the sanitized name clipped to 64 units.
//
// It never holds an input or result body, a page error message, a description
// or a URL query string: inputs and results are recorded by size and sha256
// ("sha256:" plus 64 hex digits of the exact bytes) so a transcript can be
// matched to the line.
//
// Phases:
//   - dispatched: written before the Post. If the append fails, the call is
//     refused with ERR-WEBMCP-AUDIT-UNAVAILABLE and never posted.
//   - settled: the dispatched call ended, with any outcome. It shares the
//     dispatched line's AuditID.
//   - refused: a call that resolved to a tool was refused before dispatch
//     (stored or operator deny, consent timeout or interruption, busy).
//   - grant_changed: settings.json gained or lost a grant (Grant says which).
type WebMCPAudit struct {
	AuditID         OpaqueID                 `json:"audit_id"`
	Phase           WebMCPAuditPhase         `json:"phase"`
	OperationID     OpaqueID                 `json:"operation_id,omitempty"`
	ConversationID  OpaqueID                 `json:"conversation_id,omitempty"`
	ToolCallID      string                   `json:"tool_call_id,omitempty"`
	StandingAgentID OpaqueID                 `json:"standing_agent_id,omitempty"`
	TabID           string                   `json:"tab_id,omitempty"`
	ContextID       string                   `json:"context_id,omitempty"`
	Origin          string                   `json:"origin"`
	URLRedacted     string                   `json:"url_redacted,omitempty"`
	Tool            string                   `json:"tool"`
	ToolKind        WebMCPToolKind           `json:"tool_kind,omitempty"`
	ToolDigest      string                   `json:"tool_digest,omitempty"`
	Consent         *WebMCPAuditConsent      `json:"consent,omitempty"`
	Grant           *WebMCPAuditGrant        `json:"grant,omitempty"`
	InputBytes      int                      `json:"input_bytes,omitempty"`
	InputSHA256     string                   `json:"input_sha256,omitempty"`
	ResultBytes     int                      `json:"result_bytes,omitempty"`
	ResultSHA256    string                   `json:"result_sha256,omitempty"`
	Outcome         WebMCPOutcome            `json:"outcome,omitempty"`
	Code            Code                     `json:"code,omitempty"`
	Cause           string                   `json:"cause,omitempty"`
	PageErrorName   string                   `json:"page_error_name,omitempty"`
	Interactions    *WebMCPAuditInteractions `json:"interactions,omitempty"`
	ElapsedMS       int64                    `json:"elapsed_ms,omitempty"`
}

// WebMCPAuditPhase is the line's phase.
type WebMCPAuditPhase string

const (
	WebMCPAuditDispatched   WebMCPAuditPhase = "dispatched"
	WebMCPAuditSettled      WebMCPAuditPhase = "settled"
	WebMCPAuditRefused      WebMCPAuditPhase = "refused"
	WebMCPAuditGrantChanged WebMCPAuditPhase = "grant_changed"
)

// WebMCPOutcome is how a call ended: on a settled or refused audit line, and
// as the agent's call result outcome (ok or awaiting_user_submit). Code and
// Cause on the same line carry the exact ERR-WEBMCP code and cause of any
// outcome other than ok and awaiting_user_submit.
type WebMCPOutcome string

const (
	WebMCPOutcomeOK                 WebMCPOutcome = "ok"
	WebMCPOutcomeAwaitingUserSubmit WebMCPOutcome = "awaiting_user_submit"
	WebMCPOutcomePageError          WebMCPOutcome = "page_error"
	WebMCPOutcomeTimeout            WebMCPOutcome = "timeout"
	WebMCPOutcomeContextGone        WebMCPOutcome = "context_gone"
	WebMCPOutcomeCancelled          WebMCPOutcome = "cancelled"
	WebMCPOutcomeResultTooLarge     WebMCPOutcome = "result_too_large"
	WebMCPOutcomeRefused            WebMCPOutcome = "refused"
)

// WebMCPAuditConsent records how consent was decided. Decision is absent when
// nobody decided (consent timeout or interruption). ConsentID is absent when a
// stored grant decided. WaitMS is the time the call waited on the operator.
type WebMCPAuditConsent struct {
	Decision  WebMCPConsentDecision `json:"decision,omitempty"`
	Source    WebMCPConsentSource   `json:"source"`
	ConsentID OpaqueID              `json:"consent_id,omitempty"`
	WaitMS    int64                 `json:"wait_ms"`
}

// Grant changes. A forget that left settings.json unchanged (the origin is
// overridden by gormlin.json and settings.json held nothing) writes no line.
const (
	WebMCPGrantChangeAllow  = "allow"  // allow_always wrote an allow grant
	WebMCPGrantChangeDeny   = "deny"   // deny wrote a deny grant
	WebMCPGrantChangeForget = "forget" // ForgetGrant removed one
)

// WebMCPAuditGrant is a grant_changed line's change. Digest is the tool digest
// the grant holds (absent for a forget). The consent that wrote it is in the
// line's Consent; a forget carries its command id.
type WebMCPAuditGrant struct {
	Change    string   `json:"change"`
	Digest    string   `json:"digest,omitempty"`
	CommandID OpaqueID `json:"command_id,omitempty"`
}

// WebMCPAuditInteractions sums a call's requestUserInteraction use: how many
// opened (≤4), how many were declined, and their total open time.
type WebMCPAuditInteractions struct {
	Count    int   `json:"count"`
	Declined int   `json:"declined"`
	TotalMS  int64 `json:"total_ms"`
}
