package seam

// WebMCPOutcome is how a webmcp call ended. It is the outcome field of the
// host-authored audit block on every call result the agent receives (the
// transcript is the audit). Code and Cause in the same block carry the exact
// ERR-WEBMCP code and cause of any outcome other than ok and
// awaiting_user_submit.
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
	WebMCPOutcomeEffectUncertain    WebMCPOutcome = "effect_uncertain"
	WebMCPOutcomeHostError          WebMCPOutcome = "host_error"
)

// WebMCPConsentNone is the audit block's consent source for a call refused
// before consent was asked (busy, stale context).
const WebMCPConsentNone WebMCPConsentSource = "none"

// Grant changes the operator's consent answer makes to settings.json. They are
// state plus a slog Info line under module browser.webmcp, not audit lines.
const (
	WebMCPGrantChangeAllow = "allow" // allow_always wrote an allow grant
	WebMCPGrantChangeDeny  = "deny"  // deny wrote a deny grant
)
