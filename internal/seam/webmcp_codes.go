package seam

// WebMCP error codes and their causes. Every host-authored WebMCP failure, to
// the agent (the webmcp tool family) or to the operator (WebMCPOperator), is a
// *WebMCPError with one of these codes and a cause from the list under it.
// None falls back silently. A page's own failure is the exception: it reaches
// the agent as a framed IsError result with code ERR-WEBMCP-PAGE-ERROR, never
// as a Go error, because it holds page text.
const (
	// insecure_context, scheme_unsupported, not_installed, registry_full,
	// renderer_gone, degraded, origin_too_long, no_active_tab, local_page_closed,
	// post_failed:<WebMCPPost* code other than renderer_gone and closed>
	CodeWebMCPUnavailable Code = "ERR-WEBMCP-UNAVAILABLE"
	// not_registered (Detail gives the tab's registered-tool count)
	CodeWebMCPUnknownTool Code = "ERR-WEBMCP-UNKNOWN-TOOL"
	// expected_context_mismatch, context_replaced
	CodeWebMCPStaleContext Code = "ERR-WEBMCP-STALE-CONTEXT"
	// not_object, too_large, missing_required:<count>, type_mismatch:<name>,
	// argument_invalid:<field>
	CodeWebMCPInputInvalid Code = "ERR-WEBMCP-INPUT-INVALID"
	// call_in_flight_on_tab, calls_full, consents_full
	CodeWebMCPBusy Code = "ERR-WEBMCP-BUSY"
	// stored_deny, operator_deny
	CodeWebMCPDenied Code = "ERR-WEBMCP-DENIED"
	// consent_deadline
	CodeWebMCPConsentTimeout Code = "ERR-WEBMCP-CONSENT-TIMEOUT"
	// operation_cancelled
	CodeWebMCPConsentInterrupted Code = "ERR-WEBMCP-CONSENT-INTERRUPTED"
	// settings_read_failed (the call is refused, not prompted),
	// settings_write_failed, grants_full
	CodeWebMCPGrantsUnavailable Code = "ERR-WEBMCP-GRANTS-UNAVAILABLE"
	// execute_deadline, navigation_response_deadline (the page is sent cancel)
	CodeWebMCPTimeout Code = "ERR-WEBMCP-TIMEOUT"
	// context_released, tab_closed, renderer_gone,
	// undeliverable:<WebMCPUndeliverable* cause>
	CodeWebMCPContextGone Code = "ERR-WEBMCP-CONTEXT-GONE"
	// result_too_large
	CodeWebMCPResultTooLarge Code = "ERR-WEBMCP-RESULT-TOO-LARGE"
	// operation_cancelled, page_reset
	CodeWebMCPCancelled Code = "ERR-WEBMCP-CANCELLED"
	// page_error: the framed IsError result carries the page's {name, message}
	CodeWebMCPPageError Code = "ERR-WEBMCP-PAGE-ERROR"
	// palace_unavailable, database_create_failed
	CodeWebMCPIndexUnavailable Code = "ERR-WEBMCP-INDEX-UNAVAILABLE"
	// Operator answers only: decision_invalid, always_not_offered,
	// consent_closed, interaction_closed, grant_missing, command_conflict
	CodeWebMCPAnswerRefused Code = "ERR-WEBMCP-ANSWER-REFUSED"
)

// Causes, each spelled once. A cause ending in ":" is a prefix the producer
// completes; anything it appends that came from a page or an input (schema
// property names) is clipped to 64 units with control characters removed.
const (
	WebMCPCauseInsecureContext   = "insecure_context"
	WebMCPCauseSchemeUnsupported = "scheme_unsupported"
	WebMCPCauseNotInstalled      = "not_installed"
	WebMCPCauseRegistryFull      = "registry_full"
	WebMCPCauseRendererGone      = "renderer_gone"
	WebMCPCauseDegraded          = "degraded"
	WebMCPCauseOriginTooLong     = "origin_too_long"
	WebMCPCauseNoActiveTab       = "no_active_tab"
	WebMCPCauseLocalPage         = "local_page_closed" // file reads are limited (Project mode, folder rules) and the page or entry is a file: page
	WebMCPCausePostFailed        = "post_failed:"

	WebMCPCauseNotRegistered = "not_registered"

	WebMCPCauseExpectedContext = "expected_context_mismatch"
	WebMCPCauseContextReplaced = "context_replaced"

	WebMCPCauseNotObject       = "not_object"
	WebMCPCauseTooLarge        = "too_large"
	WebMCPCauseMissingRequired = "missing_required:"
	WebMCPCauseTypeMismatch    = "type_mismatch:"
	WebMCPCauseArgumentInvalid = "argument_invalid:"

	WebMCPCauseCallInFlight = "call_in_flight_on_tab"
	WebMCPCauseCallsFull    = "calls_full"
	WebMCPCauseConsentsFull = "consents_full"

	WebMCPCauseStoredDeny   = "stored_deny"
	WebMCPCauseOperatorDeny = "operator_deny"

	WebMCPCauseConsentDeadline    = "consent_deadline"
	WebMCPCauseOperationCancelled = "operation_cancelled"

	WebMCPCauseSettingsRead  = "settings_read_failed"
	WebMCPCauseSettingsWrite = "settings_write_failed"
	WebMCPCauseGrantsFull    = "grants_full"

	WebMCPCauseExecuteDeadline    = WebMCPCancelDeadline
	WebMCPCauseNavigationDeadline = WebMCPCancelNavigation

	WebMCPCauseContextReleased = "context_released"
	WebMCPCauseTabClosed       = "tab_closed"
	WebMCPCauseServiceClosing  = "service_closing"
	WebMCPCauseHostInterrupted = "host_interrupted"
	WebMCPCauseUndeliverable   = "undeliverable:"

	WebMCPCauseResultTooLarge = "result_too_large"
	WebMCPCausePageReset      = "page_reset"
	WebMCPCausePageError      = "page_error"

	WebMCPCausePalaceUnavailable = "palace_unavailable"
	WebMCPCauseDatabaseCreate    = "database_create_failed"

	WebMCPCauseDecisionInvalid   = "decision_invalid"
	WebMCPCauseAlwaysNotOffered  = "always_not_offered"
	WebMCPCauseConsentClosed     = "consent_closed"
	WebMCPCauseInteractionClosed = "interaction_closed"
	WebMCPCauseGrantMissing      = "grant_missing"
	WebMCPCauseCommandConflict   = "command_conflict"
)

// WebMCPError is every host-authored WebMCP failure. Code and Cause are from
// the lists above. Detail is optional host-authored text of at most 256 bytes
// (for example "2 tools registered on this tab"); it never holds page text.
// The bridge replies with Code and Error(); the tool family returns it as the
// typed tool error.
type WebMCPError struct {
	Code            Code
	Cause           string
	Detail          string
	Delivery        WebMCPDelivery
	EffectUncertain bool
}

func (e *WebMCPError) Error() string {
	if e.EffectUncertain {
		return string(e.Code) + " cause=" + e.Cause + " delivery=" + string(e.Delivery) + ": page effects are unresolved; do not replay"
	}
	if e.Detail == "" {
		return string(e.Code) + " cause=" + e.Cause
	}
	return string(e.Code) + " cause=" + e.Cause + ": " + e.Detail
}
